import { createHash } from "node:crypto";
import { fstatSync } from "node:fs";
import fs from "node:fs/promises";
import { createBuildIdentity } from "../../tooling/build-identity-contract.mjs";
import os from "node:os";
import path from "node:path";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  treeDigest,
  TREE_DIGEST_VERSION,
} from "../../tooling/artifact-digest.mjs";
import { verifyPackageContent } from "../../tooling/verify-package-content.mjs";
import {
  captureSupervisedUpdateResources,
  captureClosedUpdateResources,
} from "../../tooling/supervised-update-resources.mjs";

// Only the full package verifier is mocked. These are disposable native-FS
// identity/adapter tests, not real package, executable, or installed evidence.
vi.mock("../../tooling/verify-package-content.mjs", () => ({
  verifyPackageContent: vi.fn(),
}));
const roots = [];
function identity({ artifact }) {
  return {
    product: artifact.product,
    bundleId: artifact.bundleId,
    version: artifact.version,
    buildVersion: artifact.buildVersion,
    buildId: artifact.buildId,
    updateChannel: artifact.updateChannel,
    sourceCommit: artifact.sourceCommit,
    sourceTreeDigest: artifact.sourceTreeDigest,
    artifactSha256: artifact.artifactSha256,
    signing: "unsigned",
    notarized: false,
  };
}
beforeEach(() => {
  vi.mocked(verifyPackageContent)
    .mockReset()
    .mockImplementation(async (options) => identity(options));
});
afterEach(async () => {
  vi.restoreAllMocks();
  for (const root of roots.splice(0))
    await fs.rm(root, { recursive: true, force: true });
});

async function fixture() {
  const root = await fs.mkdtemp(
    path.join(await fs.realpath(os.tmpdir()), "farol-supervised-resources-"),
  );
  roots.push(root);
  const parent = path.join(root, "candidate");
  await fs.mkdir(parent, { mode: 0o700 });
  const appPath = path.join(parent, "Farol.app");
  await fs.mkdir(path.join(appPath, "Contents/Resources/app"), {
    recursive: true,
    mode: 0o755,
  });
  const payload = path.join(appPath, "Contents/payload");
  await fs.writeFile(payload, "adapter fixture, not a package", {
    mode: 0o644,
  });
  await fs.writeFile(
    path.join(appPath, "Contents/Resources/app/update-package.mjs"),
    "throw new Error('CANDIDATE_MUST_NEVER_EXECUTE');\n",
    { mode: 0o644 },
  );
  const expected = {
    version: "0.2.0-owner.beta.1",
    buildVersion: "15",
    buildId: "b".repeat(64),
    sourceCommit: "c".repeat(40),
    sourceTreeDigest: "d".repeat(64),
    artifactSha256: await treeDigest(appPath),
  };
  const artifact = {
    schema: 7,
    treeDigestVersion: TREE_DIGEST_VERSION,
    product: "Farol",
    bundleId: "io.github.legrch.farol",
    ...expected,
    builtAt: "2026-10-05T00:00:00.000Z",
    sourceDirty: false,
    // A relocated manifest retains this provenance. It never selects the read path.
    artifactPath: "/private/never-read-this-provenance/Farol.app",
    electronSourceSha256: "e".repeat(64),
    runtime: { distribution: { asset: "fixture.zip", sha256: "f".repeat(64) } },
    signing: {
      kind: "unsigned",
      reason: "owner-beta-distribution",
      runtimeBytes: "unmodified-vendor-bundle",
    },
    notarized: false,
    updateChannel: "github-owner-beta",
  };
  const artifactFile = path.join(parent, "artifact.json");
  const bytes = JSON.stringify(artifact) + "\n";
  await fs.writeFile(artifactFile, bytes, { mode: 0o600 });
  return {
    root,
    parent,
    appPath,
    payload,
    artifactFile,
    expected,
    artifact,
    bytes,
  };
}
const capture = (f) =>
  captureSupervisedUpdateResources({
    appPath: f.appPath,
    artifactFile: f.artifactFile,
    expected: f.expected,
  });
async function writeArtifact(f, value) {
  await fs.writeFile(f.artifactFile, JSON.stringify(value), { mode: 0o600 });
}
async function replaceApp(f) {
  const old = path.join(f.root, "old.app");
  await fs.rename(f.appPath, old);
  await fs.cp(old, f.appPath, { recursive: true, preserveTimestamps: true });
}
function deferred() {
  let resolve;
  const promise = new Promise((done) => {
    resolve = done;
  });
  return { promise, resolve };
}

describe("supervised resources (native FS, mocked package verifier)", () => {
  it("uses the selected app and full trusted verifier, freezes claims, and revalidates read-only", async () => {
    const f = await fixture();
    // Owner-safe public-readable package output is allowed; state need not be created.
    await fs.chmod(f.parent, 0o755);
    await fs.chmod(f.artifactFile, 0o644);
    const result = await capture(f);
    expect(Object.isFrozen(result)).toBe(true);
    expect(Object.isFrozen(result.artifact)).toBe(true);
    expect(Object.isFrozen(result.artifact.runtime.distribution)).toBe(true);
    expect(Object.isFrozen(result.artifact.signing)).toBe(true);
    expect(result.app).toBe(f.appPath);
    expect(result.artifact).toEqual(f.artifact);
    expect(verifyPackageContent).toHaveBeenCalledExactlyOnceWith({
      artifact: result.artifact,
      appPath: f.appPath,
      expectedVersion: f.expected.version,
      expectedBuildVersion: f.expected.buildVersion,
      expectedChannel: "github-owner-beta",
      onVerifiedGoCore: expect.any(Function),
    });
    f.expected.buildId = "0".repeat(64);
    expect(await result.verify()).toBe(true);
    expect(verifyPackageContent).toHaveBeenCalledTimes(2);
    expect(await fs.readFile(f.artifactFile, "utf8")).toBe(f.bytes);
    expect((await fs.readdir(f.parent)).sort()).toEqual([
      "Farol.app",
      "artifact.json",
    ]);
  });

  it("retains the digest of the exact verified metadata bytes", async () => {
    const f = await fixture();
    const noncanonical = JSON.stringify(f.artifact, null, 2) + "\n";
    await fs.writeFile(f.artifactFile, noncanonical);
    const result = await capture(f);
    const digest = createHash("sha256").update(noncanonical).digest("hex");
    expect(result.metadataSha256).toBe(digest);
    expect(digest).not.toBe(createHash("sha256").update(f.bytes).digest("hex"));
    expect(await result.verify()).toBe(true);
    await fs.rename(f.artifactFile, path.join(f.root, "original.json"));
    await fs.writeFile(f.artifactFile, f.bytes, { mode: 0o600 });
    expect(await result.verify()).toBe(false);
    expect(result.metadataSha256).toBe(digest);
  });

  it("accepts the exact 64 KiB read bound without changing artifact bytes", async () => {
    const f = await fixture();
    const bytes = f.bytes.padEnd(65536, " ");
    await fs.writeFile(f.artifactFile, bytes);
    const result = await capture(f);
    expect(await result.verify()).toBe(true);
    expect(await fs.readFile(f.artifactFile, "utf8")).toBe(bytes);
  });

  it("allows unrelated sibling activity while retaining canonical parent identities", async () => {
    const f = await fixture();
    const result = await capture(f);
    await fs.mkdir(path.join(f.parent, "sibling"), { mode: 0o700 });
    await fs.writeFile(path.join(f.parent, "sibling/receipt.json"), "{}", {
      mode: 0o600,
    });
    expect(await result.verify()).toBe(true);
  });

  it.each([
    "relative-app",
    "relative-artifact",
    "dot-segment",
    "trailing-slash",
    "nul",
    "wrong-app-name",
  ])("refuses %s before invoking package verification", async (kind) => {
    const f = await fixture();
    if (kind === "relative-app") f.appPath = "Farol.app";
    if (kind === "relative-artifact") f.artifactFile = "artifact.json";
    if (kind === "dot-segment") f.appPath = f.parent + "/./Farol.app";
    if (kind === "trailing-slash") f.appPath += "/";
    if (kind === "nul") f.artifactFile += "\0";
    if (kind === "wrong-app-name") f.appPath = path.join(f.parent, "Other.app");
    await expect(capture(f)).rejects.toThrow("PATH_INVALID");
    expect(verifyPackageContent).not.toHaveBeenCalled();
  });

  it.each([
    "parent-symlink",
    "artifact-symlink",
    "app-symlink",
    "artifact-hardlink",
    "artifact-directory",
    "shared-parent",
    "shared-artifact",
    "shared-app",
  ])("refuses native %s paths before invoking the verifier", async (kind) => {
    const f = await fixture();
    if (kind === "parent-symlink") {
      await fs.rename(f.parent, f.parent + ".original");
      await fs.symlink(f.parent + ".original", f.parent);
    }
    if (kind === "artifact-symlink") {
      await fs.rename(f.artifactFile, f.artifactFile + ".original");
      await fs.symlink(f.artifactFile + ".original", f.artifactFile);
    }
    if (kind === "app-symlink") {
      await fs.rename(f.appPath, path.join(f.root, "original.app"));
      await fs.symlink(path.join(f.root, "original.app"), f.appPath);
    }
    if (kind === "artifact-hardlink")
      await fs.link(f.artifactFile, path.join(f.root, "alias.json"));
    if (kind === "artifact-directory") {
      await fs.unlink(f.artifactFile);
      await fs.mkdir(f.artifactFile);
    }
    if (kind === "shared-parent") await fs.chmod(f.parent, 0o777);
    if (kind === "shared-artifact") await fs.chmod(f.artifactFile, 0o666);
    if (kind === "shared-app") await fs.chmod(f.appPath, 0o777);
    await expect(capture(f)).rejects.toThrow(/SUPERVISED_RESOURCES_/u);
    expect(verifyPackageContent).not.toHaveBeenCalled();
  });

  it.each([
    "empty",
    "oversized",
    "invalid-json",
    "invalid-utf8",
    "utf8-bom",
    "array",
  ])("refuses %s artifact bytes before invoking the verifier", async (kind) => {
    const f = await fixture();
    const bytes = {
      empty: "",
      oversized: " ".repeat(65537),
      "invalid-json": "{",
      "invalid-utf8": Buffer.from([0xff]),
      "utf8-bom": Buffer.concat([
        Buffer.from([0xef, 0xbb, 0xbf]),
        Buffer.from(f.bytes),
      ]),
      array: "[]",
    }[kind];
    await fs.writeFile(f.artifactFile, bytes);
    await expect(capture(f)).rejects.toThrow();
    expect(verifyPackageContent).not.toHaveBeenCalled();
  });

  it.each([
    "version",
    "buildVersion",
    "buildId",
    "sourceCommit",
    "sourceTreeDigest",
    "artifactSha256",
    "sourceDirty",
    "schema",
    "updateChannel",
  ])("requires exact accepted %s claims", async (claim) => {
    const f = await fixture();
    const changes = {
      version: "0.2.0-owner.beta.2",
      buildVersion: "16",
      buildId: "0".repeat(64),
      sourceCommit: "0".repeat(40),
      sourceTreeDigest: "0".repeat(64),
      artifactSha256: "0".repeat(64),
      sourceDirty: true,
      schema: 6,
      updateChannel: "github-stable",
    };
    await writeArtifact(f, { ...f.artifact, [claim]: changes[claim] });
    await expect(capture(f)).rejects.toThrow("ARTIFACT_CLAIMS");
    expect(verifyPackageContent).not.toHaveBeenCalled();
  });

  it.each([
    "noncanonical-version",
    "numeric-build",
    "invalid-sha",
    "extra-claim",
  ])("refuses %s expectations", async (kind) => {
    const f = await fixture();
    if (kind === "noncanonical-version")
      f.expected.version = "00.2.0-owner.beta.1";
    if (kind === "numeric-build") f.expected.buildVersion = 15;
    if (kind === "invalid-sha") f.expected.sourceCommit = "unknown";
    if (kind === "extra-claim") f.expected.channel = "stable";
    await expect(capture(f)).rejects.toThrow("EXPECTED_INVALID");
    expect(verifyPackageContent).not.toHaveBeenCalled();
  });

  it.each(["throws", "wrong-identity"])(
    "rejects a verifier that %s",
    async (kind) => {
      const f = await fixture();
      vi.mocked(verifyPackageContent).mockImplementationOnce(
        async (options) => {
          if (kind === "throws") throw new Error("fixture package refusal");
          return { ...identity(options), sourceTreeDigest: "0".repeat(64) };
        },
      );
      await expect(capture(f)).rejects.toThrow(
        kind === "throws" ? "fixture package refusal" : "PACKAGE_IDENTITY",
      );
    },
  );

  it.each([
    "app-root",
    "artifact-inode",
    "parent-root",
    "app-content",
    "artifact-bytes",
    "parent-mode",
  ])("sticks to refusal after native %s changes", async (kind) => {
    const f = await fixture();
    const result = await capture(f);
    if (kind === "app-root") await replaceApp(f);
    if (kind === "artifact-inode") {
      await fs.rename(f.artifactFile, path.join(f.root, "original.json"));
      await fs.writeFile(f.artifactFile, f.bytes, { mode: 0o600 });
    }
    if (kind === "parent-root") {
      const retained = path.join(f.root, "retained");
      await fs.rename(f.parent, retained);
      await fs.mkdir(f.parent, { mode: 0o700 });
      await fs.rename(path.join(retained, "Farol.app"), f.appPath);
      await fs.rename(path.join(retained, "artifact.json"), f.artifactFile);
    }
    if (kind === "app-content")
      await fs.writeFile(f.payload, "different content");
    if (kind === "artifact-bytes") await fs.appendFile(f.artifactFile, " ");
    if (kind === "parent-mode") await fs.chmod(f.parent, 0o777);
    expect(await result.verify()).toBe(false);
    const calls = vi.mocked(verifyPackageContent).mock.calls.length;
    if (kind === "parent-mode") await fs.chmod(f.parent, 0o700);
    if (kind === "app-content")
      await fs.writeFile(f.payload, "adapter fixture, not a package");
    if (kind === "artifact-bytes") await fs.writeFile(f.artifactFile, f.bytes);
    expect(await result.verify()).toBe(false);
    expect(verifyPackageContent).toHaveBeenCalledTimes(calls);
  });

  it.each(["app-root", "app-content", "artifact-bytes", "parent-root"])(
    "detects %s mutation during the full verifier before publishing",
    async (kind) => {
      const f = await fixture();
      vi.mocked(verifyPackageContent).mockImplementationOnce(
        async (options) => {
          if (kind === "app-root") await replaceApp(f);
          if (kind === "app-content")
            await fs.writeFile(f.payload, "changed during verification");
          if (kind === "artifact-bytes")
            await fs.appendFile(f.artifactFile, " ");
          if (kind === "parent-root") {
            const retained = path.join(f.root, "retained");
            await fs.rename(f.parent, retained);
            await fs.mkdir(f.parent, { mode: 0o700 });
            await fs.rename(path.join(retained, "Farol.app"), f.appPath);
            await fs.rename(
              path.join(retained, "artifact.json"),
              f.artifactFile,
            );
          }
          return identity(options);
        },
      );
      await expect(capture(f)).rejects.toThrow(/SUPERVISED_RESOURCES_/u);
    },
  );

  it("exposes the Go declaration the verifier checked, never a later read of the package", async () => {
    const f = await fixture();
    const verified = {
      core: { schema: "farol-core-artifact/1", fixture: "verified" },
      identity: { buildId: f.expected.buildId },
    };
    vi.mocked(verifyPackageContent).mockImplementation(async (options) => {
      options.onVerifiedGoCore({
        core: structuredClone(verified.core),
        identity: structuredClone(verified.identity),
      });
      return identity(options);
    });
    const result = await capture(f);
    expect(result.goCore).toEqual(verified);
    expect(Object.isFrozen(result.goCore.core)).toBe(true);
    expect(await result.verify()).toBe(true);
    // A substituted declaration on disk is never adopted: the captured value
    // stays, and the content fence refuses the changed package.
    await fs.writeFile(
      path.join(f.appPath, "Contents/Resources/app/build-manifest.json"),
      JSON.stringify({ schema: 4, core: { fixture: "substituted" } }),
    );
    expect(await result.verify()).toBe(false);
    expect(result.goCore).toEqual(verified);
  });

  it("refuses a later observation whose verified declaration differs", async () => {
    const f = await fixture();
    let core = { fixture: "first" };
    vi.mocked(verifyPackageContent).mockImplementation(async (options) => {
      options.onVerifiedGoCore({ core, identity: { fixture: true } });
      return identity(options);
    });
    const result = await capture(f);
    core = { fixture: "second" };
    expect(await result.verify()).toBe(false);
    expect(result.goCore.core).toEqual({ fixture: "first" });
  });

  it("reports no declaration for a package without a compiled core", async () => {
    const result = await capture(await fixture());
    expect(result.goCore).toBeNull();
  });

  it("shares a concurrent verification and never upgrades a failed observation", async () => {
    const f = await fixture();
    const result = await capture(f);
    const entered = deferred();
    const release = deferred();
    vi.mocked(verifyPackageContent).mockImplementationOnce(async () => {
      entered.resolve();
      await release.promise;
      throw new Error("fixture lost verification");
    });
    const first = result.verify();
    await entered.promise;
    const second = result.verify();
    try {
      expect(second).toBe(first);
    } finally {
      release.resolve();
    }
    expect(await first).toBe(false);
    expect(await second).toBe(false);
    expect(await result.verify()).toBe(false);
    expect(verifyPackageContent).toHaveBeenCalledTimes(2);
  });
});

it("binds an ordinary stable version to the stable channel", async () => {
  const f = await fixture();
  f.expected.version = "0.2.1";
  f.artifact.version = "0.2.1";
  f.artifact.updateChannel = "github-stable";
  f.artifact.signing.reason = "stable-distribution";
  await writeArtifact(f, f.artifact);
  const result = await capture(f);
  expect(await result.verify()).toBe(true);
  expect(verifyPackageContent).toHaveBeenLastCalledWith(
    expect.objectContaining({
      expectedChannel: "github-stable",
      expectedVersion: "0.2.1",
    }),
  );
});
it("refuses a stable version bound to an owner-beta artifact", async () => {
  const f = await fixture();
  f.expected.version = "0.2.1";
  f.artifact.version = "0.2.1";
  await writeArtifact(f, f.artifact);
  await expect(capture(f)).rejects.toThrow("ARTIFACT_CLAIMS");
  expect(verifyPackageContent).not.toHaveBeenCalled();
});

async function closedPackage() {
  const f = await fixture();
  const build = createBuildIdentity({
    ...f.expected,
    builtAt: f.artifact.builtAt,
    updateChannel: f.artifact.updateChannel,
    sourceDirty: false,
  });
  f.expected.buildId = f.artifact.buildId = build.buildId;
  f.bytes = JSON.stringify(f.artifact, null, 2) + "\n";
  await fs.writeFile(f.artifactFile, f.bytes);
  const core = {
    schema: "farol-core-artifact/1",
    build: {
      buildId: build.buildId,
      sourceSHA: build.sourceCommit,
      sourceTreeDigest: build.sourceTreeDigest,
      platform: { goos: "darwin", goarch: "arm64" },
    },
    binary: { path: "farol-backend", size: 123, sha256: "8".repeat(64) },
  };
  vi.mocked(verifyPackageContent).mockImplementation(async (options) => {
    options.onVerifiedGoCore({ core, identity: build });
    return identity(options);
  });
  return { f, build, core, resources: await capture(f) };
}

function updateRequest(f) {
  return {
    expectedSource: {
      version: "0.1.0-owner.beta.1",
      buildId: "a".repeat(64),
      digest: "e".repeat(64),
    },
    archivePath: path.join(f.root, "candidate.zip"),
    manifest: {
      schema: "farol.github-release/1",
      repository: "legrch/farol",
      channel: "owner-beta",
      product: "Farol",
      bundleId: "io.github.legrch.farol",
      ...f.expected,
      archiveSha256: "f".repeat(64),
      archiveName: "Farol-" + f.expected.version + "-darwin-arm64.zip",
      archiveSize: 123,
      platform: "darwin",
      arch: "arm64",
      signing: "unsigned",
      notarized: false,
      sourceDirty: false,
    },
    privateDirectory: path.join(f.root, "private"),
    recoveryParent: path.join(f.root, "recovery"),
  };
}

describe("closed update transport (mocked verifier, no process launch)", () => {
  const profileMarkerSha256 = "0123456789abcdef".repeat(4);

  it("snapshots one frame before awaiting verification and lends the original descriptors", async () => {
    const { f, resources, build, core } = await closedPackage();
    const request = updateRequest(f);
    const expected = structuredClone(request);
    const id = (s) => ({ device: String(s.dev), inode: String(s.ino) });
    const app = await fs.lstat(f.appPath, { bigint: true });
    const metadata = await fs.lstat(f.artifactFile, { bigint: true });
    const use = vi.fn(async (item) => {
      expect(Object.isFrozen(item)).toBe(true);
      expect(item.goCoreBuild).toEqual(build);
      expect(item.goCoreArtifact).toEqual(core);
      expect(id(fstatSync(item.applicationFD, { bigint: true }))).toEqual(
        id(app),
      );
      expect(id(fstatSync(item.metadataFD, { bigint: true }))).toEqual(
        id(metadata),
      );
      expect(typeof item.frame).toBe("string");
      const frame = JSON.parse(item.frame);
      expect(frame.recoveryId).toMatch(/^[a-f0-9]{32}$/u);
      expect(item.recoveryRoot).toBe(
        path.join(
          expected.recoveryParent,
          `farol-closed-pair-${frame.recoveryId}`,
        ),
      );
      expect(frame).toEqual({
        schema: "farol.closed-update/1",
        profileMarkerSha256,
        recoveryId: frame.recoveryId,
        selection: {
          schema: "farol.closed-package/1",
          appPath: f.appPath,
          appIdentity: id(app),
          artifactFile: f.artifactFile,
          artifactIdentity: id(metadata),
          metadataSha256: resources.metadataSha256,
          expected: f.expected,
        },
        ...expected,
      });
      return "complete";
    });
    const pending = resources.withClosedUpdate(
      request,
      profileMarkerSha256,
      use,
    );
    expect(request).toEqual(expected);
    request.recoveryParent = "/changed";
    request.expectedSource.digest = "0".repeat(64);
    request.manifest.version = "different";
    request.archivePath = "/different";
    request.replaceReady = true;
    await expect(resources.withClosedPackage(use)).rejects.toThrow(
      "SELECTION_SPENT",
    );
    await expect(pending).resolves.toBe("complete");
    await expect(
      resources.withClosedUpdate(expected, profileMarkerSha256, use),
    ).rejects.toThrow("SELECTION_SPENT");
    expect(use).toHaveBeenCalledTimes(1);
    expect(verifyPackageContent).toHaveBeenCalledTimes(3);
    expect(resources).not.toHaveProperty("recoveryRoot");
    expect(resources).not.toHaveProperty("recoveryId");
  });

  it("keeps the lost attempt's private locator distinct from an earlier pair", async () => {
    const { f, resources } = await closedPackage();
    const request = updateRequest(f);
    const previous = await capture(f);
    let priorRoot;
    await previous.withClosedUpdate(request, profileMarkerSha256, (item) => {
      priorRoot = item.recoveryRoot;
    });
    let locator;
    const launch = vi.fn((item) => {
      locator = item.recoveryRoot;
      throw new Error("lost reply");
    });
    await expect(
      resources.withClosedUpdate(request, profileMarkerSha256, launch),
    ).rejects.toThrow(/^SUPERVISED_RESOURCES_SELECTION_UNKNOWN$/u);
    expect(locator).toBe(
      path.join(
        request.recoveryParent,
        `farol-closed-pair-${JSON.parse(launch.mock.calls[0][0].frame).recoveryId}`,
      ),
    );
    expect(locator).not.toBe(priorRoot);
    await expect(
      resources.withClosedUpdate(request, profileMarkerSha256, launch),
    ).rejects.toThrow("SELECTION_SPENT");
    expect(launch).toHaveBeenCalledTimes(1);
  });

  it.each([
    ["missing", undefined],
    ["short", "a".repeat(63)],
    ["long", "a".repeat(65)],
    ["uppercase", "A".repeat(64)],
    ["non-hex", "g".repeat(64)],
    ["boxed", Object(profileMarkerSha256)],
  ])(
    "rejects a %s profile marker before lending descriptors",
    async (_, marker) => {
      const { f, resources } = await closedPackage();
      const use = vi.fn();
      await expect(
        resources.withClosedUpdate(updateRequest(f), marker, use),
      ).rejects.toThrow("REQUEST_INVALID");
      await expect(resources.withClosedPackage(use)).rejects.toThrow(
        "SELECTION_SPENT",
      );
      expect(use).not.toHaveBeenCalled();
      expect(verifyPackageContent).toHaveBeenCalledTimes(1);
    },
  );

  it.each([
    ["profile marker override", { profileMarkerSha256: "a".repeat(64) }],
    ["replaceReady", { replaceReady: {} }],
    ["selection", { selection: {} }],
    ["recoveryId", { recoveryId: "a".repeat(32) }],
    ["recoveryRoot", { recoveryRoot: "/previous" }],
    ["symbol", { [Symbol("extra")]: true }],
    ["missing path", { archivePath: undefined }],
    ["noncanonical archive", { archivePath: "/archive/../other" }],
    ["relative private directory", { privateDirectory: "private" }],
    ["NUL in recovery parent", { recoveryParent: "/recovery\0" }],
    ["array", { manifest: [] }],
    ["stringified manifest", { manifest: "{}" }],
    ["non-finite number", { manifest: { archiveSize: Infinity } }],
    ["serialization hook", { manifest: { toJSON: () => ({}) } }],
    ["oversized UTF-8 frame", { manifest: { version: "é".repeat(32768) } }],
  ])(
    "spends the loan without calling the launcher for %s",
    async (_, fields) => {
      const { f, resources } = await closedPackage();
      const request = { ...updateRequest(f), ...fields };
      const use = vi.fn();
      await expect(
        resources.withClosedUpdate(request, profileMarkerSha256, use),
      ).rejects.toThrow(/SUPERVISED_RESOURCES_(REQUEST|PATH)/u);
      await expect(resources.withClosedPackage(use)).rejects.toThrow(
        "SELECTION_SPENT",
      );
      expect(use).not.toHaveBeenCalled();
      expect(verifyPackageContent).toHaveBeenCalledTimes(1);
    },
  );

  it("refuses hidden fields, malformed source records and accessors without evaluating them", async () => {
    const { f, resources } = await closedPackage();
    const request = updateRequest(f);
    const get = vi.fn();
    const use = vi.fn();
    const hidden = Object.defineProperty({ ...request }, "launch", {
      value: true,
    });
    const extra = { ...request.expectedSource, extra: true };
    const numeric = { ...request.expectedSource, version: 2 };
    const accessor = Object.defineProperty({ ...request.manifest }, "version", {
      get,
    });
    for (const invalid of [
      hidden,
      { ...request, expectedSource: extra },
      { ...request, expectedSource: numeric },
      { ...request, manifest: accessor },
    ]) {
      const observation = await capture(f);
      await expect(
        observation.withClosedUpdate(invalid, profileMarkerSha256, use),
      ).rejects.toThrow("REQUEST_INVALID");
    }
    expect(get).not.toHaveBeenCalled();
    expect(use).not.toHaveBeenCalled();
    await resources.withClosedPackage(use);
    await expect(
      resources.withClosedUpdate(request, profileMarkerSha256, use),
    ).rejects.toThrow("SELECTION_SPENT");
    expect(use).toHaveBeenCalledTimes(1);
  });

  it("preserves refusal before entry and unknown after a lost response", async () => {
    const { f, resources } = await closedPackage();
    const stale = await capture(f);
    const use = vi.fn(() => {
      throw new Error("lost reply");
    });
    const request = updateRequest(f);
    await expect(
      resources.withClosedUpdate(request, profileMarkerSha256, use),
    ).rejects.toThrow("SELECTION_UNKNOWN");
    await expect(
      resources.withClosedUpdate(request, profileMarkerSha256, use),
    ).rejects.toThrow("SELECTION_SPENT");
    await fs.appendFile(f.artifactFile, " ");
    await expect(
      stale.withClosedUpdate(request, profileMarkerSha256, use),
    ).rejects.toThrow("ARTIFACT_CHANGED");
    expect(use).toHaveBeenCalledTimes(1);
  });
});

describe("one closed package loan (mocked verifier, no process launch)", () => {
  it("uses only the verifier's original declaration, claims, paths and borrowed identities", async () => {
    const { f, build, core, resources } = await closedPackage();
    const expected = { ...f.expected };
    f.expected.buildId = "0".repeat(64);
    const original = [
      await fs.lstat(f.appPath, { bigint: true }),
      await fs.lstat(f.artifactFile, { bigint: true }),
    ];
    const id = (s) => ({ device: String(s.dev), inode: String(s.ino) });
    let calls = 0;
    const use = async (item) => {
      calls++;
      expect(Object.isFrozen(item)).toBe(true);
      expect(item).not.toHaveProperty("recoveryRoot");
      expect(item).not.toHaveProperty("frame");
      expect(item.goCoreBuild).toEqual(build);
      expect(item.goCoreArtifact).toEqual(core);
      expect(JSON.parse(item.selection)).toEqual({
        schema: "farol.closed-package/1",
        appPath: f.appPath,
        appIdentity: id(original[0]),
        artifactFile: f.artifactFile,
        artifactIdentity: id(original[1]),
        metadataSha256: createHash("sha256").update(f.bytes).digest("hex"),
        expected,
      });
      expect(id(fstatSync(item.applicationFD, { bigint: true }))).toEqual(
        id(original[0]),
      );
      expect(id(fstatSync(item.metadataFD, { bigint: true }))).toEqual(
        id(original[1]),
      );
      await expect(resources.withClosedPackage(use)).rejects.toThrow(
        "SELECTION_SPENT",
      );
      return "complete";
    };
    await expect(resources.withClosedPackage(use)).resolves.toBe("complete");
    await expect(resources.withClosedPackage(use)).rejects.toThrow(
      "SELECTION_SPENT",
    );
    expect(calls).toBe(1);
    expect(verifyPackageContent).toHaveBeenCalledTimes(3);
  });

  it.each(["app", "artifact", "core", "throw"])(
    "never reports success or lends twice after %s changes during use",
    async (fault) => {
      const { f, core, resources } = await closedPackage();
      const use = vi.fn(async () => {
        if (fault === "app") await replaceApp(f);
        if (fault === "artifact") {
          await fs.rename(f.artifactFile, f.artifactFile + ".old");
          await fs.writeFile(f.artifactFile, f.bytes, { mode: 0o600 });
        }
        if (fault === "core") core.binary.size++;
        if (fault === "throw") throw new Error("lost reply");
        return "complete";
      });
      await expect(resources.withClosedPackage(use)).rejects.toThrow(
        "SELECTION_UNKNOWN",
      );
      await expect(resources.withClosedPackage(use)).rejects.toThrow(
        "SELECTION_SPENT",
      );
      expect(use).toHaveBeenCalledTimes(1);
      expect(await resources.verify()).toBe(false);
    },
  );

  it.each(["no core", "stale", "swapped", "concurrent"])(
    "refuses %s before handing off descriptors",
    async (fault) => {
      const { f, resources } =
        fault === "no core"
          ? await fixture().then(async (f) => ({
              f,
              resources: await capture(f),
            }))
          : await closedPackage();
      let pending;
      if (fault === "swapped") await replaceApp(f);
      if (fault === "stale") await fs.writeFile(f.artifactFile, f.bytes + " ");
      if (fault === "concurrent") pending = resources.verify();
      const use = vi.fn();
      await expect(resources.withClosedPackage(use)).rejects.toThrow();
      if (pending) await pending;
      await expect(resources.withClosedPackage(use)).rejects.toThrow(
        "SELECTION_SPENT",
      );
      expect(use).not.toHaveBeenCalled();
    },
  );
});

it("does not discard replacement intent or evaluate accessors at closed selection", async () => {
  const { appPath, artifactFile, expected } = await fixture();
  const selected = { appPath, artifactFile, expected };
  const getter = vi.fn(() => appPath);
  for (const input of [
    { ...selected, replaceReady: { buildId: expected.buildId } },
    { ...selected, executable: "/ignored" },
    Object.defineProperty({ ...selected }, "appPath", { get: getter }),
    {
      ...selected,
      expected: Object.defineProperty({ ...expected }, "version", {
        get: getter,
      }),
    },
  ]) {
    await expect(captureClosedUpdateResources(input)).rejects.toThrow(
      "REQUEST_INVALID",
    );
  }
  expect(getter).not.toHaveBeenCalled();
  expect(verifyPackageContent).not.toHaveBeenCalled();
  const captured = await captureClosedUpdateResources(selected);
  expect(captured.app).toBe(appPath);
});
