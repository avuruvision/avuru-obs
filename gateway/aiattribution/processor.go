// Package aiattribution is a custom OpenTelemetry Collector processor for the
// AI gateway's trusted attribution path (design/2026-09-22-ai-gateway.md).
// It reads the gateway-validated key id from each span, resolves it to the
// project and workload that own the key through the hub's internal resolve
// endpoint, regroups spans into one ResourceSpans per (original resource,
// project), stamps the owner, and DROPS what it cannot own — counting the
// drops, never guessing an owner.
//
// IMPORTANT pipeline placement: before batch (batch discards request context,
// and the hub call must complete within the receiver's request), and after
// transform/genai (so content is gone before anything else touches the data).
package aiattribution

import (
	"context"
	"fmt"
	"sort"

	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.opentelemetry.io/collector/processor"
	"go.opentelemetry.io/collector/processor/processorhelper"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
	"go.uber.org/zap"
)

// Attributes this processor writes. tenantAttribute is the platform's
// partition key and is OVERWRITTEN: on this path the credential decides.
const (
	tenantAttribute   = "avuru.tenant"
	managedAttribute  = "avuru.ai.managed"
	workloadAttribute = "avuru.ai.workload"
	keyIDAttribute    = "avuru.ai.key"
)

type proc struct {
	res     *resolver
	keyAttr string
	logger  *zap.Logger
	// dropped records n dropped spans for a reason; the factory binds it to
	// the counter, tests to a map.
	dropped func(ctx context.Context, reason string, n int)
}

func newProc(cfg *Config, set processor.Settings) (*proc, error) {
	p := &proc{
		res:     newResolver(cfg),
		keyAttr: cfg.KeyAttribute,
		logger:  set.Logger,
		dropped: func(context.Context, string, int) {},
	}
	if mp := set.MeterProvider; mp != nil {
		c, err := mp.Meter("github.com/avuru/avuru-obs/gateway/aiattribution").Int64Counter(
			"avuru_ai_attribution_dropped_total",
			metric.WithDescription("AI gateway spans dropped because no project could own them (reason: missing|unknown|unavailable)"),
		)
		if err != nil {
			return nil, fmt.Errorf("create dropped counter: %w", err)
		}
		p.dropped = func(ctx context.Context, reason string, n int) {
			c.Add(ctx, int64(n), metric.WithAttributes(attribute.String("reason", reason)))
		}
	}
	return p, nil
}

func (p *proc) processTraces(ctx context.Context, td ptrace.Traces) (ptrace.Traces, error) {
	// One resolve call per batch: collect every distinct key id first.
	ids := map[string]struct{}{}
	rss := td.ResourceSpans()
	for i := 0; i < rss.Len(); i++ {
		sss := rss.At(i).ScopeSpans()
		for j := 0; j < sss.Len(); j++ {
			spans := sss.At(j).Spans()
			for k := 0; k < spans.Len(); k++ {
				if v, ok := spans.At(k).Attributes().Get(p.keyAttr); ok && v.Str() != "" {
					ids[v.Str()] = struct{}{}
				}
			}
		}
	}
	list := make([]string, 0, len(ids))
	for id := range ids {
		list = append(list, id)
	}
	sort.Strings(list)
	owners, reasons := p.res.resolve(ctx, list)

	out := ptrace.NewTraces()
	drops := map[string]int{}
	for i := 0; i < rss.Len(); i++ {
		rs := rss.At(i)
		// One output ResourceSpans per (this resource, project).
		byProject := map[string]ptrace.ResourceSpans{}
		sss := rs.ScopeSpans()
		for j := 0; j < sss.Len(); j++ {
			ss := sss.At(j)
			// One output ScopeSpans per (project, this scope).
			scopeFor := map[string]ptrace.ScopeSpans{}
			spans := ss.Spans()
			for k := 0; k < spans.Len(); k++ {
				span := spans.At(k)
				v, ok := span.Attributes().Get(p.keyAttr)
				if !ok || v.Str() == "" {
					drops[reasonMissing]++
					continue
				}
				o, ok := owners[v.Str()]
				if !ok {
					drops[reasons[v.Str()]]++
					continue
				}
				target, ok := byProject[o.Project]
				if !ok {
					target = out.ResourceSpans().AppendEmpty()
					rs.Resource().CopyTo(target.Resource())
					target.SetSchemaUrl(rs.SchemaUrl())
					attrs := target.Resource().Attributes()
					attrs.PutStr(tenantAttribute, o.Project) // the credential wins over any claim
					attrs.PutStr(managedAttribute, "true")
					byProject[o.Project] = target
				}
				scope, ok := scopeFor[o.Project]
				if !ok {
					scope = target.ScopeSpans().AppendEmpty()
					ss.Scope().CopyTo(scope.Scope())
					scope.SetSchemaUrl(ss.SchemaUrl())
					scopeFor[o.Project] = scope
				}
				dst := scope.Spans().AppendEmpty()
				span.CopyTo(dst)
				dst.Attributes().PutStr(workloadAttribute, o.Workload)
				dst.Attributes().PutStr(keyIDAttribute, o.Key)
			}
		}
	}
	for reason, n := range drops {
		p.dropped(ctx, reason, n)
		p.logger.Warn("dropped ai gateway spans no project could own",
			zap.String("reason", reason), zap.Int("spans", n))
	}
	if out.SpanCount() == 0 {
		return out, processorhelper.ErrSkipProcessingData
	}
	return out, nil
}
