// Runs one shard of `task ci:cloud` in a prepared cloud container and writes its
// evidence; tooling/cloud-verdict.mjs, taken from main, judges it.
//
//   node tooling/cloud-shard.mjs --shard K/N --evidence <directory>
//   node tooling/cloud-shard.mjs --shard K/N --plan     print the split only
import { execFileSync, spawn } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import {
  assignedIds,
  gateSteps,
  goLanes,
  packageDirectory,
  planShards,
  typescriptLane,
} from "./cloud-shards.mjs";
import { planTests } from "./test-scope-plan.mjs";
import { discoverTests } from "./test-scopes.mjs";

const repository = path.resolve(
  path.dirname(fileURLToPath(import.meta.url)),
  "..",
);
const minutes = (value) => value * 60_000;

export function parseShardArgs(args) {
  const found = {};
  for (let index = 0; index < args.length; index++) {
    const name = args[index];
    if (name === "--plan" && !found.plan) found.plan = true;
    else if (name === "--shard" && !found.shard) found.shard = args[++index];
    else if (name === "--evidence" && !found.evidence)
      found.evidence = args[++index];
    else throw Error("CLOUD_SHARD_ARGUMENT_INVALID:" + name);
  }
  const match = /^([1-9])\/([1-9])$/u.exec(found.shard ?? "");
  if (!match || Number(match[1]) > Number(match[2]))
    throw Error("CLOUD_SHARD_INVALID");
  if (Boolean(found.plan) === Boolean(found.evidence))
    throw Error("CLOUD_SHARD_ARGUMENT_INVALID:--evidence");
  return {
    shard: Number(match[1]),
    shards: Number(match[2]),
    plan: Boolean(found.plan),
    evidence: found.evidence,
  };
}

// `go list` is the authority on what there is to test.
export function listPackages(root = repository, go = "go") {
  return goLanes.flatMap((lane) =>
    execFileSync(go, ["list", "-race", "./..."], {
      cwd: path.join(root, lane.cwd ?? "."),
      encoding: "utf8",
      maxBuffer: 16 * 1024 * 1024,
      stdio: ["ignore", "pipe", "inherit"],
    })
      .split("\n")
      .filter(Boolean),
  );
}

/** Every file of the portable selection, as the scope runner plans it. */
export function portableFiles(files = discoverTests()) {
  return planTests("cloud", files).suites.flatMap((suite) => suite.files);
}

// `go test` prints a package's output in one piece, its summary line last, so
// the failed tests seen since the previous summary belong to this package.
export function goReport(output, packages) {
  const assigned = new Set(packages);
  const failures = [];
  const timings = [];
  const seen = new Set();
  const passed = [];
  let failed = [];
  for (const line of output.split("\n")) {
    const test = /^\s*--- FAIL: (\S+)/u.exec(line);
    if (test) {
      failed.push(test[1]);
      continue;
    }
    const summary = /^(ok|FAIL|\?)\s+(\S+)(?:\s+([0-9.]+)s)?(.*)$/u.exec(line);
    if (!summary || !assigned.has(summary[2])) continue;
    const [, status, name, seconds, rest] = summary;
    const where = packageDirectory(name);
    seen.add(name);
    if (seconds) timings.push([where, Number(seconds)]);
    if (status !== "FAIL") passed.push(name);
    else {
      // A parent test fails with its subtest; the subtest says more.
      const leaves = failed.filter(
        (one) => !failed.some((other) => other.startsWith(one + "/")),
      );
      const fallback = /\[(build|setup) failed\]/u.exec(rest)?.[0];
      for (const one of leaves.length ? leaves : [fallback ?? "(package)"])
        failures.push({ where, test: one });
    }
    failed = [];
  }
  const missing = packages
    .filter((name) => !seen.has(name))
    .map(packageDirectory);
  for (const where of missing)
    failures.push({ where, test: "(no result reported)" });
  return { failures, timings, passed, complete: missing.length === 0 };
}

const same = (left, right) =>
  left.length === right.length &&
  [...left].sort().join("\0") === [...right].sort().join("\0");

// Whether the runner's own counts account for every case of a passing suite.
function counted(counts) {
  const all = ["total", "passed", "failed", "skipped", "todo"];
  return (
    all.every((name) => Number.isSafeInteger(counts?.[name])) &&
    counts.passed > 0 &&
    counts.failed === 0 &&
    counts.passed + counts.skipped + counts.todo === counts.total
  );
}

/**
 * Failed cases, passed files and per-file seconds of one run of the scope
 * runner. A file passed only inside a finished report that holds exactly the
 * planned suites, so a zero exit with an empty or other report passes nothing.
 */
export function typescriptReport(report, readSuite, suites, root = repository) {
  const failures = [];
  const timings = [];
  const passed = [];
  const broken = (test) => failures.push({ where: "typescript", test });
  const results = report.results ?? [];
  for (const result of results) {
    const found = failures.length;
    const names = [];
    for (const file of readSuite(result.id)?.testResults ?? []) {
      const where = path.relative(root, file.name);
      names.push(where);
      timings.push([where, (file.endTime - file.startTime) / 1000]);
      if (file.status === "passed" && file.assertionResults?.length) continue;
      if (result.status === "PASS") continue;
      const cases = (file.assertionResults ?? []).filter(
        (one) => one.status === "failed",
      );
      for (const one of cases.length
        ? cases
        : [{ fullName: "(file did not run)" }])
        failures.push({ where, test: one.fullName });
    }
    if (result.status !== "PASS") {
      if (failures.length === found)
        failures.push({
          where: result.id,
          test: result.terminal?.timedOut
            ? "(timed out)"
            : (result.error ?? "(failed without a named case)"),
        });
      continue;
    }
    const suite = suites.find((one) => one.id === result.id);
    if (!suite) continue;
    // The node runner writes no per-file report; its counts stand for the suite.
    const reported =
      suite.runner === "node" ||
      (same(names, suite.files) &&
        readSuite(result.id).testResults.every(
          (file) => file.status === "passed" && file.assertionResults?.length,
        ));
    if (reported && counted(result.counts)) passed.push(...suite.files);
    else failures.push({ where: result.id, test: "(incomplete suite report)" });
  }
  const scope = report.prerequisiteError ?? report.scopeErrors?.[0];
  if (scope) broken(scope);
  if (report.notRun) broken(`(${report.notRun} suites not run)`);
  if (
    !same(
      results.map((one) => one.id),
      suites.map((one) => one.id),
    )
  )
    broken("(report suites differ from the plan)");
  if (
    report.status !== "PASS" ||
    typeof report.finishedAt !== "string" ||
    ["selected", "executed", "passed"].some(
      (name) => report[name] !== suites.length,
    )
  )
    broken("(not a finished passing report)");
  return { failures, timings, passed };
}

/** What one shard runs, in order: the cheap steps first, test files last. */
export function shardItems(assignment, list, suites) {
  const own = new Set(assignment.steps);
  return [
    ...gateSteps
      .filter((item) => own.has(item.id))
      .map((item) => ({ ...item, timeoutMs: minutes(15) })),
    ...goLanes
      .filter((lane) => assignment.go[lane.id].length)
      .map((lane) => ({
        ...lane,
        packages: assignment.go[lane.id],
        command: [...lane.command, ...assignment.go[lane.id]],
        timeoutMs: minutes(30),
      })),
    ...(assignment.files.length
      ? [
          {
            ...typescriptLane,
            command: [...typescriptLane.command, "--only=" + list],
            files: assignment.files,
            suites,
            timeoutMs: minutes(40),
          },
        ]
      : []),
  ];
}

function examine(item, output, root) {
  if (item.packages) return goReport(output, item.packages);
  if (!item.files) return { failures: [], timings: [], passed: [item.id] };
  const line = output
    .split("\n")
    .findLast((one) => one.startsWith('{"scope":"cloud"'));
  if (!line)
    return {
      failures: [{ where: item.id, test: "(no scope report)" }],
      timings: [],
      passed: [],
    };
  const file = JSON.parse(line).report;
  const read = (name) => {
    const suite = path.join(path.dirname(file), name + ".json");
    return fs.existsSync(suite)
      ? JSON.parse(fs.readFileSync(suite, "utf8"))
      : null;
  };
  return typescriptReport(
    JSON.parse(fs.readFileSync(file, "utf8")),
    read,
    item.suites,
    root,
  );
}

// The units a run item answers for: its packages, its files or itself.
const units = (item) => item.packages ?? item.files ?? [item.id];

// Every item runs even after a failure, so one run names everything that is red.
export async function runShard({ head, items, execute, save, root }) {
  const evidence = {
    ...head,
    assigned: {
      gates: items
        .filter((item) => !item.packages && !item.files)
        .map((item) => item.id),
      packages: items.flatMap((item) => item.packages ?? []),
      files: items.flatMap((item) => item.files ?? []),
    },
    results: [],
    failures: [],
    timings: [],
    complete: false,
  };
  save(evidence);
  for (const item of items) {
    const started = Date.now();
    const { exit, output } = await execute(item);
    const seconds = Math.round((Date.now() - started) / 1000);
    let examined;
    try {
      examined = examine(item, output, root);
    } catch (error) {
      examined = {
        failures: [{ where: item.id, test: "(unreadable: " + error + ")" }],
        timings: [],
        passed: [],
      };
    }
    const passed = new Set(examined.passed);
    // A red item whose every unit looks green is red as a whole.
    if (
      (exit !== 0 || examined.failures.length) &&
      units(item).every((id) => passed.has(id))
    )
      passed.clear();
    const red = units(item).some((id) => !passed.has(id));
    if (red && !examined.failures.length)
      examined.failures.push({ where: item.id, test: `(exit ${exit})` });
    evidence.results.push(
      ...units(item).map((id) => ({
        id,
        status: passed.has(id) ? "PASS" : "FAIL",
      })),
    );
    evidence.failures.push(...examined.failures);
    evidence.timings.push([item.id, seconds], ...examined.timings);
    save(evidence);
  }
  evidence.complete = true;
  evidence.timings.sort((a, b) => b[1] - a[1]);
  save(evidence);
  return evidence;
}

/** Runs one item through the owner guard; a time-out kills its process group. */
export function executor(root, directory) {
  let running;
  const stop = () => {
    try {
      if (running) process.kill(-running, "SIGKILL");
    } catch (error) {
      if (error.code !== "ESRCH") throw error;
    }
  };
  for (const signal of ["SIGINT", "SIGTERM"])
    process.on(signal, () => {
      stop();
      process.exit(1);
    });
  return (item) =>
    new Promise((resolve) => {
      const log = path.join(directory, item.id + ".log");
      const out = fs.openSync(log, "w");
      // The same owner guard the Taskfile wraps around each gate command.
      const child = spawn(
        "/usr/bin/python3",
        [
          "-I",
          path.join(root, "scripts/assert-owner-untouched.py"),
          "--",
          ...item.command,
        ],
        {
          cwd: path.join(root, item.cwd ?? "."),
          stdio: ["ignore", out, out],
          detached: true,
        },
      );
      running = child.pid;
      let timedOut = false;
      const timer = setTimeout(() => {
        timedOut = true;
        stop();
      }, item.timeoutMs);
      const finish = (code) => {
        clearTimeout(timer);
        running = undefined;
        fs.closeSync(out);
        const output = fs.readFileSync(log, "utf8");
        const exit = timedOut ? 124 : (code ?? 1);
        process.stdout.write(`cloud-shard: ${item.id} exit ${exit}\n`);
        resolve({ exit, output });
      };
      // A command that cannot start reports it here and still closes.
      child.once("error", () => {});
      child.once("close", finish);
    });
}

async function main(args) {
  const options = parseShardArgs(args);
  const plan = planShards({
    packages: listPackages(),
    files: portableFiles(),
    shards: options.shards,
  });
  const assignment = plan.shards[options.shard - 1];
  if (options.plan) {
    process.stdout.write(
      JSON.stringify(
        {
          plan: plan.digest,
          shardSeconds: plan.shards.map((one) => one.seconds),
          shard: options.shard,
          ids: assignedIds(assignment),
          packages: Object.values(assignment.go).flat().length,
          files: assignment.files.length,
        },
        null,
        2,
      ) + "\n",
    );
    return 0;
  }
  const directory = path.resolve(options.evidence);
  fs.mkdirSync(directory, { recursive: true });
  const list = path.join(directory, "files.json");
  fs.writeFileSync(list, JSON.stringify(assignment.files));
  const result = path.join(directory, "result.json");
  const evidence = await runShard({
    head: {
      schema: "farol-cloud-shard/1",
      sha: execFileSync("git", ["rev-parse", "HEAD"], {
        cwd: repository,
        encoding: "utf8",
      }).trim(),
      shard: options.shard,
      shards: options.shards,
      plan: plan.digest,
    },
    items: shardItems(
      assignment,
      list,
      planTests("cloud", discoverTests(), assignment.files).suites,
    ),
    execute: executor(repository, directory),
    save: (value) => {
      fs.writeFileSync(result + ".tmp", JSON.stringify(value));
      fs.renameSync(result + ".tmp", result);
    },
    root: repository,
  });
  return evidence.results.every((one) => one.status === "PASS") ? 0 : 1;
}

const entry = process.argv[1] ? fs.realpathSync(process.argv[1]) : "";
if (import.meta.url === pathToFileURL(entry).href)
  process.exitCode = await main(process.argv.slice(2));
