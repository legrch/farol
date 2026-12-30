// A focused run on Linux must leave out what the portable scope leaves out,
// from the same list, say so, and lose nothing else.
import { spawnSync } from "node:child_process";
import { describe, expect, it } from "vitest";
import {
  describeLeftOut,
  focusRuns,
  narrowPattern,
  parseFocusArgs,
} from "../../tooling/focus-vitest.mjs";
import {
  cloudDeferredFiles,
  cloudMixedFiles,
} from "../../tooling/cloud-test-prerequisites.mjs";
import { discoverTests } from "../../tooling/test-scopes.mjs";
import { classifyTests, planTests } from "../../tooling/test-scope-plan.mjs";

const files = discoverTests();
const renderer = "vitest.renderer.config.ts";
const excluded = (run) =>
  run.args.filter((_, index) => run.args[index - 1] === "--exclude");
const patternOf = (run) =>
  run.args.includes("--testNamePattern")
    ? run.args[run.args.indexOf("--testNamePattern") + 1]
    : null;
// What a run executes: file, whether by the window's config, and which cases.
const executed = (file, config, pattern) =>
  [file, config ? "window" : "node", pattern ?? ""].join("\t");

describe("a focused Vitest run on Linux", () => {
  it("over every file runs exactly what the portable scope runs", () => {
    const { runs, left } = focusRuns([], files);
    const focus = runs.flatMap((run) =>
      run.files.map((file) =>
        executed(file, run.args.includes(renderer), patternOf(run)),
      ),
    );
    const portable = planTests("cloud", files)
      .suites.filter((suite) => suite.runner === "vitest")
      .flatMap((suite) =>
        suite.files.map((file) =>
          executed(file, suite.config, suite.testNamePattern),
        ),
      );
    expect(focus.sort()).toEqual(portable.sort());
    expect(left.map((entry) => entry.file).sort()).toEqual(
      [...cloudDeferredFiles, ...cloudMixedFiles]
        .map((entry) => entry.file)
        .sort(),
    );
    // What a run does not name as its own, it tells Vitest to leave.
    const { nodeUnit, integration } = classifyTests(files);
    const plain = runs.find(
      (run) => !run.args.includes(renderer) && patternOf(run) === null,
    );
    expect([...plain.files, ...excluded(plain)].sort()).toEqual(
      [...nodeUnit, ...integration].sort(),
    );
  });

  it("takes Vitest's filters and says what it left out", () => {
    const { runs, left } = focusRuns(
      ["chat-operation-ledger", "build-provenance", "tests/unit/lock-flags"],
      files,
    );
    expect(runs.map((run) => run.files)).toEqual([
      ["tests/unit/lock-flags.test.ts"],
      ["tests/integration/build-provenance.test.mjs"],
    ]);
    expect(excluded(runs[0]).sort()).toEqual([
      "tests/integration/build-provenance.test.mjs",
      "tests/integration/chat-operation-ledger.test.ts",
    ]);
    const lines = describeLeftOut(left);
    expect(lines).toHaveLength(2);
    expect(lines.join("\n")).toContain(
      "left out on Linux: tests/integration/chat-operation-ledger.test.ts (Darwin",
    );
    expect(lines.join("\n")).toContain(
      "left out on Linux: tests/integration/build-provenance.test.mjs: the cases " +
        JSON.stringify(cloudMixedFiles[0].excludedTests[0]),
    );
  });

  it("runs nothing, rather than everything, when all of it is left out", () => {
    const { runs, left } = focusRuns(["chat-operation-ledger"], files);
    expect(runs).toEqual([]);
    expect(left).toHaveLength(1);
  });

  it("leaves a selection that matches no file to Vitest to refuse", () => {
    const { runs } = focusRuns(["no-such-test"], files);
    expect(runs).toEqual([{ files: [], args: ["run", "no-such-test"] }]);
  });

  it("runs the window's files by their own config", () => {
    for (const args of [
      ["apps/desktop/renderer"],
      ["--config", renderer, "apps/desktop/renderer"],
    ]) {
      const { runs } = focusRuns(args, files);
      expect(runs).toHaveLength(1);
      expect(runs[0].args.slice(0, 4)).toEqual([
        "run",
        "apps/desktop/renderer",
        "--config",
        renderer,
      ]);
    }
  });

  it("puts the filters where no flag can take one for its value", () => {
    const { runs } = focusRuns(
      ["lock-flags", "build-provenance", "--silent"],
      files,
    );
    const mixed = "tests/integration/build-provenance.test.mjs";
    expect(runs.map((run) => run.args.slice(0, 4))).toContainEqual([
      "run",
      "lock-flags",
      "build-provenance",
      "--silent",
    ]);
    expect(runs.map((run) => run.args.slice(0, 3))).toContainEqual([
      "run",
      mixed,
      "--silent",
    ]);
  });

  it("takes the value of a flag that always has one, however it is written", () => {
    expect(
      parseFocusArgs([
        "lock-flags",
        "--outputFile",
        "out.json",
        "--max-workers",
        "1",
        "--test-name-pattern=reads",
        "--silent=false",
      ]),
    ).toEqual({
      filters: ["lock-flags"],
      flags: ["--outputFile=out.json", "--maxWorkers=1", "--silent=false"],
      config: null,
      pattern: "reads",
    });
  });

  it("refuses a flag whose value it cannot tell from a filter", () => {
    for (const flag of ["--silent", "-u", "--changed", "--no-such-flag"])
      expect(() => parseFocusArgs([flag, "lock-flags"])).toThrow(
        "FOCUS_VITEST_VALUE_UNCLEAR:" + flag,
      );
    expect(() => parseFocusArgs(["lock-flags", "--dir"])).toThrow(
      "FOCUS_VITEST_VALUE_MISSING:--dir",
    );
  });

  it("refuses one report file for several runs", () => {
    const report = "--outputFile=out.json";
    expect(() => focusRuns([report], files)).toThrow(
      "FOCUS_VITEST_OUTPUT_FILE_SHARED",
    );
    expect(focusRuns(["lock-flags", report], files).runs).toHaveLength(1);
  });

  // The real entry point and the real Vitest.
  const focus = (...args) => {
    const child = spawnSync(
      process.execPath,
      ["tooling/focus-vitest.mjs", ...args],
      { encoding: "utf8" },
    );
    return { status: child.status, out: child.stdout + child.stderr };
  };
  const nothing = "FOCUS_VITEST_NOTHING_TO_RUN_ON_LINUX";

  it("passes where a selected case ran", { timeout: 60_000 }, () => {
    const { status, out } = focus("tests/unit/lock-flags", "--silent");
    expect(status, out).toBe(0);
    expect(out).not.toContain(nothing);
  });

  it("fails where no selected case ran", { timeout: 90_000 }, () => {
    const left = cloudMixedFiles.find((entry) =>
      entry.file.endsWith("build-provenance.test.mjs"),
    ).excludedTests[0];
    for (const args of [
      // Only a case that is left out on Linux.
      ["build-provenance", "-t", left],
      ["tests/unit/lock-flags", "-t", "no such case"],
      ["chat-operation-ledger"],
    ]) {
      const { status, out } = focus(...args);
      expect(status, out).toBe(1);
      expect(out).toContain(nothing);
    }
  });

  it("keeps the caller's flags and narrows a mixed file's cases further", () => {
    const { runs } = focusRuns(
      ["build-provenance", "-t", "finds|reads", "--retry", "0"],
      files,
    );
    for (const run of runs) {
      expect(run.args).toContain("--retry=0");
      expect(run.args).not.toContain("-t");
    }
    const listed = cloudMixedFiles.find(
      (entry) => entry.file === "tests/integration/build-provenance.test.mjs",
    );
    const own = runs.find((run) => run.files[0] === listed.file);
    const pattern = new RegExp(patternOf(own));
    expect(pattern.test("provenance reads a file")).toBe(true);
    expect(pattern.test("provenance writes a file")).toBe(false);
    expect(pattern.test(`provenance ${listed.excludedTests[0]}`)).toBe(false);
    const suite = new RegExp(narrowPattern("^Go launch ", "b"));
    expect(suite.test("Go launch a then b")).toBe(true);
    expect(suite.test("Other a then b")).toBe(false);
  });
});
