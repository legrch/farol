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

const VITEST_RESULT = {
  passed: "PASS",
  failed: "FAIL",
  skipped: "SKIP",
  todo: "TODO",
};
const GO_RESULT = { pass: "PASS", fail: "FAIL", skip: "SKIP" };

function record(platform, suite, test, result) {
  return `${platform}\t${suite}\t${test}\t${result}`;
}

function relativeTo(files, name) {
  const matches = files.filter(
    (file) => name === file || name.endsWith("/" + file),
  );
  if (matches.length === 0)
    throw Error(`SCOPE_EVIDENCE_FILE_UNPLANNED: ${name}`);
  return matches.sort((a, b) => b.length - a.length)[0];
}

export function vitestRecords(report, suite, platform) {
  const records = [];
  for (const file of report.testResults ?? []) {
    const relative = relativeTo(suite.files, file.name);
    for (const assertion of file.assertionResults ?? []) {
      const result = VITEST_RESULT[assertion.status];
      if (!result)
        throw Error(`SCOPE_EVIDENCE_STATUS_UNKNOWN: ${assertion.status}`);
      records.push(
        record(
          platform,
          suite.id,
          `${relative} > ${assertion.fullName}`,
          result,
        ),
      );
    }
  }
  return records;
}

export function goRecords(output, suite, platform) {
  const tests = new Map();
  for (const line of output.split("\n").filter(Boolean)) {
    const event = JSON.parse(line);
    const result = GO_RESULT[event.Action];
    if (!result || typeof event.Package !== "string") continue;
    const id = event.Test
      ? `${event.Package} ${event.Test}`
      : `${event.Package} (package)`;
    tests.set(id, result); // The last terminal action of a test wins.
  }
  return [...tests].map(([id, result]) =>
    record(platform, suite.id, id, result),
  );
}

export function nodeRecords(output, suite, platform) {
  const entries = [];
  for (const line of output.split("\n")) {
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
  // A subtest prints before its parent's line, one indent level deeper.
  return entries.map((entry, index) => {
    const names = [entry.name];
    let depth = entry.indent;
    for (let next = index + 1; next < entries.length && depth > 0; next++)
      if (entries[next].indent < depth) {
        names.unshift(entries[next].name);
        depth = entries[next].indent;
      }
    return record(platform, suite.id, names.join(" > "), entry.result);
  });
}

// The records of one `_output/evidence/test-scopes` directory.
export function scopeRecords(root) {
  const records = [];
  if (!fs.existsSync(root)) throw Error(`SCOPE_EVIDENCE_MISSING: ${root}`);
  for (const run of fs.readdirSync(root).sort()) {
    const directory = path.join(root, run);
    const reportPath = path.join(directory, "report.json");
    if (!fs.existsSync(reportPath)) continue;
    const report = JSON.parse(fs.readFileSync(reportPath, "utf8"));
    if (report.status === "RUNNING")
      throw Error(`SCOPE_EVIDENCE_UNFINISHED: ${run}`);
    const platform = report.platform;
    if (!platform) throw Error(`SCOPE_EVIDENCE_PLATFORM_MISSING: ${run}`);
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
      if (!result.counts) continue; // Only suites without counts lack tests.
      const log = (name) => path.join(directory, `${suite.id}.${name}`);
      if (suite.runner === "go")
        records.push(
          ...goRecords(
            fs.readFileSync(log("stdout.log"), "utf8"),
            suite,
            platform,
          ),
        );
      else if (suite.runner === "node")
        records.push(
          ...nodeRecords(
            fs.readFileSync(log("stdout.log"), "utf8"),
            suite,
            platform,
          ),
        );
      else
        records.push(
          ...vitestRecords(
            JSON.parse(fs.readFileSync(log("json"), "utf8")),
            suite,
            platform,
          ),
        );
    }
  }
  return records;
}

// Differences between two sets of directories as multisets of records.
export function compareScopeEvidence(oldRoots, newRoots) {
  const tally = (roots) => {
    const counts = new Map();
    for (const record of roots.flatMap(scopeRecords))
      counts.set(record, (counts.get(record) ?? 0) + 1);
    return counts;
  };
  const before = tally(oldRoots);
  const after = tally(newRoots);
  const differences = [];
  for (const key of new Set([...before.keys(), ...after.keys()])) {
    const a = before.get(key) ?? 0;
    const b = after.get(key) ?? 0;
    if (a !== b) differences.push({ record: key, old: a, new: b });
  }
  return {
    old: [...before.values()].reduce((sum, n) => sum + n, 0),
    new: [...after.values()].reduce((sum, n) => sum + n, 0),
    differences: differences.sort((x, y) => x.record.localeCompare(y.record)),
  };
}

function main(args) {
  const roots = { "--old": [], "--new": [] };
  for (let i = 0; i < args.length; i += 2) {
    if (!roots[args[i]] || !args[i + 1])
      throw Error(
        "usage: compare-scope-evidence.mjs --old DIR... --new DIR... (each DIR is one job's _output/evidence/test-scopes)",
      );
    roots[args[i]].push(args[i + 1]);
  }
  if (!roots["--old"].length || !roots["--new"].length)
    throw Error("SCOPE_EVIDENCE_BOTH_SIDES_REQUIRED");
  const result = compareScopeEvidence(roots["--old"], roots["--new"]);
  for (const d of result.differences)
    console.log(`DIFF old=${d.old} new=${d.new}\t${d.record}`);
  console.log(
    `${result.differences.length === 0 ? "SAME" : "DIFFERENT"}: old ${result.old} records, new ${result.new} records`,
  );
  return result.differences.length === 0 ? 0 : 1;
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href)
  process.exitCode = main(process.argv.slice(2));
