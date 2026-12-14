// Compare the executed-test coverage that two sets of test-scope evidence
// recorded. Each side is one or more `_output/evidence/test-scopes` directories
// (one per CI job). The multiset of (platform, suite id, test id, result) must
// be identical: a vanished test, a new test, or a PASS that became SKIP or
// NOT RUN is a difference. Offline: it reads only what `tooling/test-scopes.mjs`
// already wrote (report.json plus each suite's JSON or stdout log).
//
// Limits, stated rather than approximated:
// - Only suites run by `tooling/test-scopes.mjs` leave per-test evidence. The
//   core gate (`task test:core`), `task test:tooling`, `task vm:test`, the
//   hidden Electron e2e lanes and the secret scan write none, so their
//   executed tests are covered by command parity only.
// - Node TAP output does not name the test file, so a node suite's test id is
//   the subtest name path without the file.
import fs from "node:fs";
import path from "node:path";
import { pathToFileURL } from "node:url";
import { goCounts, nodeCounts, vitestCounts } from "./test-scopes.mjs";

const VITEST_RESULT = {
  passed: "PASS",
  failed: "FAIL",
  skipped: "SKIP",
  todo: "TODO",
};
const GO_RESULT = { pass: "PASS", fail: "FAIL", skip: "SKIP" };
// The statuses of a report that ran to its end; BLOCKED, RUNNING and anything
// else is partial evidence.
const COMPLETED = ["PASS", "FAIL"];
const COUNT_FIELDS = ["total", "passed", "failed", "skipped", "todo"];

const record = (platform, suite, test, result) =>
  `${platform}\t${suite}\t${test}\t${result}`;

class Invalid extends Error {}
const invalid = (code, detail) => new Invalid(`${code}: ${detail}`);

function relativeTo(files, name) {
  const matches = files.filter(
    (file) => name === file || name.endsWith("/" + file),
  );
  if (matches.length === 0)
    throw invalid("SCOPE_EVIDENCE_FILE_UNPLANNED", name);
  return matches.sort((a, b) => b.length - a.length)[0];
}

// Each parser returns test items: { test, result, summary }, where `summary`
// marks a Go package event. Summary events are compared but never counted as
// tests or as executed.
function vitestItems(report, suite) {
  const items = [];
  for (const file of report.testResults ?? []) {
    const relative = relativeTo(suite.files, file.name);
    for (const assertion of file.assertionResults ?? []) {
      const result = VITEST_RESULT[assertion.status];
      if (!result)
        throw invalid("SCOPE_EVIDENCE_STATUS_UNKNOWN", assertion.status);
      items.push({ test: `${relative} > ${assertion.fullName}`, result });
    }
  }
  return items;
}

function goItems(output) {
  const tests = new Map();
  for (const line of output.split("\n").filter(Boolean)) {
    const event = JSON.parse(line);
    const result = GO_RESULT[event.Action];
    if (!result || typeof event.Package !== "string") continue;
    const summary = !event.Test;
    const test = summary
      ? `${event.Package} (package)`
      : `${event.Package} ${event.Test}`;
    tests.set(test, { test, result, summary }); // Last terminal action wins.
  }
  return [...tests.values()];
}

function nodeItems(output) {
  const entries = [];
  let plan;
  for (const line of output.split("\n")) {
    const planned = /^1\.\.(\d+)\s*$/u.exec(line);
    if (planned) plan = Number(planned[1]);
    const match = /^(\s*)(not ok|ok) \d+ - (.*)$/u.exec(line);
    if (!match) continue;
    const directive = /\s#\s*(SKIP|TODO)\b.*$/iu.exec(match[3]);
    entries.push({
      indent: match[1].length,
      name: directive ? match[3].slice(0, directive.index) : match[3],
      result:
        match[2] === "not ok"
          ? "FAIL"
          : directive
            ? directive[1].toUpperCase()
            : "PASS",
    });
  }
  // A TAP stream that ends before its top-level plan was cut short.
  if (plan === undefined)
    throw invalid("SCOPE_EVIDENCE_LOG_TRUNCATED", "no TAP plan");
  const topLevel = entries.filter((entry) => entry.indent === 0).length;
  if (plan !== topLevel)
    throw invalid(
      "SCOPE_EVIDENCE_LOG_TRUNCATED",
      `TAP plan 1..${plan} but ${topLevel} top-level results`,
    );
  // A subtest prints before its parent's line, one indent level deeper.
  return entries.map((entry, index) => {
    const names = [entry.name];
    let depth = entry.indent;
    for (let next = index + 1; next < entries.length && depth > 0; next++)
      if (entries[next].indent < depth) {
        names.unshift(entries[next].name);
        depth = entries[next].indent;
      }
    return { test: names.join(" > "), result: entry.result };
  });
}

const tally = (items) => {
  const counts = { total: 0, passed: 0, failed: 0, skipped: 0, todo: 0 };
  for (const item of items) {
    if (item.summary) continue;
    counts.total++;
    if (item.result === "PASS") counts.passed++;
    else if (item.result === "FAIL") counts.failed++;
    else if (item.result === "SKIP") counts.skipped++;
    else counts.todo++;
  }
  return counts;
};

// Parse one suite's evidence with the producer's own validators, and require
// the parsed tests, the validated counts and the reported counts to agree.
function suiteItems(suite, result, directory) {
  const read = (name) =>
    fs.readFileSync(path.join(directory, `${suite.id}.${name}`), "utf8");
  let items;
  let counts;
  try {
    if (suite.runner === "go") {
      const module =
        suite.cwd === "." ? "github.com/legrch/farol" : "farol.local/native";
      const output = read("stdout.log");
      counts = goCounts(
        output,
        suite.packages.map((name) => module + name.slice(1)),
      );
      items = goItems(output);
    } else if (suite.runner === "node") {
      const output = read("stdout.log");
      items = nodeItems(output);
      counts = nodeCounts(output);
    } else {
      const report = JSON.parse(read("json"));
      items = vitestItems(report, suite);
      // The report names absolute files of the machine that ran it.
      const first = report.testResults?.[0]?.name;
      const prefix = first
        ? first.slice(0, first.length - relativeTo(suite.files, first).length)
        : "";
      counts = vitestCounts(
        report,
        suite.files.map((file) => prefix + file),
      );
    }
  } catch (error) {
    if (error instanceof Invalid) throw error;
    throw invalid(
      error.code === "ENOENT"
        ? "SCOPE_EVIDENCE_LOG_MISSING"
        : "SCOPE_EVIDENCE_LOG_INVALID",
      `${suite.id} ${error.message}`,
    );
  }
  const parsed = tally(items);
  for (const [name, source] of [
    ["parsed tests", parsed],
    ["reported counts", result.counts],
  ])
    for (const field of COUNT_FIELDS)
      if (source[field] !== counts[field])
        throw invalid(
          "SCOPE_EVIDENCE_COUNT_MISMATCH",
          `${suite.id} ${field}: validated ${counts[field]}, ${name} ${source[field]}`,
        );
  return items;
}

// The records of one `_output/evidence/test-scopes` directory; how many tests
// each lane (`platform:scope`) executed (PASS or FAIL, never SKIP, TODO or a
// Go package event); and every reason the evidence is partial. A missing
// directory or one without a single report is an error.
export function scopeEvidence(root) {
  const records = [];
  const executed = new Map();
  const problems = [];
  if (!fs.existsSync(root)) throw Error(`SCOPE_EVIDENCE_MISSING: ${root}`);
  let reports = 0;
  for (const run of fs.readdirSync(root).sort()) {
    const directory = path.join(root, run);
    const reportPath = path.join(directory, "report.json");
    if (!fs.existsSync(reportPath)) continue;
    reports++;
    const report = JSON.parse(fs.readFileSync(reportPath, "utf8"));
    const problem = (code, detail) =>
      problems.push(`${code}: ${run} ${detail}`);
    if (report.status === "RUNNING") {
      problem("SCOPE_EVIDENCE_UNFINISHED", "");
      continue;
    }
    if (!COMPLETED.includes(report.status))
      problem("SCOPE_EVIDENCE_STATUS", String(report.status));
    if (report.cancelled)
      problem("SCOPE_EVIDENCE_CANCELLED", String(report.cancelled));
    if (report.scopeErrors?.length)
      problem("SCOPE_EVIDENCE_SCOPE_ERRORS", report.scopeErrors.join(", "));
    const platform = report.platform;
    if (!platform) {
      problem("SCOPE_EVIDENCE_PLATFORM_MISSING", "");
      continue;
    }
    const lane = `${platform}:${report.scope}`;
    const planned = new Set((report.suites ?? []).map((suite) => suite.id));
    const ids = (report.results ?? []).map((result) => result.id);
    for (const id of new Set(ids))
      if (ids.filter((other) => other === id).length > 1)
        problem("SCOPE_EVIDENCE_RESULT_DUPLICATED", id);
    for (const id of ids)
      if (!planned.has(id)) problem("SCOPE_EVIDENCE_RESULT_UNEXPECTED", id);
    const done = new Map((report.results ?? []).map((r) => [r.id, r]));
    // The plan's explicit NOT RUN manifest is part of coverage.
    for (const entry of report.deferredFiles ?? [])
      records.push(record(platform, "(deferred)", entry.file, "NOT RUN"));
    for (const entry of report.mixedSelections ?? [])
      records.push(
        record(
          platform,
          "(mixed)",
          `${entry.file} excluding ${JSON.stringify(entry.excludedTests ?? [])}`,
          "NOT RUN",
        ),
      );
    for (const suite of report.suites ?? []) {
      const result = done.get(suite.id);
      if (!result) {
        records.push(record(platform, suite.id, "(suite)", "NOT RUN"));
        continue;
      }
      records.push(record(platform, suite.id, "(suite)", result.status));
      if (!result.counts) {
        problem("SCOPE_EVIDENCE_COUNTS_MISSING", suite.id);
        continue;
      }
      let items;
      try {
        items = suiteItems(suite, result, directory);
      } catch (error) {
        if (!(error instanceof Invalid)) throw error;
        problem(
          error.message.split(": ")[0],
          error.message.split(": ").slice(1).join(": "),
        );
        continue;
      }
      for (const item of items) {
        records.push(record(platform, suite.id, item.test, item.result));
        if (!item.summary && (item.result === "PASS" || item.result === "FAIL"))
          executed.set(lane, (executed.get(lane) ?? 0) + 1);
      }
    }
  }
  if (reports === 0) throw Error(`SCOPE_EVIDENCE_EMPTY: ${root}`);
  return { records, executed, problems };
}

// For callers that want the records and no partial evidence.
export function scopeRecords(root) {
  const evidence = scopeEvidence(root);
  if (evidence.problems.length) throw Error(evidence.problems[0]);
  return evidence.records;
}

// The lanes the pull request graph produces per-test evidence for.
export const requiredLanes = Object.freeze(["linux:cloud", "darwin:native"]);

// Differences between two sides, each a list of job evidence directories.
// `status` is SAME only when both sides are complete (every required lane
// executed at least one test, every directory held a report) and the multisets
// of (platform, suite, test, result) are equal. A side that lost a lane,
// even identically on both sides, is INCOMPLETE, never SAME.
export function compareScopeEvidence(
  oldRoots,
  newRoots,
  lanes = requiredLanes,
) {
  const problems = [];
  const tally = (side, roots) => {
    const counts = new Map();
    const executed = new Map();
    for (const root of roots) {
      let evidence;
      try {
        evidence = scopeEvidence(root);
      } catch (error) {
        if (
          /^(SCOPE_EVIDENCE_MISSING|SCOPE_EVIDENCE_EMPTY)/u.test(error.message)
        )
          problems.push(`${side}: ${error.message}`);
        else throw error;
        continue;
      }
      for (const problem of evidence.problems)
        problems.push(`${side}: ${problem}`);
      for (const record of evidence.records)
        counts.set(record, (counts.get(record) ?? 0) + 1);
      for (const [lane, n] of evidence.executed)
        executed.set(lane, (executed.get(lane) ?? 0) + n);
    }
    if (![...executed.values()].some((n) => n > 0))
      problems.push(`${side}: SCOPE_EVIDENCE_NO_EXECUTED_TESTS`);
    for (const lane of lanes)
      if (!(executed.get(lane) > 0))
        problems.push(`${side}: SCOPE_EVIDENCE_LANE_MISSING ${lane}`);
    return counts;
  };
  const before = tally("old", oldRoots);
  const after = tally("new", newRoots);
  const differences = [];
  for (const key of new Set([...before.keys(), ...after.keys()])) {
    const a = before.get(key) ?? 0;
    const b = after.get(key) ?? 0;
    if (a !== b) differences.push({ record: key, old: a, new: b });
  }
  return {
    status:
      problems.length > 0
        ? "INCOMPLETE"
        : differences.length > 0
          ? "DIFFERENT"
          : "SAME",
    problems,
    old: [...before.values()].reduce((sum, n) => sum + n, 0),
    new: [...after.values()].reduce((sum, n) => sum + n, 0),
    differences: differences.sort((x, y) => x.record.localeCompare(y.record)),
  };
}

function main(args) {
  const roots = { "--old": [], "--new": [] };
  const lanes = [];
  for (let i = 0; i < args.length; i += 2) {
    if (args[i] === "--lane" && args[i + 1]) lanes.push(args[i + 1]);
    else if (roots[args[i]] && args[i + 1]) roots[args[i]].push(args[i + 1]);
    else
      throw Error(
        "usage: compare-scope-evidence.mjs --old DIR... --new DIR... [--lane platform:scope...] (each DIR is one job's _output/evidence/test-scopes; lanes default to " +
          requiredLanes.join(", ") +
          ")",
      );
  }
  if (!roots["--old"].length || !roots["--new"].length)
    throw Error("SCOPE_EVIDENCE_BOTH_SIDES_REQUIRED");
  const result = compareScopeEvidence(
    roots["--old"],
    roots["--new"],
    lanes.length ? lanes : requiredLanes,
  );
  for (const problem of result.problems) console.log(`PROBLEM ${problem}`);
  for (const d of result.differences)
    console.log(`DIFF old=${d.old} new=${d.new}\t${d.record}`);
  console.log(
    `${result.status}: old ${result.old} records, new ${result.new} records`,
  );
  return { SAME: 0, DIFFERENT: 1, INCOMPLETE: 2 }[result.status];
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href)
  process.exitCode = main(process.argv.slice(2));
