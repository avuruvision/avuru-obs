"use client";

import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiDelete, apiGet, apiPost, apiPut } from "@/lib/api";
import { useProject } from "@/lib/project-context";
import { queryKeys } from "@/lib/query-keys";
import type {
  AIGatewayKeysResponse,
  AIGatewayStatus,
  AIPolicy,
  AIWorkload,
  AIWorkloadRequest,
  AIWorkloadUsage,
  AIWorkloadsResponse,
  CreateAIGatewayKeyRequest,
  CreatedAIGatewayKey,
} from "@/lib/api-types";

// Every call carries the project header: the hub authorizes each route on
// THAT project (a grant on it), never on a global role.
const base = "/api/v1/ai";

export function useAIGatewayStatus() {
  const { project } = useProject();
  return useQuery({
    queryKey: queryKeys.aiGateway(project),
    queryFn: () => apiGet<AIGatewayStatus>(`${base}/gateway`, undefined, { project }),
    staleTime: 30_000,
  });
}

export function useAIWorkloads() {
  const { project } = useProject();
  return useQuery({
    queryKey: queryKeys.aiWorkloads(project),
    queryFn: () => apiGet<AIWorkloadsResponse>(`${base}/workloads`, undefined, { project }),
  });
}

function useInvalidate(keys: (p: string) => readonly unknown[]) {
  const qc = useQueryClient();
  const { project } = useProject();
  return () => {
    void qc.invalidateQueries({ queryKey: keys(project) });
  };
}

export function useCreateAIWorkload() {
  const { project } = useProject();
  const invalidate = useInvalidate(queryKeys.aiWorkloads);
  return useMutation({
    mutationFn: (input: AIWorkloadRequest) =>
      apiPost<AIWorkload>(`${base}/workloads`, input, { project }),
    onSuccess: invalidate,
  });
}

export function useUpdateAIWorkload() {
  const { project } = useProject();
  const invalidate = useInvalidate(queryKeys.aiWorkloads);
  return useMutation({
    mutationFn: ({ id, ...input }: AIWorkloadRequest & { id: string }) =>
      apiPut<AIWorkload>(`${base}/workloads/${encodeURIComponent(id)}`, input, { project }),
    onSuccess: invalidate,
  });
}

export function useDeleteAIWorkload() {
  const { project } = useProject();
  const invalidate = useInvalidate(queryKeys.aiWorkloads);
  return useMutation({
    mutationFn: (id: string) =>
      apiDelete(`${base}/workloads/${encodeURIComponent(id)}`, { project }),
    onSuccess: invalidate,
  });
}

export function useAIGatewayKeys(workloadId: string | null) {
  const { project } = useProject();
  return useQuery({
    queryKey: queryKeys.aiGatewayKeys(project, workloadId ?? ""),
    queryFn: () =>
      apiGet<AIGatewayKeysResponse>(`${base}/workloads/${encodeURIComponent(workloadId ?? "")}/keys`, undefined, { project }),
    enabled: !!workloadId,
  });
}

function useInvalidateKeys(workloadId: string) {
  const qc = useQueryClient();
  const { project } = useProject();
  return () => {
    void qc.invalidateQueries({ queryKey: queryKeys.aiGatewayKeys(project, workloadId) });
    void qc.invalidateQueries({ queryKey: queryKeys.aiWorkloadUsage(project, workloadId) });
  };
}

// Create returns the raw key exactly once; the caller shows it in a reveal
// panel and never stores it.
export function useCreateAIGatewayKey(workloadId: string) {
  const { project } = useProject();
  const invalidate = useInvalidateKeys(workloadId);
  return useMutation({
    mutationFn: (input: CreateAIGatewayKeyRequest) =>
      apiPost<CreatedAIGatewayKey>(`${base}/workloads/${encodeURIComponent(workloadId)}/keys`, input, { project }),
    onSuccess: invalidate,
  });
}

export function useRevokeAIGatewayKey(workloadId: string) {
  const { project } = useProject();
  const invalidate = useInvalidateKeys(workloadId);
  return useMutation({
    mutationFn: (keyId: string) =>
      apiDelete(`${base}/workloads/${encodeURIComponent(workloadId)}/keys/${encodeURIComponent(keyId)}`, { project }),
    onSuccess: invalidate,
  });
}

export function useRotateAIGatewayKey(workloadId: string) {
  const { project } = useProject();
  const invalidate = useInvalidateKeys(workloadId);
  return useMutation({
    mutationFn: (keyId: string) =>
      apiPost<CreatedAIGatewayKey>(`${base}/workloads/${encodeURIComponent(workloadId)}/keys/${encodeURIComponent(keyId)}/rotate`, {}, { project }),
    onSuccess: invalidate,
  });
}

export function useAIGatewayPolicy(workloadId: string, keyId: string | null) {
  const { project } = useProject();
  return useQuery({
    queryKey: queryKeys.aiGatewayPolicy(project, workloadId, keyId ?? ""),
    queryFn: () =>
      apiGet<AIPolicy>(`${base}/workloads/${encodeURIComponent(workloadId)}/keys/${encodeURIComponent(keyId ?? "")}/policy`, undefined, { project }),
    enabled: !!keyId,
  });
}

export function useSetAIGatewayPolicy(workloadId: string, keyId: string) {
  const qc = useQueryClient();
  const { project } = useProject();
  return useMutation({
    mutationFn: (policy: AIPolicy) =>
      apiPut<AIPolicy>(`${base}/workloads/${encodeURIComponent(workloadId)}/keys/${encodeURIComponent(keyId)}/policy`, policy, { project }),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: queryKeys.aiGatewayPolicy(project, workloadId, keyId) });
      void qc.invalidateQueries({ queryKey: queryKeys.aiWorkloadUsage(project, workloadId) });
    },
  });
}

export function useAIWorkloadUsage(workloadId: string | null) {
  const { project } = useProject();
  return useQuery({
    queryKey: queryKeys.aiWorkloadUsage(project, workloadId ?? ""),
    queryFn: () =>
      apiGet<AIWorkloadUsage>(`${base}/workloads/${encodeURIComponent(workloadId ?? "")}/usage`, undefined, { project }),
    enabled: !!workloadId,
    refetchInterval: 30_000,
  });
}
