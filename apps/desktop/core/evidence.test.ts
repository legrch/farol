import fs from "node:fs/promises";
import { realpathSync } from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";
import { writeSupport } from "../bridge/computer/evidence";
import { createSupportWithoutCore } from "./evidence";

vi.mock("../bridge/computer/evidence", () => ({ writeSupport: vi.fn() }));

const build = {
  schema: 1 as const,
  product: "Farol" as const,
  version: "0.1.0-preview.0",
  bundleId: "io.github.legrch.farol" as const,
  updateChannel: "local-preview-only" as const,
  builtAt: "2026-09-16T09:00:00.000Z",
  sourceCommit: "a".repeat(40),
  sourceTreeDigest: "b".repeat(64),
  sourceDirty: false,
  buildId: "c".repeat(64),
};
const declaration = {
  schema: "farol-core-artifact/1",
  build: {
    buildId: build.buildId,
    sourceSHA: build.sourceCommit,
    sourceTreeDigest: build.sourceTreeDigest,
    platform: {
      goos: process.platform,
      goarch: process.arch === "x64" ? "amd64" : process.arch,
    },
  },
  binary: { path: "farol", size: 4, sha256: "d".repeat(64) },
};

const folders: string[] = [];
afterEach(async () => {
  for (const folder of folders.splice(0))
    await fs.rm(folder, { recursive: true, force: true });
});

async function declared(value: unknown = declaration) {
  const folder = realpathSync(
    await fs.mkdtemp(path.join(os.tmpdir(), "farol-bundle-")),
  );
  folders.push(folder);
  await fs.writeFile(
    path.join(folder, "core-artifact.json"),
    JSON.stringify(value),
    { mode: 0o600 },
  );
  await fs.writeFile(path.join(folder, "farol"), "text", { mode: 0o755 });
  return folder;
}

// The run that passes the recheck is over the real binary; see
// tests/integration/support-export.test.ts.
describe("support report without a core, before it runs", () => {
  it.each([
    ["a build without a declaration", { compiledArtifact: null }],
    ["a dirty build", { build: { ...build, sourceDirty: true } }],
    ["another build", { build: { ...build, buildId: "e".repeat(64) } }],
    [
      "another declaration on disk",
      {
        compiledArtifact: {
          ...declaration,
          binary: { ...declaration.binary, size: 5 },
        },
      },
    ],
    ["resources that do not hold", { compiledResources: {} }],
    ["bytes that are not the declared program", {}],
  ])("starts nothing for %s", async (_label, change) => {
    const folder = await declared();
    const write = createSupportWithoutCore({
      compiledArtifact: declaration,
      compiledResources: null,
      build,
      artifactRoot: () => folder,
      ...change,
    });
    await expect(write({} as never)).rejects.toThrow("SUPPORT_EXPORT_FAILED");
    expect(writeSupport).not.toHaveBeenCalled();
  });
});
