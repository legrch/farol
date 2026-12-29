import { describe, expect, it } from "vitest";
import {
  BuildIdentitySchema,
  canonicalBuildIdentityPayload,
  type BuildIdentity,
} from "./identity";

const identity: BuildIdentity = {
  schema: 1,
  product: "Farol",
  version: "1.2.3",
  bundleId: "io.github.legrch.farol",
  updateChannel: "local-preview-only",
  builtAt: "2026-10-01T00:00:00.000Z",
  sourceCommit: "a".repeat(40),
  sourceTreeDigest: "b".repeat(64),
  sourceDirty: false,
  buildId: "c".repeat(64),
};
const parses = (change: object) =>
  BuildIdentitySchema.safeParse({ ...identity, ...change }).success;

describe("build identity", () => {
  it("holds each release channel to its version form and build number", () => {
    const beta = {
      updateChannel: "github-owner-beta",
      version: "1.2.3-owner.beta.4",
      buildVersion: "4",
    };
    const stable = { updateChannel: "github-stable", buildVersion: "4" };
    expect(parses({})).toBe(true);
    expect(parses(beta)).toBe(true);
    expect(parses(stable)).toBe(true);
    expect(parses({ ...beta, version: "1.2.3" })).toBe(false);
    expect(parses({ ...beta, buildVersion: undefined })).toBe(false);
    expect(parses({ ...stable, version: beta.version })).toBe(false);
    expect(parses({ ...stable, buildVersion: undefined })).toBe(false);
    expect(parses({ builtAt: "2026-10-01T00:00:00Z" })).toBe(false);
  });

  it("hashes a fixed field order without the build ID", () => {
    const reordered = Object.fromEntries(
      Object.entries(identity).reverse(),
    ) as BuildIdentity;
    const payload = canonicalBuildIdentityPayload(reordered);
    expect(payload).toBe(canonicalBuildIdentityPayload(identity));
    expect(Object.keys(JSON.parse(payload) as object)).toEqual([
      "schema",
      "product",
      "version",
      "bundleId",
      "updateChannel",
      "builtAt",
      "sourceCommit",
      "sourceTreeDigest",
      "sourceDirty",
    ]);
  });
});
