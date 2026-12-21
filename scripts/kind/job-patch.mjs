export const resultSync = "mini-ai-platform.io/result-sync";

// Callers establish ownership. Reject changes between their read and PATCH.
export function resultSyncPatch({ uid, labels, finalizers = [] }) {
    const index = finalizers.indexOf(resultSync);
    if (index < 0) return;
    const path = "/metadata/finalizers/" + index;
    return [
        { op: "test", path: "/metadata/uid", value: uid },
        { op: "test", path: "/metadata/labels", value: labels },
        { op: "test", path, value: resultSync },
        { op: "remove", path },
    ];
}
