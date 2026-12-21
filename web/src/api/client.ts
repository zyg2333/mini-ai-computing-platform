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

// 没有合格节点时，任意正 int64 申请都可能入队。保留超出 JS 安全
// 整数范围的数字原文，浏览器无法提供原文时用 null 表示精确值不可用。
type ExactRequests<T> = T extends object
  ? {
      [K in keyof T]: K extends "requestedGpus"
        ? T[K] | string | null
        : ExactRequests<T[K]>;
    }
  : T;

export type TaskResponse<K extends keyof components["schemas"]> = ExactRequests<
  components["schemas"][K]
>;

export type TaskExecution = NonNullable<TaskResponse<"TaskExecution">>;

async function readTaskResponse<
  K extends "Task" | "TaskChange" | "TaskList" | "TaskDetail",
>(
  request: Promise<{ data?: string; error?: ErrorBody }>,
): Promise<TaskResponse<K>> {
  const text = await readResponse(request);
  try {
    const data: TaskResponse<K> = JSON.parse(
      text,
      (key: string, value: unknown, context?: { source?: string }) => {
        if (
          key === "requestedGpus" &&
          typeof value === "number" &&
          !Number.isSafeInteger(value)
        ) {
          return context?.source ?? null;
        }
        return value;
      },
    );
    if (!data) throw new TypeError("Empty task response");
    return data;
  } catch (cause) {
    throw new ApiError(undefined, { cause });
  }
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
      return readTaskResponse<"Task">(
        client.POST("/api/tasks", {
          parseAs: "text",
          body: { ...fields, requestedGpus: Number(requestedGpus) },
          bodySerializer: (task) => serializeTask(task, requestedGpus),
          signal: AbortSignal.timeout(requestTimeoutMs),
        }),
      );
    },
    changeTask({ id, operation }: { id: string; operation: TaskOperation }) {
      return readTaskResponse<"TaskChange">(
        client.POST(`/api/tasks/{id}/${operation}`, {
          parseAs: "text",
          params: { path: { id } },
          signal: AbortSignal.timeout(requestTimeoutMs),
        }),
      );
    },
    listTasks(query: TaskQuery, signal: AbortSignal) {
      return readTaskResponse<"TaskList">(
        client.GET("/api/tasks", {
          parseAs: "text",
          params: { query },
          signal: querySignal(signal),
        }),
      );
    },
    getTask(id: string, signal: AbortSignal) {
      return readTaskResponse<"TaskDetail">(
        client.GET("/api/tasks/{id}", {
          parseAs: "text",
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
