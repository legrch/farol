import { GO_CORE_ENTRIES, verifyGoCoreArtifact } from "./go-core-artifact.mjs";
import { execFileSync } from "node:child_process";
import fs from "node:fs/promises";
import path from "node:path";
import { releaseBuildFields, requiresGoCore } from "./release-identity.mjs";
import { TREE_DIGEST_VERSION, treeDigest } from "./artifact-digest.mjs";
import { BUILD_ENTRIES, verifyBuildEntries } from "./build-contract.mjs";
import { assertBuildIdentity } from "./build-identity-contract.mjs";
import { GEIST_RESOURCES, GEIST_VERSION } from "./font-contract.mjs";
import {
  ELECTRON_RUNTIME,
  assertRuntimeObservation,
  observeElectronRuntime,
  runtimeClosure,
} from "./runtime-contract.mjs";
import { sourceIdentity } from "./source-identity.mjs";
import { verifyBundledTunnelClient } from "./tunnel-client-artifact.mjs";
import { validateTunnelNotice } from "./tunnel-notice.mjs";
import { readUpdates, embedUpdates, notice } from "./sparkle-package.mjs";
import { packageInfoPlist } from "./package-platform.mjs";
import {
  SCRIPT_LAUNCHER,
  launcherChoice,
  packagedManifest,
  readLauncher,
} from "./native-launcher.mjs";
import { normalizePackagedFileModes } from "./package-file-modes.mjs";
import {
  PACKAGE_SCHEMA,
  GO_PACKAGE_SCHEMA,
  PRODUCT_APP_NAME,
} from "./package-layout.mjs";

const root = process.cwd();
const builtRoot = path.join(root, "_output/build/app");
const packageRoot = path.join(root, "_output/package");
const appPath = path.join(packageRoot, PRODUCT_APP_NAME);
const electronApp = path.join(root, "node_modules/electron/dist/Electron.app");
const runtimeRelativePath = "Contents/Frameworks/Electron Runtime.app";
const runtimeApp = path.join(appPath, runtimeRelativePath);
const repositoryRoot = root;
const scope = ".";
const { native: nativeLauncher, updates: updatesFile } = launcherChoice(
  process.argv.slice(2),
);
const sparkle = await readUpdates(updatesFile, { packageRoot });
// Validate the version-bound notice input before replacing a retained package.
const tunnelNoticeBytes = await fs.readFile(
  path.join(root, "resources/native/go/TUNNEL_CLIENT_NOTICES.txt"),
);
const tunnelAttribution = JSON.parse(
  await fs.readFile(
    path.join(root, "resources/native/go/TUNNEL_CLIENT_ATTRIBUTION.json"),
    "utf8",
  ),
);
const tunnelNotices = validateTunnelNotice(
  tunnelNoticeBytes,
  tunnelAttribution,
);
const packageDocument = JSON.parse(
  await fs.readFile(path.join(root, "package.json"), "utf8"),
);
const previewVersion = packageDocument.version;
const releaseFields = releaseBuildFields(packageDocument);
const bundleVersion = previewVersion.split("-", 1)[0];

const manifest = JSON.parse(
  await fs.readFile(path.join(builtRoot, "build-manifest.json"), "utf8"),
);
// The Go requirement applies to every release from 0.2 onward.
if (requiresGoCore(previewVersion) && manifest.schema !== 4)
  throw new Error("PACKAGE_GO_CORE_REQUIRED");
if (
  ![3, 4].includes(manifest.schema) ||
  manifest.sourceMode !== "head-exact" ||
  manifest.inputExact !== true ||
  !/^[a-f0-9]{64}$/u.test(manifest.inputLedgerSha256 ?? "")
) {
  throw new Error("BUILD_SOURCE_ATTESTATION_INVALID");
}
const entries =
  manifest.schema === 4
    ? [...BUILD_ENTRIES, ...GO_CORE_ENTRIES].sort()
    : BUILD_ENTRIES;
if (manifest.schema === 3 && Object.hasOwn(manifest, "core"))
  throw new Error("BUILD_CORE_SCHEMA_MISMATCH");
if (
  !Array.isArray(manifest.entries) ||
  manifest.entries.length !== entries.length ||
  !manifest.entries.every((entry, index) => entry === entries[index])
) {
  throw new Error("BUILD_ENTRY_SET_INVALID");
}
await verifyBuildEntries(builtRoot, manifest.entrySha256, entries);
await verifyBundledTunnelClient(builtRoot);
const buildIdentity = assertBuildIdentity(
  JSON.parse(
    await fs.readFile(path.join(builtRoot, "build-identity.json"), "utf8"),
  ),
);
if (
  buildIdentity.product !== manifest.product ||
  buildIdentity.bundleId !== manifest.bundleId ||
  buildIdentity.version !== previewVersion ||
  buildIdentity.buildId !== manifest.buildId ||
  buildIdentity.builtAt !== manifest.builtAt ||
  buildIdentity.sourceCommit !== manifest.sourceCommit ||
  buildIdentity.sourceTreeDigest !== manifest.sourceTreeDigest ||
  buildIdentity.sourceDirty !== manifest.dirty
) {
  throw new Error("BUILD_IDENTITY_MISMATCH");
}
if (manifest.schema === 4)
  await verifyGoCoreArtifact(builtRoot, manifest.core, buildIdentity);
const launcher = nativeLauncher
  ? await readLauncher(path.dirname(builtRoot), manifest.launcher)
  : SCRIPT_LAUNCHER;
const currentSource = sourceIdentity(repositoryRoot, scope);
if (
  manifest.dirty ||
  currentSource.dirty ||
  currentSource.commit !== manifest.sourceCommit ||
  currentSource.treeDigest !== manifest.sourceTreeDigest
) {
  throw new Error(
    "PACKAGE_DIRTY_SOURCE: commit the exact vNext source and rebuild first",
  );
}

// Refuse to seal any runtime other than the reviewed vendor distribution
// before a single byte is copied: the installed package's version claims, the
// vendor checksum it ships and the bytes it extracted must all match the
// pinned contract, so a stale or modified `node_modules` cannot be packaged
// under the reviewed label.
const vendorRuntime = await observeElectronRuntime(
  path.join(root, "node_modules/electron"),
);
assertRuntimeObservation(vendorRuntime);
const electronSourceSha256 = vendorRuntime.extractedTreeDigest;
// Render only after all preflight authentication, before replacing retained bytes.
const packaged = packagedManifest(manifest, nativeLauncher, sparkle?.updates);
const infoPlist = packageInfoPlist({
  updates: sparkle?.updates,
  runtimePlist: path.join(electronApp, "Contents/Info.plist"),
  bundleVersion,
  buildVersion: releaseFields.buildVersion ?? "1",
});

await fs.rm(packageRoot, { recursive: true, force: true });
await fs.mkdir(path.join(appPath, "Contents/MacOS"), { recursive: true });
await fs.mkdir(path.join(appPath, "Contents/Resources/app"), {
  recursive: true,
});
await fs.mkdir(path.dirname(runtimeApp), { recursive: true });
await fs.cp(electronApp, runtimeApp, {
  recursive: true,
  verbatimSymlinks: true,
  preserveTimestamps: true,
});
if (sparkle) await embedUpdates(appPath, sparkle);
const mainPlist = path.join(appPath, "Contents/Info.plist");
await fs.writeFile(mainPlist, infoPlist, { mode: 0o644 });
const launcherPath = path.join(appPath, "Contents/MacOS/Farol");
await fs.writeFile(launcherPath, launcher, { mode: 0o755 });
await fs.chmod(launcherPath, 0o755);

const resources = path.join(appPath, "Contents/Resources");
const appResources = path.join(resources, "app");
await fs.copyFile(
  path.join(builtRoot, "farol.icns"),
  path.join(resources, "farol.icns"),
);
for (const entry of entries) {
  await fs.copyFile(
    path.join(builtRoot, entry),
    path.join(appResources, entry),
  );
}
await normalizePackagedFileModes(appResources, {
  hasGoCore: manifest.schema === 4,
});
await fs.writeFile(
  path.join(appResources, "build-manifest.json"),
  `${JSON.stringify(packaged, null, 2)}\n`,
  { mode: 0o600 },
);
await fs.writeFile(
  path.join(appResources, "package.json"),
  `${JSON.stringify(
    {
      name: "farol-app",
      version: previewVersion,
      private: true,
      productName: "Farol",
      type: "module",
      main: "main.cjs",
    },
    null,
    2,
  )}\n`,
);
const reactNotices = await Promise.all(
  ["react", "react-dom", "scheduler"].map(
    async (name) =>
      `${name} (MIT)\n${await fs.readFile(path.join(root, "node_modules", name, "LICENSE"), "utf8")}`,
  ),
);
const wsLicense = await fs.readFile(
  path.join(root, "node_modules/ws/LICENSE"),
  "utf8",
);
const zodLicense = await fs.readFile(
  path.join(root, "node_modules/zod/LICENSE"),
  "utf8",
);
const mcpServerLicense = await fs.readFile(
  path.join(root, "node_modules/@modelcontextprotocol/server/LICENSE"),
  "utf8",
);
const mcpCoreLicense = await fs.readFile(
  path.join(root, "node_modules/@modelcontextprotocol/core/LICENSE"),
  "utf8",
);
const geistLicense = await fs.readFile(
  path.join(builtRoot, "Geist-OFL.txt"),
  "utf8",
);
const geistHashes = GEIST_RESOURCES.map(
  (resource) => `${resource.output} SHA-256 ${resource.sha256}`,
).join("\n");
const nativeNotices = await fs.readFile(
  path.join(root, "resources/native/go/THIRD_PARTY_NOTICES.txt"),
  "utf8",
);
await fs.writeFile(
  path.join(appResources, "THIRD_PARTY_NOTICES.txt"),
  `Farol direct runtime notice\n\n${reactNotices.join("\n\n")}\n\nGeist ${GEIST_VERSION} (SIL Open Font License 1.1)\n${geistHashes}\n\n${geistLicense}\n\n@modelcontextprotocol/server 2.0.0 (MIT)\n${mcpServerLicense}\n\n@modelcontextprotocol/core 2.0.0 (MIT)\n${mcpCoreLicense}\n\nZod 4.6.5 (MIT)\n${zodLicense}\n\nws 8.22.0 (MIT)\n${wsLicense}\n\n${nativeNotices}\n\n${tunnelNotices}${sparkle ? "\n\n" + (await notice()) : ""}\n\nElectron's own license and Chromium notices are retained in Contents/Resources.\n`,
);
if ((await treeDigest(runtimeApp)) !== electronSourceSha256) {
  throw new Error("PACKAGE_RUNTIME_COPY_MISMATCH");
}
execFileSync("/usr/bin/plutil", ["-lint", mainPlist], { stdio: "inherit" });

const artifact = {
  schema: manifest.schema === 4 ? GO_PACKAGE_SCHEMA : PACKAGE_SCHEMA,
  treeDigestVersion: TREE_DIGEST_VERSION,
  product: "Farol",
  version: previewVersion,
  buildVersion: buildIdentity.buildVersion ?? "1",
  bundleId: "io.github.legrch.farol",
  buildId: buildIdentity.buildId,
  builtAt: buildIdentity.builtAt,
  sourceCommit: manifest.sourceCommit,
  sourceTreeDigest: manifest.sourceTreeDigest,
  sourceDirty: manifest.dirty,
  artifactPath: appPath,
  artifactSha256: await treeDigest(appPath),
  electronSourceSha256,
  runtime: runtimeClosure(ELECTRON_RUNTIME, runtimeRelativePath),
  signing: {
    kind: "unsigned",
    reason:
      buildIdentity.updateChannel === "github-owner-beta"
        ? "owner-beta-distribution"
        : buildIdentity.updateChannel === "github-stable"
          ? "stable-distribution"
          : "local-development-preview",
    runtimeBytes: "unmodified-vendor-bundle",
  },
  notarized: false,
  updateChannel: buildIdentity.updateChannel,
};
await fs.writeFile(
  path.join(packageRoot, "artifact.json"),
  `${JSON.stringify(artifact, null, 2)}\n`,
  { mode: 0o600 },
);
execFileSync(
  process.execPath,
  [
    path.join(root, "tooling/verify-package.mjs"),
    "--artifact",
    path.join(packageRoot, "artifact.json"),
  ],
  { cwd: root, stdio: "inherit" },
);
process.stdout.write(`${JSON.stringify(artifact, null, 2)}\n`);
