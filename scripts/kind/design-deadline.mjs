import timers from "node:timers/promises";

// The timer and the UTC timestamps in the report can diverge during clock
// adjustments. Allow up to 10s of extra waiting before rejecting the evidence.
export async function waitForHold(startedAt, signal) {
    const holdMs = 30000;
    const extraMs = 10000;
    const until = Date.parse(startedAt) + holdMs;
    let budget = holdMs + extraMs;
    let delay = holdMs;
    while (delay <= budget) {
        await timers.setTimeout(delay, null, { signal });
        budget -= delay;
        const current = Date.now();
        if (current >= until) return new Date(current).toISOString();
        delay = until - current;
    }
    throw new Error("Insufficient evidence: UTC clock did not advance 30s during hold");
}

// Only exhausting the process budget ends a query normally. API errors and
// identity mismatches invalidate the run.
export function beforeDeadline(limit, query) {
    const remaining = limit - Date.now();
    if (remaining <= 0) return;
    try {
        return query(remaining);
    } catch (error) {
        if (error.code !== "ETIMEDOUT" || Date.now() < limit) throw error;
    }
}

// Return the last confirmed Job so the caller can save it before judging the result.
export async function observeDeadline(started, limit, readJob, signal) {
    let current = started;
    for (;;) {
        signal?.throwIfAborted();
        const snapshot = beforeDeadline(limit, readJob);
        if (!snapshot) break;
        current = snapshot;
        if (current.status.conditions?.some(c => c.type === "Failed" && c.status === "True")) break;
        const delay = Math.min(1000, limit - Date.now());
        if (delay > 0) await timers.setTimeout(delay, null, { signal });
    }
    return current;
}
