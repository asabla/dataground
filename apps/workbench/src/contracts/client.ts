import createClient from "openapi-fetch";

import type { operations, paths } from "./openapi.gen";

export interface DataGroundClientOptions {
  bearerToken?: string;
  fetch?: typeof globalThis.fetch;
}

/**
 * Creates a typed DataGround client without embedding a production endpoint.
 * Authentication and isolation authorization remain the caller's responsibility.
 */
export function createDataGroundClient(
  baseUrl: string,
  { bearerToken, fetch }: DataGroundClientOptions = {},
) {
  const client = createClient<paths>({
    baseUrl,
    ...(fetch === undefined ? {} : { fetch }),
    ...(bearerToken === undefined ? {} : { headers: { Authorization: `Bearer ${bearerToken}` } }),
  });
  // Return raw responses where the caller must bound the body before parsing.
  function rawRead(path: string, signal: AbortSignal, headers = new Headers()): Promise<Response> {
    if (bearerToken !== undefined) headers.set("Authorization", `Bearer ${bearerToken}`);
    return (fetch ?? globalThis.fetch)(`${baseUrl.replace(/\/$/u, "")}${path}`, {
      method: "GET",
      headers,
      signal,
      cache: "no-store",
      credentials: "omit",
      redirect: "error",
    });
  }
  return Object.assign(client, {
    fetchArtifactContent(
      reference: operations["readInvocationArtifactContent"]["parameters"]["path"],
      signal: AbortSignal,
    ): Promise<Response> {
      const path = `/v1/isolation-domains/${encodeURIComponent(reference.isolationDomainId)}/invocations/${encodeURIComponent(reference.invocationId)}/artifacts/${encodeURIComponent(reference.artifactId)}/content`;
      return rawRead(path, signal);
    },
    fetchInvocationEvents(
      reference: operations["streamInvocationEvents"]["parameters"]["path"],
      afterSequence: number,
      signal: AbortSignal,
    ): Promise<Response> {
      const path = `/v1/isolation-domains/${encodeURIComponent(reference.isolationDomainId)}/invocations/${encodeURIComponent(reference.invocationId)}/events?limit=200`;
      const headers = new Headers({ Accept: "text/event-stream" });
      if (afterSequence > 0) headers.set("Last-Event-ID", String(afterSequence));
      return rawRead(path, signal, headers);
    },
  });
}

export type DataGroundClient = ReturnType<typeof createDataGroundClient>;
