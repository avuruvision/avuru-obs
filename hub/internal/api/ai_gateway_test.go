package api

import (
	"errors"
	"net/http"
	"testing"

	"github.com/avuru/avuru-obs/hub/internal/aigateway"
)

// aiGatewayError and aiGatewayUpstreamName are declared for the key-CRUD
// handlers of a later task, but the mapping contract belongs to this task
// (it is what handleAIGatewayStatus's sibling handlers will rely on), so it
// is tested directly here rather than left unexercised.
func TestAIGatewayErrorMapping(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		status int
	}{
		{"not found", aigateway.ErrNotFound, http.StatusNotFound},
		{"unavailable", aigateway.ErrUnavailable, http.StatusBadGateway},
		{"upstream error", &aigateway.UpstreamError{Status: 429, Body: "rate limited"}, http.StatusBadGateway},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var ae *apiError
			got := aiGatewayError(tc.err)
			if !errors.As(got, &ae) {
				t.Fatalf("aiGatewayError(%v) = %v, want *apiError", tc.err, got)
			}
			if ae.status != tc.status {
				t.Errorf("status = %d, want %d", ae.status, tc.status)
			}
		})
	}

	other := errors.New("boom")
	if got := aiGatewayError(other); got != other {
		t.Errorf("unmapped error must pass through unchanged: got %v", got)
	}
}

func TestAIGatewayUpstreamName(t *testing.T) {
	got := aiGatewayUpstreamName("payments", "wl1", "k1")
	want := "avuru:payments:wl1:k1"
	if got != want {
		t.Errorf("aiGatewayUpstreamName = %q, want %q", got, want)
	}
}
