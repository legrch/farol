// The hosted log ends with every red group of a run and its red tests.
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it } from "vitest";

const owned = [];
afterEach(() => {
  for (const root of owned.splice(0))
    fs.rmSync(root, { recursive: true, force: true });
});

describe("the printed report of a red scope", () => {
  it("lists every red group, its red tests and the groups that did not run", () => {
    const root = fs.mkdtempSync(path.join(os.tmpdir(), "farol-red-scope-"));
    owned.push(root);
    const run = path.join(root, "run");
    fs.mkdirSync(run);
    const write = (name, value) =>
      fs.writeFileSync(path.join(run, name), JSON.stringify(value));
    write("report.json", {
      status: "FAIL",
      suites: ["a", "b", "c", "d"].map((id) => ({ id })),
      results: [
        { id: "a", status: "FAIL" },
        { id: "b", status: "PASS" },
        { id: "c", status: "FAIL" },
      ],
    });
    const file = (name, status, assertionResults) => ({
      name: path.join(process.cwd(), name),
      status,
      assertionResults,
    });
    write("a.json", {
      testResults: [
        file("tests/x.test.ts", "failed", [
          { status: "passed", fullName: "x holds" },
          { status: "failed", fullName: "x breaks" },
        ]),
      ],
    });
    write("c.json", { testResults: [file("tests/y.test.ts", "failed", [])] });
    const output = execFileSync(
      process.execPath,
      ["tooling/print-failed-scope.mjs", root],
      { encoding: "utf8" },
    );
    expect(output.slice(output.indexOf("RED a"))).toBe(
      "RED a FAIL\n  tests/x.test.ts > x breaks\nRED c FAIL\n  tests/y.test.ts\nNOT RUN d\n",
    );
  });
});
