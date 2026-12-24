// The judge of the gated tests, over hand-written `go test -json` events.
// The step itself is pinned with the core plans and the cloud split.
import { execFileSync } from "node:child_process";
import { dirname } from "node:path";
import { describe, expect, it } from "vitest";
import {
  ingressNativeArgs,
  ingressNativeCounts,
  ingressNativeEnv,
  ingressNativeFailures,
  ingressNativePackages,
} from "../../tooling/check-ingress-native.mjs";

const [container, computer, retirement, startup] = ingressNativePackages;
const lines = (events) =>
  events.map((event) => JSON.stringify(event)).join("\n") + "\n";
const test = (Package, Test, Action, Output) => [
  ...(Output ? [{ Action: "output", Package, Test, Output }] : []),
  { Action, Package, Test },
];
const finished = (Package, Action = "pass") => [{ Action, Package }];
const passing = () => [
  ...test(computer, "TestNativeScratch", "pass"),
  ...finished(computer),
  ...test(retirement, "TestNativeChat", "pass"),
  ...finished(retirement),
  ...test(startup, "TestNativeCustody", "pass"),
  ...finished(startup),
  ...test(container, "TestNativeStart", "pass"),
];

describe("the gated tests", () => {
  it("runs the whole packages with the flag, one at a time", () => {
    expect(ingressNativeArgs.join(" ")).toBe(
      "test -json -count=1 -p=1 ./boot/container ./tests/integration/computerroot ./tests/integration/retirement ./tests/integration/startup -ingress-native",
    );
  });

  // A gated test elsewhere would be skipped in every run and stay green.
  it("lists every package whose tests take the flag", () => {
    const gated = execFileSync(
      "git",
      ["grep", "-lE", 'role\\.Native\\(|"ingress-native"', "--", "*_test.go"],
      { encoding: "utf8" },
    );
    const packages = gated
      .split("\n")
      .filter(Boolean)
      .map((file) => "github.com/legrch/farol/" + dirname(file));
    expect([...new Set(packages)].sort()).toEqual([...ingressNativePackages]);
  });

  it("counts a run whose other skips name another constraint", () => {
    const output = lines([
      ...passing(),
      ...test(
        container,
        "TestShell",
        "skip",
        "a_test.go:1: macOS: the Shell support\n",
      ),
      ...finished(container),
    ]);
    expect(ingressNativeCounts(output)).toMatchObject({
      passed: 4,
      skipped: 1,
      packages: 4,
    });
  });

  it("names a test that skipped for the flag beside passing tests", () => {
    const output = lines([
      ...passing(),
      ...test(
        container,
        "TestGated",
        "skip",
        "a_test.go:1: Requires exclusive native lane and -ingress-native\n",
      ),
      ...finished(container),
    ]);
    expect(() => ingressNativeCounts(output)).toThrow(
      "INGRESS_NATIVE_SKIPPED:TestGated",
    );
  });

  it("refuses a run in which a package or nothing ran", () => {
    expect(() =>
      ingressNativeCounts(
        lines([...test(retirement, "TestA", "pass"), ...finished(retirement)]),
      ),
    ).toThrow("GO_TEST_REPORT_INCOMPLETE");
    expect(() =>
      ingressNativeCounts(
        lines(
          ingressNativePackages.flatMap((name) => [
            ...test(name, "TestA", "skip"),
            ...finished(name),
          ]),
        ),
      ),
    ).toThrow("TEST_ZERO_EXECUTED");
    expect(() =>
      ingressNativeCounts(
        lines([...passing(), ...finished(container, "fail")]),
      ),
    ).toThrow("INGRESS_NATIVE_FAILED");
  });

  it("does not let one package hide another that only skipped", () => {
    const output = lines([
      ...test(computer, "TestNativeScratch", "pass"),
      ...finished(computer),
      ...test(retirement, "TestNativeChat", "pass"),
      ...finished(retirement),
      ...test(startup, "TestNativeCustody", "pass"),
      ...finished(startup),
      ...test(container, "TestShell", "skip", "a_test.go:1: macOS only\n"),
      ...finished(container),
    ]);
    expect(() => ingressNativeCounts(output)).toThrow(
      "INGRESS_NATIVE_NOTHING_PASSED:" + container,
    );
  });

  it("keeps only the build options of an inherited GOFLAGS", () => {
    const inherited =
      "-run=TestNothing --skip=Native -short -mod=mod '-tags=a b' -count=0 -failfast -buildvcs=false -list=. -exec=true -n";
    const env = ingressNativeEnv({ HOME: "/h", GOFLAGS: "-run=x" }, inherited);
    expect(env).toEqual({
      HOME: "/h",
      GOFLAGS: "-buildvcs=auto -mod=mod '-tags=a b' -buildvcs=false",
    });
  });

  // An empty variable would let `go env -w` settings apply again.
  it("never leaves GOFLAGS empty", () => {
    for (const inherited of ["", "-run=TestNothing"])
      expect(ingressNativeEnv({}, inherited).GOFLAGS).toBe("-buildvcs=auto");
  });

  it("prints what the failed tests and builds said and nothing else", () => {
    const output = lines([
      ...test(retirement, "TestGood", "pass", "quiet\n"),
      ...test(retirement, "TestBad", "fail", "a_test.go:9: broke\n"),
      {
        Action: "build-output",
        ImportPath: container,
        Output: "undefined: x\n",
      },
    ]);
    expect(ingressNativeFailures(output)).toBe(
      "a_test.go:9: broke\nundefined: x\n",
    );
  });
});
