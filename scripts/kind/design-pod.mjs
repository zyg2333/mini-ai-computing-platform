export const worker = "mini-ai-gate-worker";
export const runKey = "mini-ai-platform.io/design-run";

export function createPodTracker() {
    const active = new Set();
    let seen = false;
    return {
        observe({ type, object }) {
            const { uid } = object.metadata;
            if (type === "DELETED") active.delete(uid);
            else active.add(uid);
            if (type === "ADDED") seen = true;
        },
        allDeleted() { return seen && active.size === 0; },
    };
}

export function controlledBy(pod, jobUID) {
    return pod.metadata.ownerReferences?.some(ref => ref.controller && ref.uid === jobUID);
}

// A deletion timestamp can precede container shutdown by the grace period.
export function containerRunningState(pod, name) {
    return pod.status.containerStatuses?.find(c => c.name === name)?.state?.running;
}

export function runningContainer(pod, name) {
    if (pod?.status?.phase !== "Running" || pod.metadata.deletionTimestamp) return;
    return containerRunningState(pod, name);
}

export function blockerStartedAt(pod) {
    const start = runningContainer(pod, "hold")?.startedAt;
    if (Number.isFinite(Date.parse(start))) return start;
}
