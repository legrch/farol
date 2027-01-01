// Where the Linux test application lies and how a journey admits it. Importing
// this builds nothing.
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import fs from "node:fs/promises";
import { createRequire } from "node:module";
import path from "node:path";
import {
  verifyBuildEntries,
  verifyInputManifest,
} from "../../../tooling/build-contract.mjs";
import { assertBuildIdentity } from "../../../tooling/build-identity-contract.mjs";
import { qualifyGoBuild } from "../../e2e/qualified-go-build.mjs";
import { devImage, qualifyDevImage } from "../dev-image.mjs";

export const LINUX_APP = "_output/linux-app";

/**
 * The lock's substitution in what is compiled for Linux, as an esbuild plugin:
 * the macOS lock flags do not exist there.
 */
export function linuxLock(root) {
  const seam = path.join(root, "apps/desktop/host/lock/open.ts");
  return {
    name: "farol-linux-lock",
    setup(context) {
      context.onLoad({ filter: /open\.ts$/ }, ({ path: file }) =>
        file === seam
          ? {
              contents: 'export * from "./linux.ts";\n',
              loader: "ts",
              resolveDir: path.dirname(file),
            }
          : undefined,
      );
    },
  };
}

/**
 * Gives the desktop bundle `electron.cjs` for "electron", as an esbuild plugin;
 * that file alone reaches the real one.
 */
export function linuxElectron(root) {
  const shim = path.join(root, "tests/support/linux-app/electron.cjs");
  return {
    name: "farol-linux-electron",
    setup(context) {
      context.onResolve({ filter: /^electron$/ }, ({ importer }) =>
        importer === shim
          ? { path: "electron", external: true }
          : { path: shim },
      );
    },
  };
}

async function qualifyLinuxApp(buildRoot, source) {
  assert.equal(source.dirty, false, "E2E_SOURCE_NOT_EXACT");
  const bytes = await fs.readFile(path.join(buildRoot, "build-manifest.json"));
  const manifest = JSON.parse(bytes.toString("utf8"));
  assert.equal(manifest.testOnly, "linux", "E2E_LINUX_APP_REQUIRED");
  assert.equal(manifest.sourceCommit, source.commit, "E2E_BUILD_COMMIT");
  assert.equal(manifest.sourceTreeDigest, source.treeDigest, "E2E_BUILD_TREE");
  const identity = assertBuildIdentity(
    JSON.parse(
      await fs.readFile(path.join(buildRoot, "build-identity.json"), "utf8"),
    ),
  );
  assert.equal(identity.buildId, manifest.buildId, "E2E_BUILD_ID");
  await verifyInputManifest(buildRoot, manifest);
  await verifyBuildEntries(buildRoot, manifest.entrySha256, manifest.entries);
  return {
    manifest,
    identity,
    manifestSha256: createHash("sha256").update(bytes).digest("hex"),
  };
}

/**
 * The application this platform's journeys drive: the image of `task dev` on
 * macOS, the test bundle on Linux.
 */
export async function testedApp(root, source) {
  const linux = process.platform === "linux";
  const { buildRoot, executable } = linux
    ? {
        buildRoot: path.join(root, LINUX_APP),
        executable: createRequire(import.meta.url)("electron"),
      }
    : devImage(root);
  const build = await (linux ? qualifyLinuxApp : qualifyGoBuild)(
    buildRoot,
    source,
  );
  if (!linux) await qualifyDevImage(root, build.identity.buildId);
  return { buildRoot, executable, ...build };
}
