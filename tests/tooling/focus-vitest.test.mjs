// A focused run on Linux must leave out what the portable scope leaves out,
// from the same list, say so, and lose nothing else.
import { describe, expect, it } from "vitest";
import {
  describeLeftOut,
  focusRuns,
  narrowPattern,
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
      ["unregistered-app-copy", "promotion-flow", "tests/unit/lock-flags"],
      files,
    );
    expect(runs.map((run) => run.files)).toEqual([
      ["tests/unit/lock-flags.test.ts"],
      ["tests/integration/promotion-flow.test.mjs"],
    ]);
    expect(excluded(runs[0]).sort()).toEqual([
      "tests/integration/promotion-flow.test.mjs",
      "tests/unit/unregistered-app-copy.test.mjs",
    ]);
    const lines = describeLeftOut(left);
    expect(lines).toHaveLength(2);
    expect(lines.join("\n")).toContain(
      "left out on Linux: tests/unit/unregistered-app-copy.test.mjs (macOS",
    );
    expect(lines.join("\n")).toContain("renameatx_np");
  });

  it("runs nothing, rather than everything, when all of it is left out", () => {
    const { runs, left } = focusRuns(["unregistered-app-copy"], files);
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
      expect(runs[0].args.slice(0, 3)).toEqual(["run", "--config", renderer]);
    }
  });

  it("keeps the caller's flags and narrows a mixed file's cases further", () => {
    const { runs } = focusRuns(
      ["readonly.test", "-t", "attests|reads", "--retry", "0"],
      files,
    );
    for (const run of runs) {
      expect(run.args).toContain("--retry=0");
      expect(run.args).not.toContain("-t");
    }
    const listed = cloudMixedFiles.find(
      (entry) =>
        entry.file === "src/modules/computer/infra/native/readonly.test.ts",
    );
    const own = runs.find((run) => run.files[0] === listed.file);
    const pattern = new RegExp(patternOf(own));
    expect(pattern.test("readonly reads a file")).toBe(true);
    expect(pattern.test("readonly writes a file")).toBe(false);
    expect(pattern.test(`readonly ${listed.excludedTests[0]}`)).toBe(false);
    const suite = new RegExp(narrowPattern("^Go launch ", "b"));
    expect(suite.test("Go launch a then b")).toBe(true);
    expect(suite.test("Other a then b")).toBe(false);
  });
});
