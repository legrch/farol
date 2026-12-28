// The Linux test application: the shipping desktop bundle with a Go core built
// for Linux, no macOS Shell and the Linux file lock. Its unshown windows render
// offscreen, and journeys drive it under a virtual display.
//
//   node tests/support/linux-app/build.mjs
//
// It is test input only. It lies outside `_output/build/app`, which is all that
// packaging reads, and it carries the lock marker, the platform and the binary
// format that the production build policy refuses.
import assert from "node:assert/strict";
import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import fs from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { build } from "esbuild";
import { BRAND_RESOURCES } from "../../../tooling/brand-contract.mjs";
import {
  snapshotBuildEntries,
  verifyAbsentIntegrations,
} from "../../../tooling/build-contract.mjs";
import { createBuildIdentity } from "../../../tooling/build-identity-contract.mjs";
import { GEIST_RESOURCES } from "../../../tooling/font-contract.mjs";
import { NATIVE_SAFE_OPEN_HELPER } from "../../../tooling/native-helper-contract.mjs";
import { WITNESS_HARNESS_ENTRIES } from "../../../tooling/exact-package-witness-inputs.mjs";
import { sourceIdentity } from "../../../tooling/source-identity.mjs";
import {
  LINUX_APP,
  linuxConnectorParent,
  linuxElectron,
  linuxLock,
} from "./layout.mjs";

const repository = path.resolve(
  path.dirname(fileURLToPath(import.meta.url)),
  "../../..",
);
const digest = (bytes) => createHash("sha256").update(bytes).digest("hex");
const ordinal = (left, right) => (left < right ? -1 : left > right ? 1 : 0);
// Node's name of the machine, by Go's word for it.
const ARCHITECTURES = { x64: "amd64", arm64: "arm64" };

export async function buildLinuxApp(root = repository) {
  const goarch = ARCHITECTURES[process.arch];
  if (process.platform !== "linux" || !goarch)
    throw new Error("LINUX_APP_REQUIRES_LINUX");
  const source = sourceIdentity(root);
  // The desktop refuses a Go core for a source that is not its commit.
  if (source.dirty) throw new Error("LINUX_APP_REQUIRES_CLEAN_SOURCE");
  const output = path.join(root, LINUX_APP);
  await fs.rm(output, { recursive: true, force: true });
  await fs.mkdir(output, { recursive: true, mode: 0o700 });
  const at = (name) => path.join(output, name);
  const write = (name, bytes, mode = 0o600) =>
    fs.writeFile(at(name), bytes, { flag: "wx", mode });
  const read = (file) => fs.readFile(path.join(root, file));

  const inputs = new Set();
  const common = {
    absWorkingDir: root,
    bundle: true,
    logLevel: "warning",
    metafile: true,
    sourcemap: false,
  };
  // Keep these as `tooling/build.mjs` has them.
  const node = {
    ...common,
    define: {
      "process.env.WS_NO_BUFFER_UTIL": '"1"',
      "process.env.WS_NO_UTF_8_VALIDATE": '"1"',
    },
    format: "cjs",
    platform: "node",
    plugins: [linuxLock(root), linuxConnectorParent(root)],
    target: "node24",
  };
  const bundle = async (options) => {
    const result = await build(options);
    for (const input of Object.keys(result.metafile.inputs)) inputs.add(input);
  };
  const desktop = (core, resources, extra = {}) =>
    bundle({
      ...node,
      define: {
        ...node.define,
        __FAROL_GO_CORE__: JSON.stringify(core),
        __FAROL_GO_RESOURCES__: JSON.stringify(resources),
        // The Shell is macOS only.
        __FAROL_GO_SHELL__: "null",
      },
      entryPoints: ["tests/support/linux-app/entry.mjs"],
      external: ["original-fs"],
      outfile: at("main.cjs"),
      plugins: [...node.plugins, linuxElectron(root)],
      ...extra,
    });

  await bundle({
    ...node,
    entryPoints: ["apps/desktop/mcp/main.ts"],
    outfile: at("computer-mcp.cjs"),
  });
  await bundle({
    ...node,
    entryPoints: ["src/apps/desktop/preload.ts"],
    external: ["electron"],
    outfile: at("preload.cjs"),
  });
  await bundle({
    ...common,
    define: { "process.env.NODE_ENV": '"production"' },
    entryPoints: ["apps/desktop/renderer/window/entry.tsx"],
    format: "iife",
    jsx: "automatic",
    outfile: at("shell.js"),
    platform: "browser",
    target: ["chrome145"],
  });
  // What a witness joins from the tooling is in the ledger, as in production.
  for (const entry of WITNESS_HARNESS_ENTRIES)
    await bundle({ ...node, entryPoints: [entry], write: false });
  // Only to learn what the host reads; it is written after the declarations.
  await desktop(null, null, { write: false });

  for (const [from, name] of [
    ["resources/native/runtime.cjs", "runtime.cjs"],
    ["apps/desktop/renderer/shell/shell.html", "shell.html"],
    ["resources.json", "resource-manifest.json"],
    ...GEIST_RESOURCES.map((resource) => [resource.source, resource.output]),
    ...BRAND_RESOURCES.map((resource) => [
      `resources/brand/${resource.source ?? resource.output}`,
      resource.output,
    ]),
  ])
    await write(name, await read(from));
  await write(
    "shell.css",
    Buffer.concat(
      (
        await Promise.all(
          [
            "apps/desktop/renderer/shell/shell.css",
            "apps/desktop/renderer/pages/home/home.css",
            "apps/desktop/renderer/pages/setup/setup.css",
            "apps/desktop/renderer/chat/archive/archive.css",
            "apps/desktop/renderer/computer/activity/activity.css",
            "apps/desktop/renderer/computer/folder/folder.css",
            "apps/desktop/renderer/computer/connection/connection.css",
            "apps/desktop/renderer/computer/check/check.css",
            "apps/desktop/renderer/release/update/update.css",
          ].map(read),
        )
      ).flatMap((bytes) => [bytes, Buffer.from("\n")]),
    ),
  );
  await write(
    NATIVE_SAFE_OPEN_HELPER.output,
    await read(NATIVE_SAFE_OPEN_HELPER.source),
    NATIVE_SAFE_OPEN_HELPER.mode,
  );

  const ledger = JSON.stringify(
    await Promise.all(
      [...inputs].sort(ordinal).map(async (file) => {
        const sha256 = digest(await read(file));
        return file.startsWith("node_modules/")
          ? { kind: "dependency", path: file, sha256 }
          : { kind: "source", path: file, sha256, exact: true };
      }),
    ),
  );
  await write("input-manifest.json", ledger);
  const identity = createBuildIdentity({
    version: JSON.parse(await read("package.json")).version,
    builtAt: new Date().toISOString(),
    sourceCommit: source.commit,
    sourceTreeDigest: source.treeDigest,
    sourceDirty: false,
  });
  await write("build-identity.json", `${JSON.stringify(identity, null, 2)}\n`);

  // The modules are already in the cache; the build reaches for no network.
  execFileSync(
    "go",
    [
      "build",
      "-trimpath",
      "-buildvcs=false",
      `-ldflags=-X=github.com/legrch/farol/apps/engine/boot.BuildID=${identity.buildId}`,
      "-o",
      at("farol-backend"),
      "./apps/engine/cmd/farol",
    ],
    {
      cwd: root,
      env: {
        ...process.env,
        CGO_ENABLED: "0",
        GOFLAGS: "-mod=readonly",
        GOPROXY: "off",
        GOTOOLCHAIN: "local",
      },
      stdio: "inherit",
    },
  );
  await fs.chmod(at("farol-backend"), 0o500);
  const backend = await fs.readFile(at("farol-backend"));
  const core = {
    schema: "farol-core-artifact/1",
    build: {
      buildId: identity.buildId,
      sourceSHA: source.commit,
      sourceTreeDigest: source.treeDigest,
      platform: { goos: "linux", goarch },
    },
    binary: {
      path: "farol-backend",
      size: backend.length,
      sha256: digest(backend),
    },
  };
  await write("core-artifact.json", `${JSON.stringify(core, null, 2)}\n`);

  const files = await Promise.all(
    (await fs.readdir(output)).sort(ordinal).map(async (name) => {
      const bytes = await fs.readFile(at(name));
      return { path: name, size: bytes.length, sha256: digest(bytes) };
    }),
  );
  await desktop(core, { schema: "farol-core-resources/1", core, files });

  const entries = (await fs.readdir(output)).sort(ordinal);
  const kinds = JSON.parse(ledger).map((entry) => entry.kind);
  await write(
    "build-manifest.json",
    `${JSON.stringify(
      {
        testOnly: "linux",
        schema: 4,
        core,
        product: identity.product,
        bundleId: identity.bundleId,
        version: identity.version,
        buildId: identity.buildId,
        builtAt: identity.builtAt,
        sourceMode: "head-exact",
        sourceCommit: source.commit,
        sourceTreeDigest: source.treeDigest,
        dirty: false,
        inputExact: true,
        inputLedgerSha256: digest(ledger),
        sourceInputCount: kinds.filter((kind) => kind === "source").length,
        dependencyInputCount: kinds.filter((kind) => kind === "dependency")
          .length,
        entries,
        entrySha256: await snapshotBuildEntries(output, entries),
      },
      null,
      2,
    )}\n`,
  );
  // A bundle that the production policy would take must not exist.
  await assert.rejects(verifyAbsentIntegrations(output), /FAROL_LINUX_LOCK/u);
  assert.equal(sourceIdentity(root).treeDigest, source.treeDigest);
  return { output, identity };
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const { output, identity } = await buildLinuxApp();
  process.stdout.write(
    `built ${output} for ${identity.sourceCommit.slice(0, 12)}\n`,
  );
}
