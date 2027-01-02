// A small unsigned package with every program of the signing policy, in the real
// places. The signing stage takes it as it takes a built one.
import { createHash } from "node:crypto";
import fs from "node:fs/promises";
import path from "node:path";
import { treeDigest } from "../../tooling/artifact-digest.mjs";
import { createBuildIdentity } from "../../tooling/build-identity-contract.mjs";
import { packagedManifest } from "../../tooling/native-launcher.mjs";
import nativeToolchain from "../../tooling/native-toolchain.json" with { type: "json" };
import {
  ELECTRON_RUNTIME,
  runtimeClosure,
} from "../../tooling/runtime-contract.mjs";
import {
  INNER_COMPONENTS,
  LAUNCHER,
  RESOURCES,
  RUNTIME,
} from "../../tooling/signing-policy.mjs";
import {
  source as sparkleSource,
  frameworkInventory,
  frameworkPath,
  updatePlist,
  notice,
} from "../../tooling/sparkle-package.mjs";

const sha256 = (bytes) => createHash("sha256").update(bytes).digest("hex");
const json = (value) => `${JSON.stringify(value, null, 2)}\n`;

export function program(name, size = 160) {
  const bytes = Buffer.alloc(size);
  bytes.writeUInt32LE(0xfeedfacf, 0);
  bytes.writeUInt32LE(0x0100000c, 4);
  bytes.writeUInt32LE(2, 12);
  bytes.write(sha256(name), 32);
  return bytes;
}

export async function putFile(app, name, bytes, mode = 0o644) {
  const file = path.join(app, name);
  await fs.mkdir(path.dirname(file), { recursive: true });
  await fs.writeFile(file, bytes, { mode });
}

/** Writes the app's programs. Returns the digest of its Sparkle framework. */
export async function writePrograms(app, feed) {
  const put = (name, bytes, mode) => putFile(app, name, bytes, mode);
  for (const { executable } of INNER_COMPONENTS)
    await put(executable, program(executable), 0o755);
  for (const name of [
    "Electron Framework",
    "Mantle",
    "ReactiveObjC",
    "Squirrel",
  ])
    await fs.symlink(
      "A",
      path.join(
        app,
        `${RUNTIME}/Contents/Frameworks/${name}.framework/Versions/Current`,
      ),
    );
  await put(LAUNCHER, program(LAUNCHER), 0o755);
  await put(
    "Contents/Info.plist",
    '<plist version="1.0"><dict>' + updatePlist(feed) + "</dict>\n</plist>\n",
  );
  await put(RESOURCES + "/THIRD_PARTY_NOTICES.txt", await notice());
  return treeDigest(path.join(app, frameworkPath));
}

/** Writes the manifests and digests that a build gives these bytes. */
export async function sealPackage({
  source,
  feed,
  treeSha256,
  version,
  buildVersion,
  vendor: pinned,
  change = {},
}) {
  const app = path.join(source, "Farol.app");
  const put = (name, bytes, mode) => putFile(app, name, bytes, mode);
  const resources = path.join(app, RESOURCES);
  const read = (name) => fs.readFile(path.join(resources, name));
  const identity = createBuildIdentity({
    version,
    buildVersion,
    updateChannel: "github-stable",
    builtAt: "2026-12-26T10:00:00.000Z",
    sourceCommit: "a".repeat(40),
    sourceTreeDigest: "b".repeat(64),
    sourceDirty: false,
    ...change.identity,
  });
  const declared = async (name) => {
    const bytes = await read(name);
    return { path: name, size: bytes.length, sha256: sha256(bytes) };
  };
  const core = {
    schema: "farol-core-artifact/1",
    build: {
      buildId: identity.buildId,
      sourceSHA: identity.sourceCommit,
      sourceTreeDigest: identity.sourceTreeDigest,
      platform: { goos: "darwin", goarch: "arm64" },
    },
    binary: await declared("farol-backend"),
  };
  const at = (name) => `${RESOURCES}/${name}`;
  await put(at("core-artifact.json"), json(core), 0o600);
  await put(at("build-identity.json"), json(identity));
  await put(at("shell.html"), "<html>");
  const row = async (name) => {
    const { size, sha256: digest } = await declared(name);
    return `{ path: "${name}", size: ${size}, sha256: "${digest}" }`;
  };
  const tunnel = await declared("tunnel-client");
  await put(
    at("main.cjs"),
    change.host ??
      `var core = { binary: ${await row("farol-backend")} };
var files = [${await row("core-artifact.json")}, ${await row("farol-backend")}, ${await row("shell.html")}, ${await row("tunnel-client")}];
var TUNNEL = {
  entry: "tunnel-client",
  size: ${tunnel.size},
  sha256: "${tunnel.sha256}"
};
var REVIEWED = ["${tunnel.sha256}"];
var support = { runtime: { treeSHA256: "${await treeDigest(path.join(app, RUNTIME))}" } };
`,
  );
  const entries = [
    "build-identity.json",
    "core-artifact.json",
    "farol-backend",
    "main.cjs",
    "shell.html",
    "tunnel-client",
  ];
  const launcher = await fs.readFile(path.join(app, LAUNCHER));
  const manifest = packagedManifest(
    {
      schema: 4,
      core,
      launcher: {
        path: LAUNCHER,
        nativeToolchain,
        size: launcher.length,
        sha256: sha256(launcher),
      },
      buildId: identity.buildId,
      inputLedgerSha256: "c".repeat(64),
      ...change.manifest?.(identity),
      entries,
      entrySha256: Object.fromEntries(
        await Promise.all(
          entries.map(async (name) => [name, sha256(await read(name))]),
        ),
      ),
    },
    true,
    change.noUpdates
      ? undefined
      : {
          ...feed,
          framework: {
            ...sparkleSource,
            treeSha256,
            files: await frameworkInventory(path.join(app, frameworkPath)),
          },
        },
  );
  if (change.otherCompiler)
    manifest.launcher.nativeToolchain = {
      ...nativeToolchain,
      ldSha256: "1".repeat(64),
    };
  await put(at("build-manifest.json"), json(manifest));
  const vendor = pinned ?? {
    runtimeTree: await treeDigest(path.join(app, RUNTIME)),
    "tunnel-client": tunnel.sha256,
  };
  const artifactSha256 = await treeDigest(app);
  const candidate = { artifactSha256, buildId: identity.buildId };
  const checkout = {
    commit: identity.sourceCommit,
    treeDigest: identity.sourceTreeDigest,
    dirty: false,
  };
  await fs.writeFile(
    path.join(source, "artifact.json"),
    json({
      schema: 7,
      sourceCommit: identity.sourceCommit,
      sourceTreeDigest: identity.sourceTreeDigest,
      electronSourceSha256: vendor.runtimeTree,
      runtime: runtimeClosure(ELECTRON_RUNTIME, RUNTIME),
      buildId: identity.buildId,
      version: identity.version,
      buildVersion: identity.buildVersion,
      artifactPath: app,
      artifactSha256,
      sourceDirty: false,
      signing: { kind: "unsigned", runtimeBytes: "unmodified-vendor-bundle" },
      notarized: false,
      ...(typeof change.artifact === "function"
        ? change.artifact(identity)
        : change.artifact),
    }),
  );
  return { identity, vendor, candidate, checkout };
}
