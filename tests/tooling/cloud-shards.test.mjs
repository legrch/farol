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
        expect(assignedIds(one).length).toBeGreaterThan(0);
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
        "boot/container",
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
    const name = "github.com/legrch/farol/modules/new/domain/thing";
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
      `FAIL\t${ROOT}/modules/a\t1.500s`,
      `ok  \t${ROOT}/modules/b\t2.250s`,
      `FAIL\t${ROOT}/modules/c [build failed]`,
      `?   \t${ROOT}/modules/d\t[no test files]`,
    ].join("\n");
    const names = ["a", "b", "c", "d", "e"].map((n) => `${ROOT}/modules/${n}`);
    expect(goReport(output, names)).toEqual({
      failures: [
        { where: "modules/a", test: "TestParent/child" },
        { where: "modules/c", test: "[build failed]" },
        { where: "modules/e", test: "(no result reported)" },
      ],
      timings: [
        ["modules/a", 1.5],
        ["modules/b", 2.25],
      ],
      complete: false,
    });
    expect(goReport(output, names.slice(0, 4)).complete).toBe(true);
  });

  it("names the failed test files and cases from the scope report", () => {
    const report = {
      results: [
        { id: "good", status: "PASS" },
        { id: "bad", status: "FAIL" },
        { id: "late", status: "BLOCKED", terminal: { timedOut: true } },
      ],
      notRun: 2,
    };
    const suites = {
      good: {
        testResults: [
          { name: "/r/tests/a.test.ts", startTime: 0, endTime: 1500 },
        ],
      },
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
    expect(typescriptReport(report, (id) => suites[id] ?? null, "/r")).toEqual({
      failures: [
        { where: "tests/b.test.ts", test: "b breaks" },
        { where: "late", test: "(timed out)" },
        { where: "typescript", test: "(2 suites not run)" },
      ],
      timings: [
        ["tests/a.test.ts", 1.5],
        ["tests/b.test.ts", 0.5],
      ],
    });
  });

  it("runs every item after a failure and marks the evidence complete only then", async () => {
    const assignment = {
      steps: ["typecheck", "lint"],
      go: { "go-root": [`${ROOT}/modules/a`], "go-native": [] },
      files: ["tests/a.test.ts"],
    };
    const items = shardItems(assignment, "/e/files.json");
    expect(items.map((item) => item.id)).toEqual(assignedIds(assignment));
    expect(items[2].command).toContain(`${ROOT}/modules/a`);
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
                  ? `ok  \t${path.posix.join(ROOT, "modules/a")}\t1s\n`
                  : "",
            },
    });
    expect(evidence.results.map((one) => [one.id, one.status])).toEqual([
      ["typecheck", "FAIL"],
      ["lint", "PASS"],
      ["go-root", "PASS"],
      // Exit zero without the runner's own report is not a pass.
      ["typescript", "FAIL"],
    ]);
    expect(evidence.complete).toBe(true);
    expect(saved[0]).toMatchObject({ complete: false, results: [] });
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
