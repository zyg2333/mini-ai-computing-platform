import timers from "node:timers/promises";

export function blockerStartedAt(pod) {
    if (pod.metadata.deletionTimestamp || pod.status?.phase !== "Running") return;
    const holder = pod.status.containerStatuses?.find(c => c.name === "hold");
    const start = holder?.state?.running?.startedAt;
    if (Number.isFinite(Date.parse(start))) return start;
}

// Return the last confirmed Job so the caller can save it before judging the result.
export async function observeDeadline(started, limit, readJob, signal) {
    let current = started;
    for (;;) {
        signal?.throwIfAborted();
        const remaining = limit - Date.now();
        if (remaining <= 0) break;
        try {
            current = readJob(remaining);
        } catch (error) {
            // Only the local process budget expiring ends observation normally.
            // API errors, invalid responses and identity mismatches invalidate the run.
            if (error.code !== "ETIMEDOUT" || Date.now() < limit) throw error;
            break;
        }
        if (current.status.conditions?.some(c => c.type === "Failed" && c.status === "True")) break;
        const delay = Math.min(1000, limit - Date.now());
        if (delay > 0) await timers.setTimeout(delay, null, { signal });
    }
    return current;
}
