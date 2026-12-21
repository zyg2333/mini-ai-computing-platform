// Stream raw API events from a captured resourceVersion on the dedicated cluster.
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { createInterface } from "node:readline";
import { appendFileSync } from "node:fs";

export function watchEvents(report, file, path, params, inspect, timeoutSeconds = 660) {
    params.set("watch", "true");
    params.set("timeoutSeconds", String(timeoutSeconds));
    const child = spawn("kubectl", ["--context", "kind-mini-ai-gate", "--request-timeout=" + (timeoutSeconds + 10) + "s", "get", "--raw", path + params],
        { stdio: ["ignore", "pipe", "inherit"] });
    const lines = createInterface({ input: child.stdout });
    let latest, error;
    child.on("error", err => { error = err; });
    lines.on("line", line => {
        try {
            const event = { time: new Date().toISOString(), ...JSON.parse(line) };
            appendFileSync(report + "/" + file + ".jsonl", JSON.stringify(event) + "\n");
            assert.ok(["ADDED", "MODIFIED", "DELETED"].includes(event.type), "watch gap or error");
            inspect(event);
            latest = event;
        } catch (err) { error = err; }
    });
    function assertAlive() {
        if (error) throw error;
        if (child.exitCode !== null || child.signalCode) throw new Error(file + " watch ended prematurely");
    }
    return {
        assertAlive,
        latest() { assertAlive(); return latest; },
        stop() { child.kill(); },
    };
}
