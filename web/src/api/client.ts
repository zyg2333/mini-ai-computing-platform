import createClient, { type ClientOptions } from "openapi-fetch";
import type { components, paths } from "./schema";

type ErrorBody = components["schemas"]["Error"];

export class ApiError extends Error {
  readonly code?: ErrorBody["code"];
  readonly details?: ErrorBody["details"];

  constructor(body?: ErrorBody, options?: ErrorOptions) {
    super(body?.message || "无法连接到后端", options);
    this.code = body?.code;
    this.details = body?.details;
  }
}

export function createApiClient(fetch?: ClientOptions["fetch"]) {
  const client = createClient<paths>({
    baseUrl: window.location.origin,
    fetch,
  });
  return {
    async getSystem(signal: AbortSignal) {
      const { data, error } = await client
        .GET("/api/system", {
          signal: AbortSignal.any([signal, AbortSignal.timeout(3000)]),
        })
        .catch((cause: unknown) => {
          throw new ApiError(undefined, { cause });
        });
      if (!data) throw new ApiError(error);
      return data;
    },
  };
}

export type ApiClient = ReturnType<typeof createApiClient>;
