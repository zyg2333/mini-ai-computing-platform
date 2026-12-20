export const worker = "mini-ai-gate-worker";
export const runKey = "mini-ai-platform.io/design-run";

export function controlledBy(pod, jobUID) {
    return pod.metadata.ownerReferences?.some(ref => ref.controller && ref.uid === jobUID);
}

export function runningContainer(pod, name) {
    if (pod?.status?.phase !== "Running" || pod.metadata.deletionTimestamp) return;
    return pod.status.containerStatuses?.find(c => c.name === name)?.state?.running;
}

export function blockerStartedAt(pod) {
    const start = runningContainer(pod, "hold")?.startedAt;
    if (Number.isFinite(Date.parse(start))) return start;
}
