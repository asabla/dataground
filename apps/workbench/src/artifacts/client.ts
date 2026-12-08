import type { DataGroundClient } from "../contracts/client";
import {
  decodeErrorEnvelope,
  isNonEmptyUtf8String,
  isNonnegativeInteger,
  isPositiveInteger,
  isRecord,
} from "../contracts/decoders";
import type { components } from "../contracts/openapi.gen";
import { isTimestamp } from "../contracts/timestamps";

interface InvocationArtifactMetadata {
  createdAt: string;
  createdBy: string;
  generation: number;
  id: string;
  isolationDomainId: string;
  labels?: Record<string, string>;
  provenance?: {
    requestCorrelationId?: string;
    sourceRevision?: string;
  };
  updatedAt: string;
  version: number;
}

export interface InvocationArtifact {
  digest: string;
  invocationId: string;
  kind: string;
  mediaType: string;
  metadata: InvocationArtifactMetadata;
  name: string;
  sensitive: boolean;
  sizeBytes: number;
  state: string;
}
type ErrorEnvelope = components["schemas"]["ErrorEnvelope"];

export interface InvocationArtifactReference {
  artifactId: string;
  invocationId: string;
  isolationDomainId: string;
}

export interface ArtifactFailure {
  code: string;
  correlationId?: string;
  message: string;
  retryable: boolean;
  status?: number;
}

export type ArtifactResult =
  | { artifact: InvocationArtifact; ok: true }
  | { error: ArtifactFailure; ok: false };

const artifactPath =
  "/v1/isolation-domains/{isolationDomainId}/invocations/{invocationId}/artifacts/{artifactId}";
const resourcePatterns = {
  artifactId: /^art_[0-9a-z]{20,32}$/u,
  invocationId: /^inv_[0-9a-z]{20,32}$/u,
  isolationDomainId: /^iso_[0-9a-z]{20,32}$/u,
};
const digestPattern = /^sha256:[0-9a-f]{64}$/u;
const labelKeyPattern = /^[a-z][a-z0-9._/-]{0,62}$/u;
const statePattern = /^[a-z][a-z0-9-]{0,63}$/u;

function validReference(reference: InvocationArtifactReference): boolean {
  return (
    resourcePatterns.artifactId.test(reference.artifactId) &&
    resourcePatterns.invocationId.test(reference.invocationId) &&
    resourcePatterns.isolationDomainId.test(reference.isolationDomainId)
  );
}

function validLabels(value: unknown): value is Record<string, string> | undefined {
  if (value === undefined) {
    return true;
  }
  if (!isRecord(value) || Object.keys(value).length > 32) {
    return false;
  }
  return Object.entries(value).every(
    ([key, entry]) => labelKeyPattern.test(key) && typeof entry === "string" && entry.length <= 256,
  );
}

function validProvenance(
  value: unknown,
): value is InvocationArtifactMetadata["provenance"] | undefined {
  if (value === undefined) {
    return true;
  }
  if (
    !isRecord(value) ||
    Object.keys(value).some((key) => !["sourceRevision", "requestCorrelationId"].includes(key))
  ) {
    return false;
  }
  return [value.sourceRevision, value.requestCorrelationId].every(
    (entry) => entry === undefined || isNonEmptyUtf8String(entry, 128),
  );
}

function decodeArtifact(
  value: unknown,
  reference: InvocationArtifactReference,
): InvocationArtifact | undefined {
  if (!isRecord(value) || !isRecord(value.metadata)) {
    return undefined;
  }
  const metadata = value.metadata;
  if (
    metadata.id !== reference.artifactId ||
    metadata.isolationDomainId !== reference.isolationDomainId ||
    value.invocationId !== reference.invocationId ||
    !isPositiveInteger(metadata.generation) ||
    !isPositiveInteger(metadata.version) ||
    !isTimestamp(metadata.createdAt) ||
    !isTimestamp(metadata.updatedAt) ||
    !isNonEmptyUtf8String(metadata.createdBy, 128) ||
    !validLabels(metadata.labels) ||
    !validProvenance(metadata.provenance) ||
    !isNonEmptyUtf8String(value.name, 255) ||
    !isNonEmptyUtf8String(value.kind, 64, statePattern) ||
    !isNonEmptyUtf8String(value.mediaType, 255) ||
    !isNonnegativeInteger(value.sizeBytes) ||
    !isNonEmptyUtf8String(value.digest, 71, digestPattern) ||
    !isNonEmptyUtf8String(value.state, 64, statePattern) ||
    typeof value.sensitive !== "boolean"
  ) {
    return undefined;
  }
  return {
    digest: value.digest,
    invocationId: value.invocationId,
    kind: value.kind,
    mediaType: value.mediaType,
    metadata: {
      createdAt: metadata.createdAt,
      createdBy: metadata.createdBy,
      generation: metadata.generation,
      id: metadata.id,
      isolationDomainId: metadata.isolationDomainId,
      ...(metadata.labels === undefined ? undefined : { labels: metadata.labels }),
      ...(metadata.provenance === undefined ? undefined : { provenance: metadata.provenance }),
      updatedAt: metadata.updatedAt,
      version: metadata.version,
    },
    name: value.name,
    sensitive: value.sensitive,
    sizeBytes: value.sizeBytes,
    state: value.state,
  };
}

function failure(
  code: string,
  message: string,
  retryable = false,
): { ok: false; error: ArtifactFailure } {
  return { error: { code, message, retryable }, ok: false };
}

function failedResult(
  error: ErrorEnvelope | undefined,
  status: number,
): { ok: false; error: ArtifactFailure } {
  const problem = decodeErrorEnvelope(error);
  if (problem) {
    return {
      error: {
        code: problem.code,
        correlationId: problem.correlationId,
        message: problem.message,
        retryable: problem.retryable,
        status,
      },
      ok: false,
    };
  }
  return {
    error: {
      code: "WORKBENCH_INVALID_RESPONSE",
      message: "DataGround returned artifact metadata the Workbench could not interpret.",
      retryable: false,
      status,
    },
    ok: false,
  };
}

export async function readInvocationArtifact(
  client: DataGroundClient,
  reference: InvocationArtifactReference,
): Promise<ArtifactResult> {
  if (!validReference(reference)) {
    return failure("WORKBENCH_INVALID_REFERENCE", "The invocation artifact reference is invalid.");
  }
  try {
    const { data, error, response } = await client.GET(artifactPath, {
      params: { path: reference },
    });
    if (!data) {
      return failedResult(error, response.status);
    }
    const artifact = decodeArtifact(data, reference);
    return artifact
      ? { artifact, ok: true }
      : failure(
          "WORKBENCH_ARTIFACT_SCOPE_MISMATCH",
          "DataGround returned artifact metadata outside the requested scope or contract.",
        );
  } catch {
    return failure(
      "WORKBENCH_NETWORK_UNAVAILABLE",
      "The Workbench could not reach DataGround to read artifact metadata.",
      true,
    );
  }
}

export type InvocationArtifactListReference = Pick<
  InvocationArtifactReference,
  "isolationDomainId" | "invocationId"
>;
export type ArtifactListResult =
  | { ok: true; page: { items: InvocationArtifact[]; nextCursor?: string } }
  | { ok: false; error: ArtifactFailure };

export async function listInvocationArtifacts(
  client: DataGroundClient,
  reference: InvocationArtifactListReference,
  cursor?: string,
): Promise<ArtifactListResult> {
  const cursorPattern = /^[A-Za-z0-9_-]{1,512}$/u;
  if (
    !resourcePatterns.invocationId.test(reference.invocationId) ||
    !resourcePatterns.isolationDomainId.test(reference.isolationDomainId) ||
    (cursor !== undefined && !cursorPattern.test(cursor))
  )
    return failure(
      "WORKBENCH_INVALID_REFERENCE",
      "The artifact list reference or cursor is invalid.",
    );
  try {
    const { data, error, response } = await client.GET(
      "/v1/isolation-domains/{isolationDomainId}/invocations/{invocationId}/artifacts",
      { params: { path: reference, query: { limit: 50, ...(cursor ? { cursor } : {}) } } },
    );
    if (!response.ok || !data) return failedResult(error, response.status);
    const page: unknown = data;
    const invalid = () =>
      failure(
        "WORKBENCH_ARTIFACT_PAGE_INVALID",
        "DataGround returned an artifact page outside the requested scope or contract.",
      );
    if (
      !isRecord(page) ||
      !Array.isArray(page.items) ||
      page.items.length > 50 ||
      (page.nextCursor !== undefined &&
        (typeof page.nextCursor !== "string" ||
          !cursorPattern.test(page.nextCursor) ||
          page.nextCursor === cursor ||
          page.items.length === 0))
    )
      return invalid();
    const items: InvocationArtifact[] = [];
    const ids = new Set<string>();
    for (const value of page.items) {
      if (
        !isRecord(value) ||
        !isRecord(value.metadata) ||
        typeof value.metadata.id !== "string" ||
        !resourcePatterns.artifactId.test(value.metadata.id) ||
        ids.has(value.metadata.id)
      )
        return invalid();
      const artifact = decodeArtifact(value, { ...reference, artifactId: value.metadata.id });
      if (!artifact) return invalid();
      ids.add(artifact.metadata.id);
      items.push(artifact);
    }
    return {
      ok: true,
      page: {
        items,
        ...(typeof page.nextCursor === "string" ? { nextCursor: page.nextCursor } : {}),
      },
    };
  } catch {
    return failure(
      "WORKBENCH_NETWORK_UNAVAILABLE",
      "The Workbench could not reach DataGround to list artifacts.",
      true,
    );
  }
}

export const scopeArtifactStates = ["pending", "available", "failed", "deleted"] as const;
export type ScopeArtifactState = (typeof scopeArtifactStates)[number];
export interface ScopeArtifact extends InvocationArtifact {
  serviceId: string;
  serviceName: string;
  revisionId: string;
}
export type ScopeArtifactListResult =
  | { ok: true; page: { items: ScopeArtifact[]; nextCursor?: string } }
  | { ok: false; error: ArtifactFailure };
export async function listScopeArtifacts(
  client: DataGroundClient,
  isolationDomainId: string,
  state?: ScopeArtifactState,
  cursor?: string,
): Promise<ScopeArtifactListResult> {
  const cursorPattern = /^[A-Za-z0-9_-]{1,512}$/u;
  if (
    !resourcePatterns.isolationDomainId.test(isolationDomainId) ||
    (state !== undefined && !scopeArtifactStates.includes(state)) ||
    (cursor !== undefined && !cursorPattern.test(cursor))
  )
    return failure(
      "WORKBENCH_INVALID_ARTIFACT_QUERY",
      "The artifact scope, state or cursor is invalid.",
    );
  try {
    const { data, error, response } = await client.GET(
      "/v1/isolation-domains/{isolationDomainId}/artifacts",
      {
        params: {
          path: { isolationDomainId },
          query: { limit: 50, ...(state ? { state } : {}), ...(cursor ? { cursor } : {}) },
        },
      },
    );
    if (!response.ok || !data) return failedResult(error, response.status);
    const page: unknown = data;
    const invalid = () =>
      failure(
        "WORKBENCH_ARTIFACT_PAGE_INVALID",
        "DataGround returned artifacts outside the requested scope or filter.",
      );
    if (
      !isRecord(page) ||
      !Array.isArray(page.items) ||
      page.items.length > 50 ||
      (page.nextCursor !== undefined &&
        (typeof page.nextCursor !== "string" ||
          !cursorPattern.test(page.nextCursor) ||
          page.nextCursor === cursor ||
          page.items.length === 0))
    )
      return invalid();
    const items: ScopeArtifact[] = [];
    const ids = new Set<string>();
    for (const value of page.items) {
      if (
        !isRecord(value) ||
        !isRecord(value.metadata) ||
        !isNonEmptyUtf8String(value.metadata.id, 36, resourcePatterns.artifactId) ||
        !isNonEmptyUtf8String(value.invocationId, 36, resourcePatterns.invocationId) ||
        !isNonEmptyUtf8String(value.serviceId, 36, /^svc_[0-9a-z]{20,32}$/u) ||
        !isNonEmptyUtf8String(value.revisionId, 36, /^rev_[0-9a-z]{20,32}$/u) ||
        !isNonEmptyUtf8String(value.serviceName, 255)
      )
        return invalid();
      const artifact = decodeArtifact(value, {
        isolationDomainId,
        invocationId: value.invocationId,
        artifactId: value.metadata.id,
      });
      if (
        !artifact ||
        ids.has(artifact.metadata.id) ||
        (state !== undefined && artifact.state !== state)
      )
        return invalid();
      ids.add(artifact.metadata.id);
      items.push({
        ...artifact,
        serviceId: value.serviceId,
        serviceName: value.serviceName,
        revisionId: value.revisionId,
      });
    }
    return {
      ok: true,
      page: {
        items,
        ...(typeof page.nextCursor === "string" ? { nextCursor: page.nextCursor } : {}),
      },
    };
  } catch {
    return failure(
      "WORKBENCH_ARTIFACT_DISCOVERY_UNAVAILABLE",
      "The Workbench could not reach DataGround to list artifacts.",
      true,
    );
  }
}
