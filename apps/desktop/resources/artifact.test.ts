import fs from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import {
  desktopCoreExpectation,
  readDesktopCoreDeclaration,
} from "./artifact.ts";

const declaration = () => ({
  schema: "farol-core-artifact/1",
  build: {
    buildId: "accepted-build",
    sourceSHA: "acb131d9e7d483296d4edac262cf881cddfb91bb",
    sourceTreeDigest: "1".repeat(64),
    platform: { goos: "darwin", goarch: "arm64" },
  },
  binary: { path: "bin/farol-core", size: 128, sha256: "2".repeat(64) },
});
const build = {
  buildId: "accepted-build",
  sourceCommit: "acb131d9e7d483296d4edac262cf881cddfb91bb",
  sourceTreeDigest: "1".repeat(64),
  sourceDirty: false,
};

// The declared platform is compared with the host; pin the host.
const original = {
  platform: Object.getOwnPropertyDescriptor(process, "platform")!,
  arch: Object.getOwnPropertyDescriptor(process, "arch")!,
};
let root: string;
beforeEach(() => {
  Object.defineProperty(process, "platform", { value: "darwin" });
  Object.defineProperty(process, "arch", { value: "arm64" });
  root = fs.mkdtempSync(path.join(tmpdir(), "farol-artifact-"));
});
afterEach(() => {
  Object.defineProperty(process, "platform", original.platform);
  Object.defineProperty(process, "arch", original.arch);
  fs.rmSync(root, { recursive: true, force: true });
});

const file = () => path.join(root, "core-artifact.json");
const select = (change: object = {}) =>
  desktopCoreExpectation({
    compiledArtifact: declaration(),
    build: { ...build, ...change } as never,
  });

describe("compiled core expectation", () => {
  it("returns the compiled declaration for the exact build", () => {
    expect(select()).toEqual(declaration());
  });

  it.each([
    { sourceDirty: true },
    { buildId: "other" },
    { sourceCommit: "b".repeat(40) },
    { sourceTreeDigest: "3".repeat(64) },
  ])("refuses the build %o", (change) => {
    expect(() => select(change)).toThrow("core_host_build_mismatch");
  });

  const declared = (goos: string, goarch: string) => ({
    ...declaration(),
    build: { ...declaration().build, platform: { goos, goarch } },
  });
  const on = (platform: string, arch: string, goos: string, goarch: string) => {
    Object.defineProperty(process, "platform", { value: platform });
    Object.defineProperty(process, "arch", { value: arch });
    return () =>
      desktopCoreExpectation({
        compiledArtifact: declared(goos, goarch),
        build: build as never,
      });
  };

  it.each([
    ["darwin", "x64", "darwin", "amd64"],
    ["linux", "arm64", "linux", "arm64"],
    ["linux", "x64", "linux", "amd64"],
    ["win32", "x64", "windows", "amd64"],
  ])("matches host %s/%s with Go's %s/%s", (platform, arch, goos, goarch) => {
    expect(on(platform, arch, goos, goarch)()).toEqual(declared(goos, goarch));
  });

  it.each([
    ["freebsd", "arm64", "linux", "arm64"],
    ["linux", "ia32", "linux", "amd64"],
    ["linux", "amd64", "linux", "amd64"],
    ["windows", "x64", "windows", "amd64"],
  ])("refuses the unmapped host %s/%s", (platform, arch, goos, goarch) => {
    expect(on(platform, arch, goos, goarch)).toThrow(
      "core_host_build_mismatch",
    );
  });

  it.each(["platform", "arch"] as const)("refuses another host %s", (key) => {
    Object.defineProperty(process, key, { value: "other" });
    expect(() => select()).toThrow("core_host_build_mismatch");
  });
});

describe("declaration on disk", () => {
  const read = () => readDesktopCoreDeclaration(root, select());

  it("accepts only the declaration that was compiled in", () => {
    fs.writeFileSync(file(), JSON.stringify(declaration()));
    expect(read()).toEqual(declaration());
    const other = declaration();
    other.binary.size = 129;
    fs.writeFileSync(file(), JSON.stringify(other));
    expect(read).toThrow("core_host_artifact_mismatch");
  });

  it("refuses a hard link, an oversized file and a symlink", () => {
    fs.writeFileSync(file(), JSON.stringify(declaration()));
    fs.linkSync(file(), path.join(root, "second"));
    expect(read).toThrow("invalid_core_artifact");
    fs.rmSync(path.join(root, "second"));
    fs.writeFileSync(file(), JSON.stringify(declaration()).padEnd(8193));
    expect(read).toThrow("invalid_core_artifact");
    fs.renameSync(file(), path.join(root, "target"));
    fs.writeFileSync(path.join(root, "target"), JSON.stringify(declaration()));
    fs.symlinkSync(path.join(root, "target"), file());
    expect(read).toThrow("ELOOP");
  });
});
