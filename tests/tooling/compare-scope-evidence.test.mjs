import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { spawnSync } from "node:child_process";
import { afterEach, describe, expect, it } from "vitest";
import {
  compareScopeEvidence as compareLanes,
  scopeEvidence,
  scopeRecords,
} from "../../tooling/compare-scope-evidence.mjs";

// Most cases compare one lane; the fail-closed cases below use the defaults.
const compareScopeEvidence = (a, b, lanes = ["linux:cloud"]) =>
  compareLanes(a, b, lanes);

const scopeEvidenceLaneCount = (root) =>
  [...scopeEvidence(root).executed.values()].reduce((sum, n) => sum + n, 0);

const owned = [];
afterEach(() => {
  for (const root of owned.splice(0)) fs.rmSync(root, { recursive: true });
});

// Builders write what tooling/test-scopes.mjs and its runners write, and carry
// the counts the producer would have recorded in report.json.
const countsOf = (results) => ({
  total: results.length,
  passed: results.filter((r) => r === "PASS").length,
  failed: results.filter((r) => r === "FAIL").length,
  skipped: results.filter((r) => r === "SKIP").length,
  todo: results.filter((r) => r === "TODO").length,
});
const vitestTests = (...tests) => {
  const state = {
    passed: "PASS",
    failed: "FAIL",
    skipped: "SKIP",
    todo: "TODO",
  };
  const counts = countsOf(tests.map(([, status]) => state[status]));
  return {
    counts,
    data: {
      success: counts.failed === 0,
      numTotalTests: counts.total,
      numPassedTests: counts.passed,
      numFailedTests: counts.failed,
      numPendingTests: counts.skipped,
      numTodoTests: counts.todo,
      testResults: [
        {
          name: "/runner/work/farol/tests/a.test.ts",
          status: counts.failed === 0 ? "passed" : "failed",
          assertionResults: tests.map(([fullName, status]) => ({
            fullName,
            status,
          })),
        },
      ],
    },
  };
};
const goEvents = (...tests) => goLog({}, ...tests);
const goLog = ({ packageEvent = true }, ...tests) => ({
  counts: countsOf(
    tests.map(
      ([, action]) => ({ pass: "PASS", fail: "FAIL", skip: "SKIP" })[action],
    ),
  ),
  data: tests
    .map(([name, action]) =>
      JSON.stringify({
        Action: action,
        Package: "github.com/legrch/farol/pkg",
        Test: name,
      }),
    )
    .concat(
      packageEvent
        ? [
            JSON.stringify({
              Action: "pass",
              Package: "github.com/legrch/farol/pkg",
            }),
          ]
        : [],
    )
    .join("\n"),
});
// Lines are TAP results; indented ones are subtests of the next line below.
const tap = (...lines) => tapLog({}, ...lines);
const tapLog = ({ plan = true }, ...lines) => {
  const results = lines.map((line) =>
    /^\s*not ok/u.test(line)
      ? "FAIL"
      : /# SKIP/u.test(line)
        ? "SKIP"
        : /# TODO/u.test(line)
          ? "TODO"
          : "PASS",
  );
  const counts = countsOf(results);
  const top = lines.filter((line) => !/^\s/u.test(line)).length;
  return {
    counts,
    data:
      lines.join("\n") +
      "\n" +
      (plan ? `1..${top}\n` : "") +
      `# tests ${counts.total}\n# pass ${counts.passed}\n# fail ${counts.failed}\n# cancelled 0\n# skipped ${counts.skipped}\n# todo ${counts.todo}\n`,
  };
};

const baseline = () => ({
  vitest: vitestTests(
    ["adds", "passed"],
    ["subtracts", "passed"],
    ["pending", "skipped"],
  ),
  go: goEvents(["TestOne", "pass"], ["TestTwo", "skip"], ["TestThree", "pass"]),
  node: tap(
    "    ok 1 - inner",
    "ok 1 - outer",
    "ok 2 - waits # SKIP",
    "not ok 3 - broken",
  ),
});

// One job's evidence directory with the files that test-scopes.mjs writes.
function job(platform, content = baseline(), extra = {}) {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "farol-scope-"));
  owned.push(root);
  const run = path.join(root, "11111111");
  fs.mkdirSync(run);
  const suites = [
    { id: "vitest-01", runner: "vitest", cwd: ".", files: ["tests/a.test.ts"] },
    { id: "go-01", runner: "go", cwd: ".", packages: ["./pkg"] },
    { id: "node-01", runner: "node", cwd: ".", files: ["tests/n.test.mjs"] },
  ].filter((suite) => !extra.without?.includes(suite.id));
  const results = suites
    .filter((suite) => !extra.notRun?.includes(suite.id))
    .map((suite) => ({
      id: suite.id,
      status: "PASS",
      ...(extra.dropCounts?.includes(suite.id)
        ? {}
        : {
            counts: {
              ...content[suite.runner].counts,
              ...extra.counts?.[suite.id],
            },
          }),
    }));
  if (extra.duplicate) results.push({ ...results[0] });
  if (extra.unexpected)
    results.push({ id: "ghost-01", status: "PASS", counts: {} });
  fs.writeFileSync(
    path.join(run, "report.json"),
    JSON.stringify({
      status: extra.status ?? "PASS",
      platform,
      scope: platform === "darwin" ? "native" : "cloud",
      ...(extra.cancelled ? { cancelled: extra.cancelled } : {}),
      scopeErrors: extra.scopeErrors ?? [],
      deferredFiles: extra.deferred ?? [{ file: "tests/deferred.test.ts" }],
      mixedSelections: [{ file: "tests/mixed.test.ts", excludedTests: ["x"] }],
      suites,
      results,
    }),
  );
  fs.writeFileSync(
    path.join(run, "vitest-01.json"),
    JSON.stringify(content.vitest.data),
  );
  fs.writeFileSync(path.join(run, "go-01.stdout.log"), content.go.data);
  fs.writeFileSync(path.join(run, "node-01.stdout.log"), content.node.data);
  return root;
}

describe("scope evidence coverage parity", () => {
  it("reads one record per test from all three runner formats", () => {
    const records = scopeRecords(job("linux"));
    expect(records).toContain("linux\tvitest-01\ttests/a.test.ts > adds\tPASS");
    expect(records).toContain(
      "linux\tvitest-01\ttests/a.test.ts > pending\tSKIP",
    );
    expect(records).toContain(
      "linux\tgo-01\tgithub.com/legrch/farol/pkg TestTwo\tSKIP",
    );
    expect(records).toContain(
      "linux\tgo-01\tgithub.com/legrch/farol/pkg (package)\tPASS",
    );
    expect(records).toContain("linux\tnode-01\touter > inner\tPASS");
    expect(records).toContain("linux\tnode-01\twaits\tSKIP");
    expect(records).toContain("linux\tnode-01\tbroken\tFAIL");
    expect(records).toContain("linux\tgo-01\t(suite)\tPASS");
    expect(records).toContain(
      "linux\t(deferred)\ttests/deferred.test.ts\tNOT RUN",
    );
  });

  it("is the same when identical evidence arrives from separate job directories", () => {
    const whole = job("linux");
    const split = [
      job("linux", baseline(), { without: ["go-01", "node-01"] }),
      job("linux", baseline(), { without: ["vitest-01"] }),
    ];
    // The deferred and mixed manifests repeat per report; compare the tests.
    const filtered = (roots) =>
      roots
        .flatMap(scopeRecords)
        .filter((r) => !r.includes("(deferred)") && !r.includes("(mixed)"))
        .sort();
    expect(filtered(split)).toEqual(filtered([whole]));
    expect(compareScopeEvidence([whole], [job("linux")]).status).toBe("SAME");
  });

  it.each([
    [
      "a vitest test disappears",
      { vitest: vitestTests(["adds", "passed"], ["pending", "skipped"]) },
    ],
    [
      "a vitest PASS becomes SKIP",
      {
        vitest: vitestTests(
          ["adds", "passed"],
          ["subtracts", "skipped"],
          ["pending", "skipped"],
        ),
      },
    ],
    [
      "a new test appears",
      {
        vitest: vitestTests(
          ["adds", "passed"],
          ["subtracts", "passed"],
          ["pending", "skipped"],
          ["extra", "passed"],
        ),
      },
    ],
    [
      "a go PASS becomes SKIP",
      {
        go: goEvents(
          ["TestOne", "pass"],
          ["TestTwo", "skip"],
          ["TestThree", "skip"],
        ),
      },
    ],
    [
      "a go test disappears",
      { go: goEvents(["TestOne", "pass"], ["TestTwo", "skip"]) },
    ],
    [
      "a node test becomes SKIP",
      {
        node: tap(
          "    ok 1 - inner # SKIP",
          "ok 1 - outer",
          "ok 2 - waits # SKIP",
          "not ok 3 - broken",
        ),
      },
    ],
    [
      "a node test disappears",
      { node: tap("ok 1 - outer", "ok 2 - waits # SKIP", "not ok 3 - broken") },
    ],
  ])("fails when %s", (_name, change) => {
    const result = compareScopeEvidence(
      [job("linux")],
      [job("linux", { ...baseline(), ...change })],
    );
    expect(result.differences.length).toBeGreaterThan(0);
  });

  it.each([
    ["a suite is NOT RUN", { notRun: ["go-01"] }],
    ["a suite is missing from the plan", { without: ["node-01"] }],
    ["the NOT RUN manifest shrinks", { deferred: [] }],
  ])("fails when %s", (_name, extra) => {
    const result = compareScopeEvidence(
      [job("linux")],
      [job("linux", baseline(), extra)],
    );
    expect(result.differences.length).toBeGreaterThan(0);
  });

  it("fails when the same tests moved to another platform", () => {
    expect(
      compareScopeEvidence([job("linux")], [job("darwin")]).differences.length,
    ).toBeGreaterThan(0);
  });

  it("refuses unfinished or inconsistent evidence instead of approximating", () => {
    expect(() =>
      scopeRecords(job("linux", baseline(), { status: "RUNNING" })),
    ).toThrow("SCOPE_EVIDENCE_UNFINISHED");
    expect(() => scopeRecords("/nonexistent-scope-evidence")).toThrow(
      "SCOPE_EVIDENCE_MISSING",
    );
    const other = baseline();
    other.vitest.data.testResults[0].name = "/runner/tests/unplanned.test.ts";
    expect(() => scopeRecords(job("linux", other))).toThrow(
      "SCOPE_EVIDENCE_FILE_UNPLANNED",
    );
  });

  it("exits non-zero from the command line on a difference only", () => {
    const run = (...roots) =>
      spawnSync(
        process.execPath,
        [
          "tooling/compare-scope-evidence.mjs",
          ...roots.flatMap(([side, root]) => [side, root]),
          "--lane",
          "linux:cloud",
        ],
        { encoding: "utf8" },
      );
    const same = run(["--old", job("linux")], ["--new", job("linux")]);
    expect(same.status).toBe(0);
    expect(same.stdout).toContain("SAME");
    const changed = run(
      ["--old", job("linux")],
      ["--new", job("linux", baseline(), { notRun: ["go-01"] })],
    );
    expect(changed.status).toBe(1);
    expect(changed.stdout).toContain("DIFFERENT");
  });
});

describe("scope evidence comparison fails closed", () => {
  const full = () => [job("linux"), job("darwin")];
  const empty = () => {
    const root = fs.mkdtempSync(path.join(os.tmpdir(), "farol-scope-empty-"));
    owned.push(root);
    return root;
  };
  // Every suite NOT RUN: a report exists but no test executed.
  const noTests = (platform) =>
    job(platform, baseline(), { notRun: ["vitest-01", "go-01", "node-01"] });
  const compare = (a, b) => compareLanes(a, b);

  it("is SAME only for two complete sides", () => {
    expect(compare(full(), full()).status).toBe("SAME");
  });

  it("does not call empty versus empty SAME", () => {
    const result = compare([empty()], [empty()]);
    expect(result.status).toBe("INCOMPLETE");
    expect(result.problems.join("\n")).toContain("SCOPE_EVIDENCE_EMPTY");
  });

  it("does not call empty versus full SAME", () => {
    const result = compare([empty()], full());
    expect(result.status).toBe("INCOMPLETE");
    expect(result.problems.some((p) => p.startsWith("old:"))).toBe(true);
  });

  it("does not call full versus empty SAME", () => {
    const result = compare(full(), [empty()]);
    expect(result.status).toBe("INCOMPLETE");
    expect(result.problems.some((p) => p.startsWith("new:"))).toBe(true);
  });

  it("does not call a missing results directory SAME", () => {
    const result = compare(["/nonexistent-scope-evidence"], full());
    expect(result.status).toBe("INCOMPLETE");
    expect(result.problems.join("\n")).toContain("SCOPE_EVIDENCE_MISSING");
  });

  it("does not call reports without any executed test SAME", () => {
    const result = compare(
      [noTests("linux"), noTests("darwin")],
      [noTests("linux"), noTests("darwin")],
    );
    expect(result.status).toBe("INCOMPLETE");
    expect(result.problems.join("\n")).toContain(
      "SCOPE_EVIDENCE_NO_EXECUTED_TESTS",
    );
  });

  it("does not call a platform missing on both sides SAME", () => {
    const result = compare([job("linux")], [job("linux")]);
    expect(result.status).toBe("INCOMPLETE");
    expect(result.problems).toEqual([
      "old: SCOPE_EVIDENCE_LANE_MISSING darwin:native",
      "new: SCOPE_EVIDENCE_LANE_MISSING darwin:native",
    ]);
  });

  it("does not call a platform missing on one side SAME", () => {
    const result = compare(full(), [job("linux")]);
    expect(result.status).toBe("INCOMPLETE");
    expect(result.problems).toEqual([
      "new: SCOPE_EVIDENCE_LANE_MISSING darwin:native",
    ]);
    expect(result.differences.length).toBeGreaterThan(0);
  });

  it("does not count a lane whose suites did not run as executed", () => {
    const result = compare(full(), [job("linux"), noTests("darwin")]);
    expect(result.status).toBe("INCOMPLETE");
  });

  it("keeps SKIP and TODO in the compared multiset but not in the executed count", () => {
    const todo = {
      ...baseline(),
      node: tap(
        "    ok 1 - inner",
        "ok 1 - outer",
        "ok 2 - waits # TODO",
        "not ok 3 - broken",
      ),
    };
    const result = compareScopeEvidence([job("linux")], [job("linux", todo)]);
    expect(result.status).toBe("DIFFERENT");
    expect(result.differences.map((d) => d.record)).toEqual(
      expect.arrayContaining([
        "linux\tnode-01\twaits\tSKIP",
        "linux\tnode-01\twaits\tTODO",
      ]),
    );
  });

  it("does not call a lane of only skipped tests SAME", () => {
    // Executed means PASS or FAIL: SKIP and TODO never satisfy the minimum.
    const skipped = {
      vitest: vitestTests(["only", "skipped"]),
      go: goEvents(["TestOnly", "skip"]),
      node: tap("ok 1 - waits # SKIP", "ok 2 - later # TODO"),
    };
    const result = compare(
      [job("linux", skipped), job("darwin", skipped)],
      [job("linux", skipped), job("darwin", skipped)],
    );
    expect(result.status).toBe("INCOMPLETE");
  });

  it("does not count a Go package summary as an executed test", () => {
    const summaryOnly = { ...baseline(), go: goEvents() };
    const result = compare(
      [job("linux", summaryOnly, { without: ["vitest-01", "node-01"] })],
      [job("linux", summaryOnly, { without: ["vitest-01", "node-01"] })],
    );
    expect(result.status).toBe("INCOMPLETE");
    expect(
      scopeEvidenceLaneCount(
        job("linux", summaryOnly, { without: ["vitest-01", "node-01"] }),
      ),
    ).toBe(0);
  });

  it("counts retried attempts separately", () => {
    // A retried attempt is another report: its records add, never merge.
    const retried = job("linux");
    const again = path.join(retried, "22222222");
    fs.cpSync(path.join(retried, "11111111"), again, { recursive: true });
    const result = compare(
      [job("linux"), job("darwin")],
      [retried, job("darwin")],
    );
    expect(result.status).toBe("DIFFERENT");
    expect(result.differences.every((d) => d.old === 1 && d.new === 2)).toBe(
      true,
    );
  });

  it("exits with a distinct non-zero code from the command line", () => {
    const run = (args) =>
      spawnSync(
        process.execPath,
        ["tooling/compare-scope-evidence.mjs", ...args],
        { encoding: "utf8" },
      );
    const [lin, dar] = [job("linux"), job("darwin")];
    const both = ["--old", lin, "--old", dar, "--new", lin, "--new", dar];
    const complete = run(both);
    expect(complete.status).toBe(0);
    const emptyBoth = run(["--old", empty(), "--new", empty()]);
    expect(emptyBoth.status).toBe(2);
    expect(emptyBoth.stdout).toContain("INCOMPLETE");
    expect(run(["--old", lin, "--new", lin]).status).toBe(2);
  });
});

describe("scope evidence comparison rejects partial evidence", () => {
  const compare = (a, b, lanes = ["linux:cloud"]) => compareLanes(a, b, lanes);
  // Both sides hold one complete suite (vitest-01) plus the same partial
  // suite or report in the same lane: identical loss must never be SAME.
  const symmetric = (content, extra, code) => {
    const make = () => job("linux", { ...baseline(), ...content }, extra);
    const result = compare([make()], [make()]);
    expect(result.status).toBe("INCOMPLETE");
    expect(result.problems.join("\n")).toContain(code);
    expect(result.differences).toEqual([]);
  };

  it("rejects a Go log without its package terminal event", () => {
    symmetric(
      {
        go: goLog(
          { packageEvent: false },
          ["TestOne", "pass"],
          ["TestTwo", "skip"],
          ["TestThree", "pass"],
        ),
      },
      {},
      "SCOPE_EVIDENCE_LOG_INVALID",
    );
  });

  it("rejects a Go log that holds only a package event", () => {
    symmetric(
      { go: { ...goEvents(), counts: countsOf([]) } },
      {},
      "SCOPE_EVIDENCE_LOG_INVALID",
    );
  });

  it("rejects a TAP log without a plan", () => {
    symmetric(
      {
        node: tapLog(
          { plan: false },
          "    ok 1 - inner",
          "ok 1 - outer",
          "ok 2 - waits # SKIP",
          "not ok 3 - broken",
        ),
      },
      {},
      "SCOPE_EVIDENCE_LOG_TRUNCATED",
    );
  });

  it("rejects a TAP plan that disagrees with its results", () => {
    const cut = tap("    ok 1 - inner", "ok 1 - outer", "ok 2 - waits # SKIP");
    cut.data = cut.data.replace("1..2", "1..3");
    symmetric({ node: cut }, {}, "SCOPE_EVIDENCE_LOG_TRUNCATED");
  });

  it("rejects a suite that has no counts", () => {
    symmetric({}, { dropCounts: ["go-01"] }, "SCOPE_EVIDENCE_COUNTS_MISSING");
  });

  it("rejects reported counts that disagree with the parsed tests", () => {
    symmetric(
      {},
      { counts: { "vitest-01": { passed: 3 } } },
      "SCOPE_EVIDENCE_COUNT_MISMATCH",
    );
  });

  it("rejects a log that disagrees with its own counts", () => {
    const lying = vitestTests(["adds", "passed"], ["subtracts", "passed"]);
    lying.data.numTotalTests = 5;
    symmetric({ vitest: lying }, {}, "SCOPE_EVIDENCE_LOG_INVALID");
  });

  it("rejects a missing log", () => {
    const make = () => {
      const root = job("linux");
      fs.rmSync(path.join(root, "11111111", "go-01.stdout.log"));
      return root;
    };
    const result = compare([make()], [make()]);
    expect(result.status).toBe("INCOMPLETE");
    expect(result.problems.join("\n")).toContain("SCOPE_EVIDENCE_LOG_MISSING");
  });

  it("rejects a cancelled report", () => {
    symmetric(
      {},
      { status: "FAIL", cancelled: "SIGTERM" },
      "SCOPE_EVIDENCE_CANCELLED",
    );
  });

  it("rejects a report with scope errors", () => {
    symmetric(
      {},
      { status: "FAIL", scopeErrors: ["TEST_SELECTION_CHANGED_DURING_RUN"] },
      "SCOPE_EVIDENCE_SCOPE_ERRORS",
    );
  });

  it.each(["BLOCKED", "RUNNING", "CANCELLED", "UNAVAILABLE"])(
    "rejects a report whose status is %s",
    (status) => {
      symmetric(
        {},
        { status },
        status === "RUNNING" ? "UNFINISHED" : "SCOPE_EVIDENCE_STATUS",
      );
    },
  );

  it("rejects duplicated or unexpected result ids", () => {
    symmetric({}, { duplicate: true }, "SCOPE_EVIDENCE_RESULT_DUPLICATED");
    symmetric({}, { unexpected: true }, "SCOPE_EVIDENCE_RESULT_UNEXPECTED");
  });

  it("keeps a completed failing report comparable and explicit NOT RUN records", () => {
    const make = () =>
      job("linux", baseline(), { status: "FAIL", notRun: ["node-01"] });
    const result = compare([make()], [make()]);
    expect(result.status).toBe("SAME");
    expect(scopeRecords(make())).toContain("linux\tnode-01\t(suite)\tNOT RUN");
  });

  it("exits 2 from the command line on partial evidence", () => {
    const make = () =>
      job("linux", baseline(), { status: "FAIL", cancelled: "SIGTERM" });
    const run = spawnSync(
      process.execPath,
      [
        "tooling/compare-scope-evidence.mjs",
        "--old",
        make(),
        "--new",
        make(),
        "--lane",
        "linux:cloud",
      ],
      { encoding: "utf8" },
    );
    expect(run.status).toBe(2);
    expect(run.stdout).toContain("INCOMPLETE");
  });
});
