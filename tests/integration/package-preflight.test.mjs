import { spawnSync } from "node:child_process";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { expect, it } from "vitest";
import { BUILD_ENTRIES } from "../../tooling/build-contract.mjs";
import { createBuildIdentity } from "../../tooling/build-identity-contract.mjs";

const tooling = path.resolve(import.meta.dirname, "../../tooling");

// Actual CLI and production imports; metadata-only fixture, no build, native
// executable, vendor runtime or live package acceptance.
it("preserves the retained package on missing core or nested update inputs", async () => {
  const root = await fs.realpath(
    await fs.mkdtemp(path.join(os.tmpdir(), "farol-package-preflight-")),
  );
  try {
    const fixtureTooling = path.join(root, "tooling");
    const builtRoot = path.join(root, "_output/build/app");
    const packageRoot = path.join(root, "_output/package");
    await fs.mkdir(path.join(fixtureTooling, "sparkle"), { recursive: true });
    await fs.mkdir(builtRoot, { recursive: true });
    await fs.mkdir(packageRoot, { recursive: true });
    // Complete static .mjs import closure for package.mjs, copied unchanged.
    for (const name of [
      "package.mjs",
      "package-file-modes.mjs",
      "package-platform.mjs",
      "sparkle-package.mjs",
      "sparkle/source.json",
      "signing-tree.mjs",
      "signing-policy.mjs",
      "last-unsigned-release.json",
      "go-core-artifact.mjs",
      "native-launcher.mjs",
      "native-toolchain.mjs",
      "native-toolchain.json",
      "release-identity.mjs",
      "artifact-digest.mjs",
      "build-contract.mjs",
      "build-identity-contract.mjs",
      "brand-contract.mjs",
      "font-contract.mjs",
      "runtime-contract.mjs",
      "source-identity.mjs",
      "source-git-blobs.mjs",
      "package-layout.mjs",
      "tunnel-client-artifact.mjs",
      "tunnel-notice.mjs",
    ])
      await fs.copyFile(
        path.join(tooling, name),
        path.join(fixtureTooling, name),
      );

    const desktop = path.join(root, "apps/desktop");
    await fs.mkdir(path.join(desktop, "computer/connector/command"), {
      recursive: true,
    });
    await fs.copyFile(
      path.join(
        tooling,
        "../apps/desktop/computer/connector/command/client.ts",
      ),
      path.join(desktop, "computer/connector/command/client.ts"),
    );
    const notices = path.join(root, "resources/native/go");
    await fs.mkdir(notices, { recursive: true });
    for (const name of [
      "TUNNEL_CLIENT_NOTICES.txt",
      "TUNNEL_CLIENT_ATTRIBUTION.json",
    ])
      await fs.copyFile(
        path.join(tooling, "../resources/native/go", name),
        path.join(notices, name),
      );

    const document = {
      type: "module",
      version: "0.2.0-owner.beta.3",
      farolRelease: {
        buildVersion: "17",
        updateChannel: "github-owner-beta",
      },
    };
    const identity = createBuildIdentity({
      version: document.version,
      ...document.farolRelease,
      builtAt: "2026-10-07T12:00:00.000Z",
      sourceCommit: "a".repeat(40),
      sourceTreeDigest: "b".repeat(64),
      sourceDirty: false,
    });
    const manifest = {
      schema: 3,
      product: identity.product,
      bundleId: identity.bundleId,
      version: identity.version,
      buildId: identity.buildId,
      builtAt: identity.builtAt,
      sourceMode: "head-exact",
      sourceCommit: identity.sourceCommit,
      sourceTreeDigest: identity.sourceTreeDigest,
      dirty: false,
      inputExact: true,
      inputLedgerSha256: "c".repeat(64),
      sourceInputCount: 1,
      dependencyInputCount: 1,
      entries: BUILD_ENTRIES,
      entrySha256: Object.fromEntries(
        BUILD_ENTRIES.map((entry) => [entry, "d".repeat(64)]),
      ),
    };
    await fs.writeFile(
      path.join(root, "package.json"),
      JSON.stringify(document),
    );
    await fs.writeFile(
      path.join(builtRoot, "build-manifest.json"),
      JSON.stringify(manifest),
    );
    const sentinel = Buffer.from("retained package evidence\0\xff", "latin1");
    const sentinelPath = path.join(packageRoot, "sentinel");
    await fs.writeFile(sentinelPath, sentinel);
    const before = await fs.lstat(packageRoot, { bigint: true });

    const result = spawnSync(
      process.execPath,
      [path.join(fixtureTooling, "package.mjs")],
      {
        cwd: root,
        env: { PATH: "/usr/bin:/bin", TMPDIR: os.tmpdir() },
        encoding: "utf8",
        timeout: 5000,
        killSignal: "SIGKILL",
      },
    );
    expect(result.error).toBeUndefined();
    expect(result.signal).toBeNull();
    expect(result.status).toBe(1);
    expect(result.stderr).toContain("PACKAGE_GO_CORE_REQUIRED");
    expect(await fs.readdir(packageRoot, { recursive: true })).toEqual([
      "sentinel",
    ]);
    expect(await fs.readFile(sentinelPath)).toEqual(sentinel);
    const after = await fs.lstat(packageRoot, { bigint: true });
    for (const key of ["dev", "ino", "mtimeNs", "ctimeNs"])
      expect(after[key], key).toBe(before[key]);
    const alias = path.join(root, "alias");
    await fs.symlink(packageRoot, alias);
    for (const location of ["config", "framework"]) {
      const retainedInput = path.join(packageRoot, "sparkle.json");
      await fs.writeFile(retainedInput, "retained framework receipt");
      const file = path.join(
        location === "config" ? alias : root,
        "updates.json",
      );
      const config = JSON.stringify({
        feedUrl: "https://example.test/updates.xml",
        publicEdKey: Buffer.alloc(32, 1).toString("base64"),
        framework: location === "framework" ? alias : root,
      });
      await fs.writeFile(file, config);
      const refused = spawnSync(
        process.execPath,
        [
          path.join(fixtureTooling, "package.mjs"),
          "--launcher=native",
          "--updates=" + file,
        ],
        { cwd: root, encoding: "utf8", timeout: 5000 },
      );
      expect(refused.status).toBe(1);
      expect(refused.stderr).toContain("UPDATES_INPUT_IN_OUTPUT");
      expect(await fs.readFile(file, "utf8")).toBe(config);
      expect(await fs.readFile(sentinelPath)).toEqual(sentinel);
      expect(await fs.readFile(retainedInput, "utf8")).toBe(
        "retained framework receipt",
      );
      await fs.unlink(file);
    }
  } finally {
    await fs.rm(root, { recursive: true, force: true });
  }
});

it("refuses a changed tunnel notice before touching a retained package", async () => {
  const root = await fs.realpath(
    await fs.mkdtemp(path.join(os.tmpdir(), "farol-notice-preflight-")),
  );
  try {
    const noticeRoot = path.join(root, "resources/native/go");
    const packageRoot = path.join(root, "_output/package");
    await fs.mkdir(noticeRoot, { recursive: true });
    await fs.mkdir(packageRoot, { recursive: true });
    await fs.copyFile(
      path.join(
        tooling,
        "../resources/native/go/TUNNEL_CLIENT_ATTRIBUTION.json",
      ),
      path.join(noticeRoot, "TUNNEL_CLIENT_ATTRIBUTION.json"),
    );
    await fs.writeFile(
      path.join(noticeRoot, "TUNNEL_CLIENT_NOTICES.txt"),
      "changed notice",
    );
    const sentinel = Buffer.from("retained package evidence\0\xff", "latin1");
    await fs.writeFile(path.join(packageRoot, "sentinel"), sentinel);
    const before = await fs.lstat(packageRoot, { bigint: true });
    const result = spawnSync(
      process.execPath,
      [path.join(tooling, "package.mjs")],
      {
        cwd: root,
        env: { PATH: "/usr/bin:/bin", TMPDIR: os.tmpdir() },
        encoding: "utf8",
        timeout: 5000,
      },
    );
    expect(result.error).toBeUndefined();
    expect(result.status).toBe(1);
    expect(result.stderr).toContain("PACKAGE_TUNNEL_NOTICE_MISMATCH");
    expect(await fs.readdir(packageRoot)).toEqual(["sentinel"]);
    expect(await fs.readFile(path.join(packageRoot, "sentinel"))).toEqual(
      sentinel,
    );
    const after = await fs.lstat(packageRoot, { bigint: true });
    for (const key of ["dev", "ino", "mtimeNs", "ctimeNs"])
      expect(after[key], key).toBe(before[key]);
  } finally {
    await fs.rm(root, { recursive: true, force: true });
  }
});
