import { afterEach, expect, it, vi } from "vitest";
import fs from "node:fs/promises";
import { execFileSync, spawnSync } from "node:child_process";
import { packageLayout } from "../../tooling/package-layout.mjs";
import { verifyPackageContent } from "../../tooling/verify-package-content.mjs";
import { SIGNED_DERIVATIVE_SCHEMA } from "../../tooling/signed-derivative-contract.mjs";

vi.mock("node:child_process", () => ({
  execFileSync: vi.fn(() => {
    throw new Error("unexpected native execution");
  }),
  spawnSync: vi.fn(() => {
    throw new Error("unexpected native execution");
  }),
}));

const digest = "a".repeat(64);
// Metadata-only fixtures: these tests qualify no signed package, filesystem object or installed consumer.
function unsignedPackage() {
  return {
    schema: 7,
    treeDigestVersion: "farol.tree-digest/v2",
    product: "Farol",
    version: "0.2.7",
    bundleId: "io.github.legrch.farol",
    sourceCommit: "a".repeat(40),
    sourceTreeDigest: digest,
    buildId: digest,
    builtAt: "2026-10-14T12:00:00.000Z",
    artifactSha256: digest,
    sourceDirty: false,
    signing: {
      kind: "unsigned",
      reason: "stable-distribution",
      runtimeBytes: "unmodified-vendor-bundle",
    },
    electronSourceSha256: digest,
    notarized: false,
    updateChannel: "github-stable",
  };
}
afterEach(() => vi.restoreAllMocks());

it.each([
  [
    "derivative schema",
    () => ({ schema: SIGNED_DERIVATIVE_SCHEMA }),
    "PACKAGE_MANIFEST_SCHEMA_INVALID",
  ],
  ["schema 8", () => ({ schema: 8 }), "PACKAGE_MANIFEST_SCHEMA_INVALID"],
  [
    "developer-id signature",
    () => ({
      ...unsignedPackage(),
      signing: { ...unsignedPackage().signing, kind: "developer-id" },
    }),
    "PACKAGE_SIGNING_IDENTITY_INVALID",
  ],
  [
    "notarized claim",
    () => ({ ...unsignedPackage(), notarized: true }),
    "PACKAGE_NOTARIZATION_CLAIM_INVALID",
  ],
])(
  "existing package verifier refuses %s before filesystem/native work",
  async (_name, fixture, error) => {
    const io = Object.keys(fs)
      .filter((name) => typeof fs[name] === "function")
      .map((name) =>
        vi.spyOn(fs, name).mockImplementation(() => {
          throw new Error(`unexpected filesystem work: ${name}`);
        }),
      );
    await expect(
      verifyPackageContent({
        artifact: fixture(),
        appPath: "/synthetic/Farol.app",
        expectedVersion: "0.2.7",
        expectedBuildVersion: "36",
        expectedChannel: "github-stable",
      }),
    ).rejects.toThrow(error);
    for (const spy of io) expect(spy).not.toHaveBeenCalled();
    expect(execFileSync).not.toHaveBeenCalled();
    expect(spawnSync).not.toHaveBeenCalled();
  },
);

it("keeps package layouts closed to existing generations", () => {
  expect(() => packageLayout(SIGNED_DERIVATIVE_SCHEMA)).toThrow(
    "PACKAGE_MANIFEST_SCHEMA_INVALID",
  );
  expect(() => packageLayout(8)).toThrow("PACKAGE_MANIFEST_SCHEMA_INVALID");
  expect(packageLayout(7).core).toBe(true);
});
