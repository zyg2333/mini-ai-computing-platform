#!/usr/bin/env node
// Run from a checkout with Git, Node and the race-enabled Go toolchain.
import { execFile, execFileSync } from "node:child_process";
import { mkdtempSync, rmSync } from "node:fs";
import { availableParallelism, tmpdir } from "node:os";
import { join } from "node:path";
import { promisify } from "node:util";

const root = join(import.meta.dirname, "..");
const git = (cwd, ...args) => execFileSync("git", args, { cwd, encoding: "utf8" }).trim();
const revision = git(root, "rev-parse", "--verify", "HEAD");
const go = promisify(execFile);
/** @type {NodeJS.ProcessEnv} */
const env = { ...process.env, GOFLAGS: "", GOWORK: "off", GORACE: "" };
delete env.TASK_RELIABILITY_EXTRA_SEEDS;
const interrupt = new AbortController();
for (const signal of ["SIGHUP", "SIGINT", "SIGTERM"]) {
    process.on(signal, () => interrupt.abort(new Error(`收到 ${signal}，实验中断`)));
}

const full = ["./internal/...", "./cmd/platform"];
const concurrent = ["./internal/service", "-run", "^TestConcurrent(CompleteAndCancel|Completions)$"];
const variants = [
    { name: "基准", patch: null, repeats: 20 },
    { name: "A 只删写锁", patch: "remove-lock", repeats: 20 },
    { name: "B 删锁加先读后写", patch: "read-before-write", repeats: 20 },
    { name: "跳过重调度", patch: "skip-reschedule", repeats: 0 },
    { name: "重复释放", patch: "double-release", repeats: 0 },
];

// Go 1.27 marks t.Error/Fatal separately from t.Log in -json mode. An
// infrastructure failure can also call t.Fatal, even in a finished package.
const environmentError = /listen (tcp|udp)|bind:|permission denied|operation not permitted|no space left|too many open files|read-only file system|resource temporarily unavailable|disk I\/O error|unable to open database|context deadline exceeded|timed out|timeout|超时/i;

function evaluate(events, code, expected) {
    const status = new Map();
    const assertions = new Set();
    const races = new Set();
    for (const e of events) {
        const key = e.Test ? `${e.Package}:${e.Test}` : e.Package;
        if (e.FailedBuild || e.Action === "build-fail") throw Error("编译失败");
        if (["start", "run", "pass", "skip", "fail"].includes(e.Action)) status.set(key, e.Action);
        if (e.Output?.includes("WARNING: DATA RACE")) races.add(e.Package);
        if (/^(panic:|fatal error:|signal:)/m.test(e.Output)) throw Error(e.Output.trim());
        if (e.OutputType?.startsWith("error")) {
            if (environmentError.test(e.Output)) throw Error(e.Output.trim());
            assertions.add(key);
        }
    }

    for (const [key, action] of status) {
        if (action === "start" || action === "run") throw Error(`${key} 未结束`);
        if (action === "fail" && expected && expected.get(key) !== "pass") {
            throw Error(`${key} 未通过基准`);
        }
    }
    // A fatal assertion in a fixture can stop it before its nested t.Run calls.
    // Require every other baseline test and package, including both sets of 200.
    for (const [key, action] of expected ?? []) {
        if (status.has(key) && (action !== "pass" || status.get(key) !== "skip")) continue;
        if (![...assertions].some(parent => key.startsWith(parent + "/"))) {
            throw Error(`${key} 未运行`);
        }
    }
    const failed = [...status.keys()].filter(key => status.get(key) === "fail");
    for (const key of failed) {
        if (!assertions.has(key) && !races.has(key.split(":")[0]) &&
            !failed.some(child => child.startsWith(key + "/") || child.startsWith(key + ":"))) {
            throw Error(`${key} 失败但缺少断言或竞态报告`);
        }
    }
    if (code !== Number(failed.length > 0) || (races.size && !failed.length)) {
        throw Error(`go test 退出码 ${code} 与测试结果不符`);
    }
    return { status, failed: failed.filter(key => key.includes(":") || races.has(key)) };
}

async function run(cwd, label, args, expected) {
    const { signal } = interrupt;
    // -json enables verbose test2json output. An explicit -v would turn off
    // the error markers used to distinguish assertions from ordinary logs.
    const result = await go("go", ["test", "-race", "-count=1", "-json", ...args],
        { cwd, env, signal, maxBuffer: 64 * 1024 * 1024 }).catch(error => error);
    signal.throwIfAborted();
    try {
        if (result.signal || (result.code !== undefined && result.code !== 1)) {
            throw Error(`go test 异常退出 (${result.signal ?? result.code})`);
        }
        const events = result.stdout.trimEnd().split("\n").map(line => JSON.parse(line));
        const round = evaluate(events, result.code ?? 0, expected);
        const winners = events.find(e => e.Output?.includes("winners:"))?.Output.trim();
        console.log(`[${label}] ${round.failed.length ? "失败" : "通过"}`, winners ?? "");
        return { ...round, label };
    } catch (error) {
        console.error(`[${label}] 实验无效`, error.message);
        return { label, invalid: error.message, status: null, failed: [] };
    } finally {
        if (process.argv.includes("--verbose")) console.log(`--- ${label} ---\n${result.stdout}`);
        if (result.stderr) console.error(result.stderr);
    }
}

function concurrentBaseline(status) {
    if (![...status.keys()].some(key => key.endsWith("/cmd/platform") && status.get(key) === "pass")) {
        throw Error("基准无效，缺少平台启动入口测试");
    }
    const pkg = [...status.keys()].find(key => key.endsWith("/internal/service"));
    for (let i = 1; i <= 20; i++) {
        if (status.get(`${pkg}:TestRandomizedTaskInvariants/seed=${i}`) !== "pass") {
            throw Error(`基准无效，缺少随机种子 ${i}`);
        }
    }
    const expected = new Map([[pkg, "pass"]]);
    for (const test of ["TestConcurrentCompleteAndCancel", "TestConcurrentCompletions"]) {
        const name = `${pkg}:${test}`;
        expected.set(name, "pass");
        for (let i = 1; i <= 200; i++) expected.set(`${name}/${i}`, "pass");
    }
    for (const key of expected.keys()) {
        if (status.get(key) !== "pass") throw Error(`基准无效，缺少 ${key}`);
    }
    return expected;
}

function summary(name, rounds) {
    const invalid = rounds.filter(r => r.invalid);
    const failures = new Set(rounds.flatMap(r => r.failed));
    const repeats = rounds.slice(1).filter(r => !r.invalid);
    const verdict = failures.size ? "检出" : invalid.length ? "实验无效" : "未检出";
    const lines = [`${name}  ${verdict}，完整测试${rounds[0].invalid ? "无效" : rounds[0].failed.length ? "检出" : "通过"}`];
    if (rounds.length > 1) lines.push(`  并发检出 ${repeats.filter(r => r.failed.length).length}/${repeats.length} 有效轮`);
    lines.push("  无效轮次 " + (invalid.map(r => r.label).join("、") || "无"));
    // The 200 numeric subtests are repetitions of the same two tests.
    const names = [...failures].map(key => key.replace(/(TestConcurrent\w+)\/\d+$/, "$1"));
    for (const key of new Set(names)) lines.push(`  失败 ${key}`);
    if (invalid.length) process.exitCode = 1;
    return lines.join("\n");
}

async function experiment(tmp) {
    const summaries = [];
    let baseline, expectedConcurrent;
    for (const { name, patch, repeats } of variants) {
        const cwd = join(tmp, patch ?? "baseline");
        git(root, "worktree", "add", "--quiet", "--detach", cwd, revision);
        try {
            if (patch) git(cwd, "apply", "--index", `scripts/task-reliability/${patch}.patch`);
            console.log(`开始 ${name}`);
            const first = await run(cwd, `${name} 完整`, full, baseline);
            if (!patch) {
                if (first.invalid || first.failed.length) throw Error("基准完整测试失败，整次实验无效");
                baseline = first.status;
                expectedConcurrent = concurrentBaseline(baseline);
            }
            const rounds = [first];
            const batch = Math.min(10, availableParallelism());
            while (rounds.length <= repeats) {
                const count = Math.min(batch, repeats + 1 - rounds.length);
                const next = await Promise.all(Array.from({ length: count }, (_, i) =>
                    run(cwd, `${name} 并发 ${rounds.length + i}`, concurrent, expectedConcurrent)));
                if (!patch && next.some(r => r.invalid || r.failed.length)) throw Error("基准并发测试失败，整次实验无效");
                rounds.push(...next);
            }
            if (patch) summaries.push(summary(name, rounds));
        } finally {
            git(root, "worktree", "remove", "--force", cwd);
        }
    }
    console.log("\n实验汇总\n" + summaries.join("\n"));
}

const tmp = mkdtempSync(join(tmpdir(), "task-reliability-"));
try {
    await experiment(tmp);
} catch (error) {
    console.error(error.message);
    process.exitCode = 1;
} finally {
    rmSync(tmp, { recursive: true, force: true });
}
