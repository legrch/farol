// The split of `task ci:cloud` over cloud machines: the gate is read from
// Taskfile.yml, package.json, the core plan and `go list`, never restated.
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { beforeAll, describe, expect, it, vi } from "vitest";
import { coreTestSteps } from "../../tooling/core-test-plan.mjs";
import { readWorkflow, taskCommands } from "../../tooling/delivery-policy.mjs";
import {
  executor,
  goReport,
  listPackages,
  parseShardArgs,
  portableFiles,
  runShard,
  shardItems,
  typescriptReport,
} from "../../tooling/cloud-shard.mjs";
import {
  assignedIds,
  defaultShards,
  gateSteps,
  goLanes,
  maximumShards,
  packageDirectory,
  planShards,
  typescriptLane,
} from "../../tooling/cloud-shards.mjs";

const TIMEOUT = 300_000;
const GUARD = "/usr/bin/python3 -I ./scripts/assert-owner-untouched.py -- ";
const at = (item, command = item.command) =>
  (item.cwd ? item.cwd + ": " : "") + command.join(" ");

function gateCommands(taskfile) {
  const { scripts } = JSON.parse(fs.readFileSync("package.json", "utf8"));
  const expand = (command) => {
    const bare = command.replace(GUARD, "").replaceAll("'", "");
    if (bare === "npm run ci:cloud")
      return scripts["ci:cloud"].split(" && ").flatMap(expand);
    if (bare === "npm run test:cloud") return expand(scripts["test:cloud"]);
    if (bare === "node tooling/check-core.mjs")
      return coreTestSteps({ nested: true, node: "node", go: "go" }).map(
        (step) => at(step, [step.executable, ...step.args]),
      );
    return [bare];
  };
  return new Set(taskCommands(taskfile, "ci:cloud", "linux").flatMap(expand));
}

const planned = new Set(
  [
    ...gateSteps,
    ...goLanes.map((lane) => ({
      ...lane,
      command: [...lane.command, "./..."],
    })),
    typescriptLane,
  ].map((item) => at(item)),
);

let packages;
let files;
beforeAll(() => {
  // The container's platform, whatever this test runs on.
  vi.stubEnv("GOOS", "linux");
  vi.stubEnv("GOARCH", "amd64");
  vi.stubEnv("CGO_ENABLED", "1");
  packages = listPackages(process.cwd());
  files = portableFiles();
  vi.unstubAllEnvs();
}, TIMEOUT);

describe("the split of task ci:cloud", () => {
  it("runs exactly the commands of the gate", () => {
    const gate = gateCommands(readWorkflow("Taskfile.yml"));
    expect([...planned].sort()).toEqual([...gate].sort());
    expect(new Set(gateSteps.map((step) => step.id)).size).toBe(
      gateSteps.length,
    );
  });

  it("notices a step added to either gate", () => {
    for (const task of ["ci:cloud:portable", "test:core"]) {
      const taskfile = readWorkflow("Taskfile.yml");
      taskfile.tasks[task].cmds.push("node tooling/new-check.mjs");
      expect(
        [...gateCommands(taskfile)].filter((c) => !planned.has(c)),
      ).toEqual(["node tooling/new-check.mjs"]);
    }
  });

  it.each(Array.from({ length: maximumShards }, (_, index) => index + 1))(
    "over %i shards runs every step, package and file exactly once, in balance",
    (shards) => {
      const plan = planShards({ packages, files, shards });
      expect(plan.shards).toHaveLength(shards);
      const all = (pick) => plan.shards.flatMap(pick).sort();
      expect(all((one) => one.steps)).toEqual(
        gateSteps.map((step) => step.id).sort(),
      );
      expect(all((one) => Object.values(one.go).flat())).toEqual(
        [...packages].sort(),
      );
      expect(all((one) => one.files)).toEqual([...files].sort());
      const mean =
        plan.shards.reduce((sum, one) => sum + one.seconds, 0) / shards;
      for (const one of plan.shards) {
        // main's judge refuses a shard without all three kinds of work.
        expect(one.steps.length).toBeGreaterThan(0);
        expect(Object.values(one.go).flat().length).toBeGreaterThan(0);
        expect(one.files.length).toBeGreaterThan(0);
        expect(one.seconds).toBeLessThanOrEqual(1.4 * mean);
        for (const lane of goLanes)
          for (const name of one.go[lane.id])
            expect(name.startsWith(lane.module)).toBe(true);
      }
    },
  );

  it("covers both Go modules and reads the same split from any order", () => {
    expect(packages.map(packageDirectory)).toEqual(
      expect.arrayContaining([
        "apps/engine/boot/container",
        "resources/native/go/internal/releasearchive",
      ]),
    );
    const plan = planShards({ packages, files });
    expect(plan.shards).toHaveLength(defaultShards);
    expect(plan.digest).toMatch(/^[0-9a-f]{16}$/u);
    expect(
      planShards({
        packages: [...packages].reverse(),
        files: [...files].reverse(),
      }),
    ).toEqual(plan);
  });

  it("plans a package and a file that no weight names", () => {
    const name = "github.com/legrch/farol/apps/engine/modules/new/domain/thing";
    const file = "tests/unit/new-thing.test.mjs";
    const plan = planShards({
      packages: [...packages, name],
      files: [...files, file],
    });
    expect(plan.shards.flatMap((one) => one.go["go-root"])).toContain(name);
    expect(plan.shards.flatMap((one) => one.files)).toContain(file);
    expect(plan.digest).not.toBe(planShards({ packages, files }).digest);
  });

  it("refuses a split that would drop or repeat work", () => {
    for (const shards of [0, maximumShards + 1, 1.5])
      expect(() => planShards({ packages, files, shards })).toThrow(
        "CLOUD_SHARD_COUNT_INVALID",
      );
    expect(() => planShards({ packages: [], files })).toThrow("PACKAGES");
    expect(() => planShards({ packages, files: [] })).toThrow("FILES");
    expect(() =>
      planShards({ packages: [...packages, packages[0]], files }),
    ).toThrow("PACKAGES");
    expect(() =>
      planShards({ packages: ["example.com/other"], files }),
    ).toThrow("CLOUD_PACKAGE_UNKNOWN");
  });
});

describe("one shard", () => {
  const ROOT = "github.com/legrch/farol";

  it("takes a shard number and either an evidence directory or --plan", () => {
    expect(parseShardArgs(["--shard", "2/4", "--plan"])).toMatchObject({
      shard: 2,
      shards: 4,
      plan: true,
    });
    for (const args of [
      [],
      ["--shard", "2/4"],
      ["--shard", "5/4", "--plan"],
      ["--shard", "0/4", "--plan"],
      ["--shard", "1/4", "--plan", "--evidence", "x"],
      ["--shard", "1/4", "--all"],
    ])
      expect(() => parseShardArgs(args)).toThrow();
  });

  it("names the failed Go tests by package and refuses a silent package", () => {
    const output = [
      "--- FAIL: TestParent (0.01s)",
      "    --- FAIL: TestParent/child (0.01s)",
      "FAIL",
      `FAIL\t${ROOT}/apps/engine/modules/a\t1.500s`,
      `ok  \t${ROOT}/apps/engine/modules/b\t2.250s`,
      `FAIL\t${ROOT}/apps/engine/modules/c [build failed]`,
      `?   \t${ROOT}/apps/engine/modules/d\t[no test files]`,
    ].join("\n");
    const names = ["a", "b", "c", "d", "e"].map(
      (n) => `${ROOT}/apps/engine/modules/${n}`,
    );
    expect(goReport(output, names)).toEqual({
      failures: [
        { where: "apps/engine/modules/a", test: "TestParent/child" },
        { where: "apps/engine/modules/c", test: "[build failed]" },
        { where: "apps/engine/modules/e", test: "(no result reported)" },
      ],
      timings: [
        ["apps/engine/modules/a", 1.5],
        ["apps/engine/modules/b", 2.25],
      ],
      passed: [names[1], names[3]],
      complete: false,
    });
    expect(goReport(output, names.slice(0, 4)).complete).toBe(true);
  });

  const suite = (id, ...files) => ({ id, runner: "vitest", files });
  const counts = { total: 1, passed: 1, failed: 0, skipped: 0, todo: 0 };
  const passing = (...names) => ({
    testResults: names.map((name) => ({
      name: "/r/" + name,
      status: "passed",
      startTime: 0,
      endTime: 1500,
      assertionResults: [{ status: "passed", fullName: "works" }],
    })),
  });

  it("names the failed test files and cases from the scope report", () => {
    const report = {
      results: [
        { id: "good", status: "PASS", counts },
        { id: "bad", status: "FAIL" },
        { id: "late", status: "BLOCKED", terminal: { timedOut: true } },
      ],
      notRun: 2,
    };
    const suites = {
      good: passing("tests/a.test.ts"),
      bad: {
        testResults: [
          {
            name: "/r/tests/b.test.ts",
            status: "failed",
            startTime: 0,
            endTime: 500,
            assertionResults: [
              { status: "passed", fullName: "b works" },
              { status: "failed", fullName: "b breaks" },
            ],
          },
        ],
      },
    };
    const found = typescriptReport(
      report,
      (id) => suites[id] ?? null,
      [suite("good", "tests/a.test.ts"), suite("bad", "tests/b.test.ts")],
      "/r",
    );
    expect(found.failures).toEqual([
      { where: "tests/b.test.ts", test: "b breaks" },
      { where: "late", test: "(timed out)" },
      { where: "typescript", test: "(2 suites not run)" },
      { where: "typescript", test: "(report suites differ from the plan)" },
      { where: "typescript", test: "(not a finished passing report)" },
    ]);
    expect(found.passed).toEqual(["tests/a.test.ts"]);
    expect(found.timings).toEqual([
      ["tests/a.test.ts", 1.5],
      ["tests/b.test.ts", 0.5],
    ]);
  });

  const planned = [
    suite("one", "tests/a.test.ts", "tests/b.test.ts"),
    { id: "git", runner: "node", files: ["tests/c.selftest.mjs"] },
  ];
  const finished = () => ({
    scope: "cloud",
    status: "PASS",
    finishedAt: "now",
    selected: 2,
    executed: 2,
    passed: 2,
    notRun: 0,
    results: [
      { id: "one", status: "PASS", counts },
      { id: "git", status: "PASS", counts },
    ],
  });
  const written = () => passing("tests/a.test.ts", "tests/b.test.ts");

  // The scope runner exits zero and leaves these two files.
  async function scoped(report, cases) {
    const directory = fs.mkdtempSync(path.join(os.tmpdir(), "farol-scope-"));
    try {
      const write = (name, value) =>
        value === undefined ||
        fs.writeFileSync(
          path.join(directory, name),
          typeof value === "string" ? value : JSON.stringify(value),
        );
      write("report.json", report);
      write("one.json", cases);
      const items = shardItems(
        {
          steps: [],
          go: { "go-root": [], "go-native": [] },
          files: planned.flatMap((one) => one.files),
        },
        "/e/files.json",
        planned,
      );
      const line = JSON.stringify({
        scope: "cloud",
        report: path.join(directory, "report.json"),
      });
      return await runShard({
        head: {},
        items,
        root: "/r",
        save: () => {},
        execute: async () => ({ exit: 0, output: line + "\n" }),
      });
    } finally {
      fs.rmSync(directory, { recursive: true });
    }
  }
  const statuses = (evidence) => evidence.results.map((one) => one.status);

  it("passes the files of a finished report of the planned suites", async () => {
    const evidence = await scoped(finished(), written());
    expect(evidence.failures).toEqual([]);
    expect(statuses(evidence)).toEqual(["PASS", "PASS", "PASS"]);
  });

  const changed = (change) => {
    const report = finished();
    change(report);
    return report;
  };
  it.each([
    ["an empty report file", "", written()],
    ["an empty report", {}, written()],
    ["no report file", undefined, written()],
    ["a truncated report", JSON.stringify(finished()).slice(0, 60), written()],
    [
      "a truncated suite report",
      finished(),
      JSON.stringify(written()).slice(0, 60),
    ],
    ["no suite report", finished(), undefined],
    ["an unfinished run", changed((r) => delete r.finishedAt), written()],
    ["a running report", changed((r) => (r.status = "RUNNING")), written()],
    ["fewer suites", changed((r) => r.results.pop()), written()],
    ["another suite", changed((r) => (r.results[1].id = "two")), written()],
    [
      "a doubled suite",
      changed((r) => (r.results[1] = r.results[0])),
      written(),
    ],
    ["another selection", changed((r) => (r.selected = 1)), written()],
    ["missing counts", changed((r) => delete r.results[1].counts), written()],
    [
      "counts that do not add up",
      changed((r) => (r.results[1].counts = { ...counts, total: 2 })),
      written(),
    ],
    ["a file fewer", finished(), passing("tests/a.test.ts")],
    ["another file", finished(), passing("tests/a.test.ts", "tests/x.test.ts")],
  ])("fails a zero-exit run with %s", async (_name, report, cases) => {
    const evidence = await scoped(report, cases);
    expect(statuses(evidence)).toContain("FAIL");
    expect(evidence.results).toHaveLength(3);
    expect(evidence.failures.length).toBeGreaterThan(0);
  });

  it("records one result for each assigned step, package and file", async () => {
    const assignment = {
      steps: ["typecheck", "lint"],
      go: {
        "go-root": [
          `${ROOT}/apps/engine/modules/a`,
          `${ROOT}/apps/engine/modules/b`,
        ],
        "go-native": [],
      },
      files: ["tests/a.test.ts"],
    };
    const items = shardItems(assignment, "/e/files.json", []);
    expect(items.map((item) => item.id)).toEqual(assignedIds(assignment));
    expect(items[2].command).toContain(`${ROOT}/apps/engine/modules/a`);
    expect(items[3].command).toContain("--only=/e/files.json");
    const saved = [];
    const evidence = await runShard({
      head: { sha: "s" },
      items,
      root: process.cwd(),
      save: (value) => saved.push(structuredClone(value)),
      execute: async (item) =>
        item.id === "typecheck"
          ? { exit: 2, output: "" }
          : {
              exit: 0,
              output:
                item.id === "go-root"
                  ? `ok  \t${ROOT}/apps/engine/modules/a\t1s\nok  \t${ROOT}/apps/engine/modules/b\t1s\n`
                  : "",
            },
    });
    expect(evidence.assigned).toEqual({
      gates: ["typecheck", "lint"],
      packages: assignment.go["go-root"],
      files: assignment.files,
    });
    expect(evidence.results.map((one) => [one.id, one.status])).toEqual([
      ["typecheck", "FAIL"],
      ["lint", "PASS"],
      [`${ROOT}/apps/engine/modules/a`, "PASS"],
      [`${ROOT}/apps/engine/modules/b`, "PASS"],
      // Exit zero without the runner's own report is not a pass.
      ["tests/a.test.ts", "FAIL"],
    ]);
    expect(evidence.complete).toBe(true);
    expect(saved[0]).toMatchObject({ complete: false, results: [] });
  });

  it("fails every package of a lane that exits red with each package ok", async () => {
    const items = shardItems(
      {
        steps: [],
        go: { "go-root": [`${ROOT}/apps/engine/modules/a`], "go-native": [] },
        files: [],
      },
      "/e/files.json",
    );
    const evidence = await runShard({
      head: {},
      items,
      root: process.cwd(),
      save: () => {},
      execute: async () => ({
        exit: 1,
        output: `ok  \t${ROOT}/apps/engine/modules/a\t1s\n`,
      }),
    });
    expect(evidence.results).toEqual([
      { id: `${ROOT}/apps/engine/modules/a`, status: "FAIL" },
    ]);
    expect(evidence.failures).toEqual([{ where: "go-root", test: "(exit 1)" }]);
  });

  it("runs an item through the owner guard and ends one that hangs", async () => {
    const directory = fs.mkdtempSync(path.join(os.tmpdir(), "farol-shard-"));
    // The guard watches the home it is given; this one is empty and ours.
    vi.stubEnv("HOME", directory);
    try {
      const execute = executor(process.cwd(), directory);
      const item = (id, script, timeoutMs = 60_000) => ({
        id,
        command: [process.execPath, "-e", script],
        timeoutMs,
      });
      expect(
        await execute(item("red", "console.log('said'); process.exit(3)")),
      ).toEqual({ exit: 3, output: "said\n" });
      expect(
        (await execute(item("hung", "setInterval(() => {}, 1000)", 2000))).exit,
      ).toBe(124);
      const absent = { id: "absent", command: ["./absent"], timeoutMs: 60_000 };
      expect((await execute(absent)).exit).not.toBe(0);
    } finally {
      vi.unstubAllEnvs();
      fs.rmSync(directory, { recursive: true });
    }
  }, 120_000);
});
