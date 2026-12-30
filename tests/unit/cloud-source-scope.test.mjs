import { describe, expect, it } from "vitest";
import fs from "node:fs";
import {
  cloudDeferredFiles,
  cloudMixedFiles,
  cloudSelection,
  cloudPattern,
  nativeHelperFiles,
  nativeLockFiles,
} from "../../tooling/cloud-test-prerequisites.mjs";
import { planTests } from "../../tooling/test-scope-plan.mjs";
import {
  discoverTests,
  parseScopeArgs,
  suiteCommand,
  selectionDigest,
} from "../../tooling/test-scopes.mjs";

const files = discoverTests();
describe("Cloud source scope", () => {
  it("includes every ordinary file by default and records every deferred resource boundary", () => {
    const plan = planTests("cloud", files);
    const selected = plan.suites.flatMap((suite) => suite.files ?? []);
    const all = files.filter((file) => !file.endsWith("_test.go"));
    expect(new Set(selected).size).toBe(selected.length);
    expect(
      [...selected, ...plan.deferredFiles.map((entry) => entry.file)].sort(),
    ).toEqual(all);
    for (const entry of plan.deferredFiles)
      expect(entry.prerequisite.length).toBeGreaterThan(20);
    expect(selected).toContain("tests/unit/shell-support-build.test.mjs");
    expect(selected).toContain("tests/unit/fixtures.test.mjs");
    expect(selected).toContain("apps/desktop/host/startup/startup.test.ts");
    expect(selected).toContain("tests/integration/bounded-process.test.mjs");
    expect(plan.goChecks).toContain("test:core");
  });
  it("runs every lock suite in Cloud and keeps each one on the native host", () => {
    const cloud = planTests("cloud", files).suites.flatMap(
      (suite) => suite.files ?? [],
    );
    const native = planTests("native", files).suites.flatMap(
      (suite) => suite.files,
    );
    // 7 suites and the call pin: none of them may slide back to deferred.
    expect(nativeLockFiles).toHaveLength(8);
    for (const file of nativeLockFiles) {
      expect(cloud).toContain(file);
      expect(native).toContain(file);
    }
    expect(() =>
      planTests(
        "native",
        files.filter((file) => file !== "apps/desktop/lock/open.test.ts"),
      ),
    ).toThrow("TEST_SCOPE_DECLARATION_MISSING:apps/desktop/lock/open.test.ts");
    expect(() =>
      planTests(
        "native",
        files.filter((file) => file !== "tests/unit/lock-flags.test.ts"),
      ),
    ).toThrow("NATIVE_LOCK_DECLARATION_INVALID:tests/unit/lock-flags.test.ts");
  });
  it("runs every helper suite in Cloud and keeps each one on the native host", () => {
    const cloud = planTests("cloud", files).suites.flatMap(
      (suite) => suite.files ?? [],
    );
    const native = planTests("native", files).suites.flatMap(
      (suite) => suite.files,
    );
    expect(nativeHelperFiles).toHaveLength(1);
    for (const file of nativeHelperFiles) {
      expect(cloud).toContain(file);
      expect(native).toContain(file);
    }
    const missing = "tests/integration/core-profile-storage.test.ts";
    expect(() =>
      planTests(
        "native",
        files.filter((file) => file !== missing),
      ),
    ).toThrow("NATIVE_HELPER_DECLARATION_INVALID:" + missing);
  });
  it("keeps source Hunt properties in Cloud and build-bound reporting in full CI", () => {
    const plan = planTests("cloud", files);
    const selected = plan.suites.flatMap((suite) => suite.files ?? []);
    for (const file of [
      "tests/hunt/model.test.ts",
      "tests/hunt/proof.test.ts",
      "tests/hunt/selftest.test.ts",
    ])
      expect(selected).toContain(file);
    const scripts = JSON.parse(
      fs.readFileSync(new URL("../../package.json", import.meta.url), "utf8"),
    ).scripts;
    expect(scripts["ci:cloud"]).not.toContain("hunt:report");
    expect(scripts.ci).toContain("hunt:report");
    expect(plan.artifactGates).toContain("NOT RUN");
    for (const suite of plan.suites.filter(
      (item) => item.id.startsWith("node-cloud-") && !item.id.includes("mixed"),
    )) {
      expect(suiteCommand(suite, "/reports", "/node", "/go").args).toContain(
        "--maxWorkers=2",
      );
      expect(suite.timeoutMs).toBe(300000);
    }
    for (const suite of planTests("unit", files).suites.filter(
      (item) => item.runner === "vitest",
    ))
      expect(suiteCommand(suite, "/reports", "/node", "/go").args).toContain(
        "--no-file-parallelism",
      );
  });
  it("deals the ordinary files out, so that neighbours by name are in different groups", () => {
    const groups = planTests("cloud", files)
      .suites.filter((suite) => /^node-cloud-\d+$/u.test(suite.id))
      .map((suite) => suite.files);
    expect(groups.length).toBeGreaterThan(1);
    const sizes = groups.map((group) => group.length);
    expect(Math.max(...sizes)).toBeLessThanOrEqual(64);
    expect(Math.max(...sizes) - Math.min(...sizes)).toBeLessThanOrEqual(1);
    groups
      .flat()
      .sort()
      .forEach((file, index) =>
        expect(groups[index % groups.length]).toContain(file),
      );
  });
  it("includes new portable files without a passing-test allowlist", () => {
    const added = "tests/integration/new-portable-contract.test.ts";
    const plan = planTests("cloud", [...files, added]);
    expect(plan.suites.flatMap((suite) => suite.files ?? [])).toContain(added);
  });
  it("refuses stale native declarations instead of silently retaining an exception", () => {
    expect(() =>
      cloudSelection(
        files.filter((file) => file !== cloudDeferredFiles[0].file),
      ),
    ).toThrow("CLOUD_PREREQUISITE_DECLARATION_INVALID");
  });
  it("retains mixed-file portable tests and passes an escaped native-case selector to Vitest", () => {
    const plan = planTests("cloud", files);
    for (const entry of cloudMixedFiles) {
      const suite = plan.suites.find(
        (candidate) =>
          candidate.files?.length === 1 && candidate.files[0] === entry.file,
      );
      const pattern = new RegExp(suite.testNamePattern);
      if (entry.excludedTests) {
        expect(pattern.test("group a new portable assertion")).toBe(true);
        for (const name of entry.excludedTests)
          expect(pattern.test("group " + name)).toBe(false);
      } else {
        expect(
          pattern.test(entry.includedSuite + " validates a response"),
        ).toBe(true);
        expect(
          pattern.test("public full-read raw source digest native read"),
        ).toBe(false);
      }
      expect(suiteCommand(suite, "/reports", "/node", "/go").args).toContain(
        suite.testNamePattern,
      );
    }
    const pattern = new RegExp(
      cloudPattern({ excludedTests: ["literal (a)+.[b]?"] }),
    );
    expect(pattern.test("group literal (a)+.[b]?")).toBe(false);
    expect(pattern.test("group literal aaaaxb")).toBe(true);
  });
  it("binds selection policy bytes and never labels its partial selection as native acceptance", () => {
    const before = selectionDigest([], () => "original");
    expect(
      selectionDigest([], (file) =>
        file === "tooling/cloud-test-prerequisites.mjs"
          ? "changed"
          : "original",
      ),
    ).not.toBe(before);
    const plan = planTests("cloud", files);
    expect(plan.claim).toContain("NOT RUN");
    expect(plan.deferredFiles.some((entry) => entry.mixed)).toBe(true);
    expect(plan.suites.some((suite) => suite.runner === "go")).toBe(false);
    expect(plan.suites.find((suite) => suite.runner === "node").files).toEqual([
      "tests/fixtures/ordinary-git-environment.selftest.mjs",
    ]);
  });
  it("narrows to named files with the same suite flags, for a split run", () => {
    const full = planTests("cloud", files).suites;
    const mixed = cloudMixedFiles[0].file;
    const only = [
      "tests/unit/shell-support-build.test.mjs",
      mixed,
      "tests/fixtures/ordinary-git-environment.selftest.mjs",
    ];
    const narrowed = planTests("cloud", files, only).suites;
    expect(narrowed.flatMap((suite) => suite.files).sort()).toEqual(
      [...only].sort(),
    );
    const flags = (suites, file) => {
      const suite = suites.find((item) => item.files.includes(file));
      return [suite.runner, suite.config, suite.testNamePattern, suite.workers];
    };
    for (const file of only)
      expect(flags(narrowed, file)).toEqual(flags(full, file));
    expect(narrowed.some((suite) => suite.id === "renderer-unit")).toBe(false);
  });
  it("refuses a narrowing that the cloud selection cannot run", () => {
    expect(() =>
      planTests("cloud", files, [cloudDeferredFiles[0].file]),
    ).toThrow("TEST_ONLY_UNKNOWN");
    expect(() => planTests("cloud", files, [])).toThrow("TEST_DISCOVERY_EMPTY");
    expect(() => planTests("unit", files, files.slice(0, 1))).toThrow(
      "TEST_ONLY_SCOPE_INVALID",
    );
    expect(parseScopeArgs(["--scope=cloud", "--only=list.json"])).toEqual({
      scope: "cloud",
      list: false,
      only: "list.json",
    });
    for (const args of [
      ["--scope=unit", "--only=list.json"],
      ["--scope=cloud", "--only="],
      ["--scope=cloud", "--only=a", "--only=b"],
    ])
      expect(() => parseScopeArgs(args)).toThrow();
  });
});
