#!/usr/bin/env node
// Run from a checkout with Git, Node and the race-enabled Go toolchain.
import { execFile, execFileSync } from "node:child_process";
import { existsSync, mkdtempSync, rmSync } from "node:fs";
import { availableParallelism, tmpdir } from "node:os";
import { join } from "node:path";
import { promisify } from "node:util";

const root = join(import.meta.dirname, "..");
// Empty GOFLAGS would fall back to go env -w settings such as -skip.
/** @type {NodeJS.ProcessEnv} */
const env = { ...process.env, GOFLAGS: "-failfast=false", GOWORK: "off", GORACE: "" };
delete env.TASK_RELIABILITY_EXTRA_SEEDS;
const git = (cwd, ...args) => execFileSync("git", args, { cwd, env, encoding: "utf8" }).trim();
const execFileAsync = promisify(execFile);
const interrupt = new AbortController();

const full = ["./internal/...", "./cmd/platform"];
const concurrentCases = ["CompleteAndCancel", "Completions"];
const concurrentPattern = `TestConcurrent(${concurrentCases.join("|")})`;
const concurrent = ["./internal/service", "-run", `^${concurrentPattern}$`];
const concurrentIteration = new RegExp(`:(${concurrentPattern})/[0-9]+$`);
const defaultSeedCount = 20;
const iterationsPerCase = 200;
const concurrentRounds = 20;
const batchSize = Math.min(10, availableParallelism());
const variants = [
    { name: "A 只删写锁", patch: "remove-lock", repeats: concurrentRounds },
    { name: "B 删锁加先读后写", patch: "read-before-write", repeats: concurrentRounds },
    { name: "跳过重调度", patch: "skip-reschedule", repeats: 0 },
    { name: "重复释放", patch: "double-release", repeats: 0 },
];

// Go 1.27 marks t.Error/Fatal separately from t.Log in -json mode. An
// infrastructure failure can also call t.Fatal, even in a finished package.
const environmentErrors = [
    /listen (tcp|udp)|bind:|address already in use|connection refused|context deadline exceeded|timed out|\btimeout\b|超时/i,
    /permission denied|operation not permitted|no space left|too many open files|read-only file system|resource temporarily unavailable/i,
    // SQLite lock contention can be the very symptom a concurrency test reports.
    /database or disk is full|disk I\/O error|unable to open database|attempt to write a readonly database/i,
];

function testKey(pkg, test) {
    return test ? `${pkg}:${test}` : pkg;
}

export function evaluate(events, code, expected) {
    const status = new Map();
    const assertions = new Set();
    const races = new Set();
    for (const e of events) {
        const key = testKey(e.Package, e.Test);
        if (e.FailedBuild || e.Action === "build-fail") throw Error("编译失败");
        if (["start", "run", "pass", "skip", "fail"].includes(e.Action)) status.set(key, e.Action);
        if (e.Output?.includes("WARNING: DATA RACE")) races.add(e.Package);
        if (/^(panic:|fatal error:|signal:)/m.test(e.Output)) throw Error(e.Output.trim());
        if (e.OutputType?.startsWith("error")) {
            // Go assertions often name an expected error after ", want ".
            const [actual] = e.Output.split(", want ", 1);
            if (environmentErrors.some(pattern => pattern.test(actual))) throw Error(e.Output.trim());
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
    const failures = events.filter(e => e.Action === "fail");
    const failed = [];
    for (const { Package: pkg, Test: test } of failures) {
        const key = testKey(pkg, test);
        if (!assertions.has(key) && !races.has(pkg) &&
            !failures.some(e => e.Package === pkg && e.Test && (!test || e.Test.startsWith(test + "/")))) {
            throw Error(`${key} 失败但缺少断言或竞态报告`);
        }
        if (test || races.has(pkg)) failed.push(key);
    }
    if (code !== Number(failed.length > 0) || (races.size && !failed.length)) {
        throw Error(`go test 退出码 ${code} 与测试结果不符`);
    }
    return { status, failed };
}

async function run(cwd, label, args, expected) {
    const { signal } = interrupt;
    // -json enables verbose test2json output. An explicit -v would turn off
    // the error markers used to distinguish assertions from ordinary logs.
    const result = await execFileAsync("go", ["test", "-race", "-count=1", "-json", ...args],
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
        return { ...round, label, invalid: false };
    } catch (error) {
        console.error(`[${label}] 实验无效`, error.message);
        return { label, invalid: true, status: null, failed: [] };
    } finally {
        if (process.argv.includes("--verbose")) console.log(`--- ${label} ---\n${result.stdout}`);
        if (result.stderr) console.error(result.stderr);
    }
}

function validateBaseline(status) {
    if (![...status.keys()].some(key => key.endsWith("/cmd/platform") && status.get(key) === "pass")) {
        throw Error("基准无效，缺少平台启动入口测试");
    }
    const pkg = [...status.keys()].find(key => key.endsWith("/internal/service"));
    for (let i = 1; i <= defaultSeedCount; i++) {
        if (status.get(testKey(pkg, `TestRandomizedTaskInvariants/seed=${i}`)) !== "pass") {
            throw Error(`基准无效，缺少随机种子 ${i}`);
        }
    }
    const expected = new Map([[pkg, "pass"]]);
    for (const suffix of concurrentCases) {
        const name = testKey(pkg, `TestConcurrent${suffix}`);
        expected.set(name, "pass");
        for (let i = 1; i <= iterationsPerCase; i++) expected.set(`${name}/${i}`, "pass");
    }
    for (const key of expected.keys()) {
        if (status.get(key) !== "pass") throw Error(`基准无效，缺少 ${key}`);
    }
    return expected;
}

function summary(name, fullRound, additional) {
    const rounds = [fullRound, ...additional];
    const invalid = rounds.filter(r => r.invalid);
    const failures = new Set(rounds.flatMap(r => r.failed));
    const validAdditional = additional.filter(r => !r.invalid);
    const verdict = failures.size ? "检出" : invalid.length ? "实验无效" : "未检出";
    const lines = [`${name}  ${verdict}，完整测试${fullRound.invalid ? "无效" : fullRound.failed.length ? "检出" : "通过"}`];
    if (validAdditional.length) {
        const detected = validAdditional.filter(r => r.failed.length);
        lines.push(`  并发检出 ${detected.length}/${validAdditional.length} 有效轮`);
    } else if (additional.length) lines.push("  并发测试无有效轮次");
    lines.push("  无效轮次 " + (invalid.map(r => r.label).join("、") || "无"));
    // The 200 numeric subtests are repetitions of the same two tests.
    const names = [...failures].map(key => key.replace(concurrentIteration, ":$1"));
    for (const key of new Set(names)) lines.push(`  失败 ${key}`);
    return lines.join("\n");
}

async function runConcurrent(cwd, { name, repeats, requirePass = false }, expected) {
    const additional = [];
    while (additional.length < repeats) {
        const count = Math.min(batchSize, repeats - additional.length);
        const next = await Promise.all(Array.from({ length: count }, (_, i) =>
            run(cwd, `${name} 并发 ${additional.length + 1 + i}`, concurrent, expected)));
        if (requirePass && next.some(r => r.invalid || r.failed.length)) throw Error("基准并发测试失败，整次实验无效");
        additional.push(...next);
    }
    return additional;
}

async function withWorktree(tmp, revision, directory, action) {
    const cwd = join(tmp, directory);
    try {
        git(root, "worktree", "add", "--quiet", "--detach", cwd, revision);
        return await action(cwd);
    } finally {
        // A failing post-checkout hook leaves the worktree registered.
        if (existsSync(join(cwd, ".git"))) git(root, "worktree", "remove", "--force", cwd);
    }
}

async function experiment(tmp, revision) {
    const { baseline, expectedConcurrent } = await withWorktree(tmp, revision, "baseline", async cwd => {
        console.log("开始 基准");
        const fullRound = await run(cwd, "基准 完整", full);
        if (fullRound.invalid || fullRound.failed.length) throw Error("基准完整测试失败，整次实验无效");
        const expectedConcurrent = validateBaseline(fullRound.status);
        await runConcurrent(cwd, { name: "基准", repeats: concurrentRounds, requirePass: true }, expectedConcurrent);
        return { baseline: fullRound.status, expectedConcurrent };
    });

    const summaries = [];
    for (const variant of variants) {
        const { name, patch } = variant;
        await withWorktree(tmp, revision, patch, async cwd => {
            git(cwd, "apply", `scripts/task-reliability/${patch}.patch`);
            console.log(`开始 ${name}`);
            const fullRound = await run(cwd, `${name} 完整`, full, baseline);
            const additional = await runConcurrent(cwd, variant, expectedConcurrent);
            if (fullRound.invalid || additional.some(r => r.invalid)) process.exitCode = 1;
            summaries.push(summary(name, fullRound, additional));
        });
    }
    console.log("\n实验汇总\n" + summaries.join("\n"));
}

if (import.meta.main ?? (process.argv[1] === import.meta.filename)) {
    // Hooks can export GIT_INDEX_FILE and GIT_WORK_TREE pointing back to the caller.
    for (const key of git(root, "rev-parse", "--local-env-vars").split("\n")) delete env[key];
    const revision = git(root, "rev-parse", "--verify", "HEAD");
    for (const signal of ["SIGHUP", "SIGINT", "SIGTERM"]) {
        process.on(signal, () => interrupt.abort(new Error(`收到 ${signal}，实验中断`)));
    }
    // A closed output pipe must not terminate Node before worktree cleanup.
    for (const stream of [process.stdout, process.stderr]) {
        stream.on("error", error => {
            process.exitCode = 1;
            interrupt.abort(error);
        });
    }

    const tmp = mkdtempSync(join(tmpdir(), "task-reliability-"));
    try {
        await experiment(tmp, revision);
    } catch (error) {
        console.error(error.message);
        process.exitCode = 1;
    } finally {
        rmSync(tmp, { recursive: true, force: true });
    }
}
