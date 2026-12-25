// The parts of the portable tests must add up to the whole selection. A pull
// request runs each part on a machine of its own through the entry point of the
// whole run; here the real inventory of test files is divided and the entry
// point is asked what each part would run.
import { execFileSync } from "node:child_process";
import { describe, expect, it } from "vitest";
import {
  assertEveryFileOnce,
  dividePortableFiles,
  planPortablePart,
  portableParts,
} from "../../tooling/portable-test-plan.mjs";
import { planTests } from "../../tooling/test-scope-plan.mjs";
import { discoverTests, parseScopeArgs } from "../../tooling/test-scopes.mjs";

const TIMEOUT = 60_000;
const numbers = Array.from({ length: portableParts }, (_, i) => i + 1);
const names = numbers.map((number) => `${number}/${portableParts}`);
const filesOf = (plan) => plan.suites.flatMap((suite) => suite.files);
// How a file is run, whatever the number of its group.
const runsOf = (plan) =>
  plan.suites.flatMap((suite) =>
    suite.files.map((file) =>
      JSON.stringify([
        file,
        suite.runner,
        suite.config ?? null,
        suite.testNamePattern ?? null,
        suite.workers ?? null,
        suite.timeoutMs,
      ]),
    ),
  );
const listed = (part) =>
  JSON.parse(
    execFileSync(
      process.execPath,
      ["tooling/test-scopes.mjs", "--scope=cloud", `--part=${part}`, "--list"],
      { encoding: "utf8", maxBuffer: 16 * 1024 * 1024 },
    ),
  );

const files = discoverTests();
const whole = planTests("cloud", files);

describe("the parts of the portable tests", () => {
  it(
    "run every file of the whole run exactly once, each as it runs there",
    () => {
      const plans = names.map(listed);
      expect(plans.map((plan) => plan.part)).toEqual(names);
      for (const plan of plans) expect(plan.suites.length).toBeGreaterThan(0);
      const ran = plans.flatMap(filesOf);
      expect(new Set(ran).size).toBe(ran.length);
      expect(ran.toSorted()).toEqual(filesOf(whole).toSorted());
      // Runner, config, name pattern, workers and time limit of every file.
      expect(plans.flatMap(runsOf).toSorted()).toEqual(
        runsOf(whole).toSorted(),
      );
    },
    TIMEOUT,
  );

  it("are derived from the selection, so a new file is in one of them", () => {
    const added = "tests/tooling/added-later.test.mjs";
    const divided = dividePortableFiles([...filesOf(whole), added]);
    expect(divided).toHaveLength(portableParts);
    expect(divided.filter((part) => part.includes(added))).toHaveLength(1);
    expect(divided.flat().toSorted()).toEqual(
      [...filesOf(whole), added].toSorted(),
    );
  });

  it("put the longest file first onto the lightest part", () => {
    expect(
      dividePortableFiles(["a", "b", "c", "d", "e"], 2, {
        d: 10,
        a: 4,
        e: 4,
        b: 3,
        c: 1,
      }),
    ).toEqual([
      ["c", "d"],
      ["a", "b", "e"],
    ]);
  });

  it("count a file that lasts minutes whole and another one half", () => {
    // By its plain seconds one of the others would join the long one.
    expect(
      dividePortableFiles(["long", "a", "b", "c"], 2, {
        long: 300,
        a: 199,
        b: 199,
        c: 199,
      }),
    ).toEqual([["long"], ["a", "b", "c"]]);
  });

  it("are refused when a file is missing or runs twice", () => {
    const plan = (...selected) => ({ suites: [{ files: selected }] });
    expect(() =>
      assertEveryFileOnce(plan("a", "b"), [plan("b"), plan("a")]),
    ).not.toThrow();
    for (const parts of [
      [plan("a"), plan()],
      [plan("a", "b"), plan("b")],
      [plan("a"), plan("c")],
    ])
      expect(() => assertEveryFileOnce(plan("a", "b"), parts)).toThrow(
        "TEST_PART_UNION",
      );
  });

  it("are named only as one of the parts there are", () => {
    for (const part of ["0/3", "4/3", "1/2", "1/1", "1", "01/3", "1/3 ", ""])
      expect(() => planPortablePart(files, part), part).toThrow(
        "TEST_PART_INVALID",
      );
    expect(parseScopeArgs(["--scope=cloud", "--part=1/3"])).toEqual({
      scope: "cloud",
      list: false,
      part: "1/3",
    });
    for (const args of [
      ["--scope=unit", "--part=1/3"],
      ["--scope=cloud", "--part="],
      ["--scope=cloud", "--part=1/3", "--part=2/3"],
      ["--scope=cloud", "--part=1/3", "--only=list.json"],
    ])
      expect(() => parseScopeArgs(args), args.join(" ")).toThrow();
  });
});
