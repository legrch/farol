// The judge of the Shell tests under Seatbelt, over hand-written events. The
// step itself is pinned with the core plans.
import { execFileSync } from "node:child_process";
import { describe, expect, it } from "vitest";
import {
  shellNativeArgs,
  shellNativePassed,
  shellNativeTests,
} from "../../tooling/check-shell-native.mjs";

const lines = (names, Action = "pass") =>
  names.map((Test) => JSON.stringify({ Action, Test }) + "\n").join("");

describe("the Shell tests under Seatbelt", () => {
  it("runs the named tests behind both tags", () => {
    expect(shellNativeArgs.join(" ")).toBe(
      "test -json -count=1 -timeout=10m -tags=farol_native_root_scoped,farol_native_process -run=^(TestNativeOwnedLeafDrain|TestNativeRootScopedPinnedSleepCancellation|TestNativeRootScopedSupervisorBash)$ ./apps/engine/modules/computer/infra/clients/process",
    );
  });

  it("names tests that exist behind the tags", () => {
    for (const name of shellNativeTests) {
      const file = execFileSync(
        "git",
        ["grep", "-l", `func ${name}(`, "--", shellNativeArgs.at(-1)],
        { encoding: "utf8" },
      ).trim();
      const source = execFileSync(
        "git",
        ["grep", "-h", "go:build", "--", file],
        {
          encoding: "utf8",
        },
      );
      expect(source, name).toMatch(/^\/\/go:build darwin && farol_native_/u);
    }
  });

  it("asks every test to have passed", () => {
    expect(shellNativePassed(lines(shellNativeTests))).toEqual([
      ...shellNativeTests,
    ]);
    const [first, ...rest] = shellNativeTests;
    expect(() => shellNativePassed("")).toThrow(
      "SHELL_NATIVE_NOT_PASSED:" + shellNativeTests.join(","),
    );
    expect(() =>
      shellNativePassed(lines(rest) + lines([first], "skip")),
    ).toThrow("SHELL_NATIVE_NOT_PASSED:" + first);
    expect(() =>
      shellNativePassed(
        lines([`${first}/signal`], "skip") + lines(shellNativeTests),
      ),
    ).toThrow(`SHELL_NATIVE_SKIPPED:${first}/signal`);
  });
});
