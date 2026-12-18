import createClient, { type ClientOptions } from "openapi-fetch";
import type { components, paths } from "./schema";

export type SubmitTaskFields = Record<
  keyof components["schemas"]["SubmitTask"],
  string
>;

type ErrorBody = components["schemas"]["Error"];

export class ApiError extends Error {
  readonly kind: "api" | "connection";
  readonly code?: ErrorBody["code"];
  readonly details?: ErrorBody["details"];

  constructor(body?: ErrorBody, options?: ErrorOptions) {
    // 代理也可能返回 JSON，不能仅凭 message 把它当成 API 错误。
    const isApiError =
      typeof body?.code === "string" &&
      body.code.length > 0 &&
      typeof body.message === "string" &&
      body.message.length > 0;
    super(isApiError ? body.message : "无法连接到后端", options);
    this.kind = isApiError ? "api" : "connection";
    if (isApiError) {
      this.code = body.code;
      this.details = body.details;
    }
  }
}

async function readResponse<T>(
  request: Promise<{ data?: T; error?: ErrorBody }>,
) {
  const { data, error } = await request.catch((cause: unknown) => {
    throw new ApiError(undefined, { cause });
  });
  if (!data) throw new ApiError(error);
  return data;
}

function querySignal(signal: AbortSignal) {
  return AbortSignal.any([signal, AbortSignal.timeout(3000)]);
}

export function createApiClient(fetch?: ClientOptions["fetch"]) {
  const client = createClient<paths>({
    // Node 的 Request 需要绝对 URL，用当前页面的源解析契约中的相对路径。
    baseUrl: window.location.origin,
    fetch,
  });
  return {
    getSystem(signal: AbortSignal) {
      return readResponse(
        client.GET("/api/system", { signal: querySignal(signal) }),
      );
    },
    submitTask({ name, requestedGpus }: SubmitTaskFields) {
      const raw = requestedGpus.replace(/^(-?)0+(?=\d)/, "$1");
      return readResponse(
        client.POST("/api/tasks", {
          body: { name, requestedGpus: Number(raw) },
          // JS 浮点数可能把小数舍入成合法整数，或把 int64 舍入到越界。
          // 只允许 JSON 数字原样写入，其余输入仍交给服务端判错。
          bodySerializer: (body) => {
            if (String(body.requestedGpus) === raw) return JSON.stringify(body);
            const number = /^-?\d+(\.\d+)?([eE][+-]?\d+)?$/.test(raw)
              ? raw
              : "null";
            return `{"name":${JSON.stringify(body.name)},"requestedGpus":${number}}`;
          },
          signal: AbortSignal.timeout(3000),
        }),
      );
    },
    listTasks(signal: AbortSignal) {
      return readResponse(
        client.GET("/api/tasks", { signal: querySignal(signal) }),
      );
    },
  };
}

export type ApiClient = ReturnType<typeof createApiClient>;
