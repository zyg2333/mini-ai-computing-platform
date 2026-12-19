import createClient, { type ClientOptions } from "openapi-fetch";
import type { components, operations, paths } from "./schema";

type SubmitTask = components["schemas"]["SubmitTask"];
// 申请量以数字原文传入，避免序列化前丢失精度。
export type TaskSubmission = Omit<SubmitTask, "requestedGpus"> & {
  requestedGpus: string;
};
type ErrorBody = components["schemas"]["Error"];
export type TaskOperation = components["schemas"]["TaskOperation"];
export type TaskQuery = NonNullable<
  operations["listTasks"]["parameters"]["query"]
>;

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

const requestTimeoutMs = 3000;

function querySignal(signal: AbortSignal) {
  return AbortSignal.any([signal, AbortSignal.timeout(requestTimeoutMs)]);
}

// JS 浮点数可能把小数舍入成整数，或把 int64 舍入到越界。
// 仅替换首个字段的占位值，其余字段始终交给 JSON.stringify 处理。
function serializeTask(body: SubmitTask, literal: string) {
  const { requestedGpus, ...rest } = body;
  if (String(requestedGpus) === literal) return JSON.stringify(body);
  const json = JSON.stringify({ requestedGpus: null, ...rest });
  if (!/^-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][+-]?\d+)?$/.test(literal))
    return json;
  return json.replace('"requestedGpus":null', `"requestedGpus":${literal}`);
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
    submitTask({ requestedGpus, ...fields }: TaskSubmission) {
      return readResponse(
        client.POST("/api/tasks", {
          body: { ...fields, requestedGpus: Number(requestedGpus) },
          bodySerializer: (task) => serializeTask(task, requestedGpus),
          signal: AbortSignal.timeout(requestTimeoutMs),
        }),
      );
    },
    changeTask({ id, operation }: { id: string; operation: TaskOperation }) {
      return readResponse(
        client.POST(`/api/tasks/{id}/${operation}`, {
          params: { path: { id } },
          signal: AbortSignal.timeout(requestTimeoutMs),
        }),
      );
    },
    listTasks(query: TaskQuery, signal: AbortSignal) {
      return readResponse(
        client.GET("/api/tasks", {
          params: { query },
          signal: querySignal(signal),
        }),
      );
    },
    getTask(id: string, signal: AbortSignal) {
      return readResponse(
        client.GET("/api/tasks/{id}", {
          params: { path: { id } },
          signal: querySignal(signal),
        }),
      );
    },
    getCluster(signal: AbortSignal) {
      return readResponse(
        client.GET("/api/cluster", { signal: querySignal(signal) }),
      );
    },
  };
}

export type ApiClient = ReturnType<typeof createApiClient>;
