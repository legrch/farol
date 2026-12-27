import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { fstatSync, writeFileSync } from "node:fs";
import fs from "node:fs/promises";
import { spawnSync } from "node:child_process";
import { createHash } from "node:crypto";
import os from "node:os";
import path from "node:path";
import { setFlagsFromString } from "node:v8";
import { runInNewContext } from "node:vm";
import { setImmediate as nextTurn } from "node:timers/promises";
import { fileURLToPath } from "node:url";
import {
  acquirePromotionLease,
  isPromotionLeaseHeldSync,
  releasePromotionLease,
  type PromotionLeaseHandle,
} from "../../apps/desktop/update/lease";
import {
  BuildIdentitySchema,
  canonicalBuildIdentityPayload,
} from "../../src/pkg/build-info/identity";
import type { ReleaseManifest } from "../../src/modules/release/domain/github";
import { RestoreIntent } from "../../apps/desktop/update/record";
import { BridgeError } from "../../apps/desktop/bridge/errors";
import { createRestartPolicy } from "../../apps/desktop/core/restart";
import { withStartupPromotionLease } from "../../apps/desktop/update/promotion";
import { UpdateDriver } from "../../apps/desktop/bridge/update";
import type { Outcome } from "../../apps/desktop/bridge/wire";
import { InstalledUpdater } from "../../src/modules/release/app/installed";
import type { InstalledUpdaterPorts } from "../../src/modules/release/contract/updater";

const mocks = vi.hoisted(() => ({
  discover: vi.fn(),
  find: vi.fn(),
  download: vi.fn(),
  cleanup: vi.fn(),
  reconcile: vi.fn(),
  sweep: vi.fn(),
  endSweep: vi.fn(),
  loseSweep: vi.fn(),
  giveUp: vi.fn(),
  importLocal: vi.fn(),
  cancelPending: vi.fn(),
  discardArchive: vi.fn(),
  reclaimArchive: vi.fn(),
  discardPackage: vi.fn(),
  verify: vi.fn(),
  helper: vi.fn(),
  captureStart: vi.fn(),
  exec: vi.fn(),
  copyApp: vi.fn(),
  publishBinding: vi.fn(),
  retireLocalDownload: vi.fn(),
  retireInterruptedDownload: vi.fn(),
  settleLocalDownload: vi.fn(),
  publishLocalRecord: vi.fn(),
  captureExecution: vi.fn(),
  recheckExecution: vi.fn(),
  goAdapter: vi.fn(),
  stagingParents: [] as string[],
  // The team pinned in the build that judges an imported package.
  team: undefined as string | undefined,
}));
// Observe, never replace, the adapter that attests the Go executable: it is
// the one seam both the slot publisher and the update helper are built from.
vi.mock("../../apps/desktop/update/binding", async (original) => ({
  ...(await original<typeof import("../../apps/desktop/update/binding")>()),
  installedGoSlotBindingHelper: mocks.goAdapter,
}));
vi.mock("../../apps/desktop/update/execution", () => ({
  captureInstalledExecutionSnapshot: mocks.captureExecution,
}));
vi.mock("node:child_process", async (original) => ({
  ...(await original<typeof import("node:child_process")>()),
  execFile: Object.assign((...args: unknown[]) => mocks.exec(...args), {
    [Symbol.for("nodejs.util.promisify.custom")]: (...args: unknown[]) =>
      mocks.exec(...args),
  }),
}));
vi.mock("../../src/modules/release/app/github-release", async (original) => {
  const actual =
    await original<
      typeof import("../../src/modules/release/app/github-release")
    >();
  return {
    ...actual,
    findGithubReleaseManifest: mocks.find,
    packageMatchesRelease: (
      ...[identity, expected]: Parameters<typeof actual.packageMatchesRelease>
    ) => actual.packageMatchesRelease(identity, expected, mocks.team),
  };
});
vi.mock("../../src/modules/release/infra/native/transport", () => ({
  createGithubUpdateTransport: () => ({
    verifyPackage: mocks.verify,
    importLocal: mocks.importLocal,
    cancelPending: mocks.cancelPending,
    discard: mocks.discardArchive,
    reclaimRetained: mocks.reclaimArchive,
  }),
}));
vi.mock("../../src/modules/release/infra/native/verifier", () => ({
  createUpdatePackageVerifier: (options: { stagingParent: string }) => ({
    ...(mocks.stagingParents.push(options.stagingParent), {}),
    discard: mocks.discardPackage,
  }),
}));
vi.mock("../../src/modules/release/infra/native/helper", async (original) => ({
  ...(await original<
    typeof import("../../src/modules/release/infra/native/helper")
  >()),
  captureInstalledProcessStart: mocks.captureStart,
  startInstalledUpdateHelper: mocks.helper,
  publishInstalledOperationBinding: mocks.publishBinding,
  retireLocalDownload: mocks.retireLocalDownload,
  retireInterruptedDownload: mocks.retireInterruptedDownload,
  settleLocalDownload: mocks.settleLocalDownload,
  publishLocalRecord: mocks.publishLocalRecord,
  placeVerifiedUpdate: async (
    _go: unknown,
    op: { operationId: string },
    _location: unknown,
    before: () => void,
    app: string,
    digest: string,
  ) => {
    before();
    expect(
      createHash("sha256")
        .update(await fs.readFile(ready))
        .digest("hex"),
    ).toBe(digest);
    await mocks.copyApp(
      app,
      path.join(path.dirname(ready), op.operationId, "staged.app"),
    );
    before();
  },
}));
import {
  composeInstalledUpdates,
  createInstalledUpdateRuntime,
  createSupervisedInstalledUpdateRuntime,
  observeSupervisedReadyUpdate,
  type InstalledUpdateRuntimeOptions,
} from "../../apps/desktop/update/runtime";
import { installedSlotBindingBytes } from "../../src/modules/release/infra/native/helper";
import { drainInstalledComputerWork } from "../../src/apps/desktop/installed-computer-drain";
import { decidedPorts } from "../support/decided-ports";
import { recoverWithoutEngine } from "../support/engineless";
import {
  scriptedDelivery,
  scriptPreparation,
  scriptDispatchIntent,
  scriptRecordSpawn,
} from "../support/scripted-delivery";
import { writeSettings } from "../support/settings";
import { ProductSettingsSchema } from "../../src/pkg/product-settings/contract";
import { signedCases } from "../support/signed-cases";

// The effects under the TypeScript rules, with the engine that brings an update in
// scripted. A selected archive is imported by the desktop itself, with no engine:
// the supervised route. The app asks Go for the rules too:
// createInstalledUpdateRuntime.
const createClassRuntime = (options: InstalledUpdateRuntimeOptions) =>
  composeInstalledUpdates(
    options,
    (ports) => new InstalledUpdater(decidedPorts(ports)),
    undefined,
    options.localArchive
      ? undefined
      : scriptedDelivery(path.join(options.userData, "installed-updates"), {
          find: mocks.discover,
          download: mocks.download,
          verify: mocks.verify,
          place: mocks.copyApp,
          discard: mocks.discardPackage,
          reclaim: mocks.reclaimArchive,
          cancel: mocks.giveUp,
          cleanup: mocks.cleanup,
          reconcile: mocks.reconcile,
          sweep: mocks.sweep,
          endSweep: mocks.endSweep,
          loseSweep: mocks.loseSweep,
          recover: recoverWithoutEngine(options),
        }).core,
  );

const manifest: ReleaseManifest = {
  schema: "farol.github-release/1",
  repository: "legrch/farol",
  channel: "owner-beta",
  product: "Farol",
  bundleId: "io.github.legrch.farol",
  version: "0.1.1-owner.beta.1",
  buildVersion: "3",
  sourceCommit: "a".repeat(40),
  sourceTreeDigest: "b".repeat(64),
  buildId: "c".repeat(64),
  artifactSha256: "d".repeat(64),
  archiveSha256: "e".repeat(64),
  archiveName: "Farol-0.1.1-owner.beta.1-darwin-arm64.zip",
  archiveSize: 100,
  platform: "darwin",
  arch: "arm64",
  signing: "unsigned",
  notarized: false,
  sourceDirty: false,
};
const build = BuildIdentitySchema.parse({
  schema: 1,
  product: "Farol",
  bundleId: "io.github.legrch.farol",
  buildId: "9".repeat(64),
  version: "0.1.0-owner.beta.1",
  updateChannel: "github-owner-beta",
  buildVersion: "2",
  builtAt: "2026-09-30T00:00:00.000Z",
  sourceCommit: "1".repeat(40),
  sourceTreeDigest: "2".repeat(64),
  sourceDirty: false,
});
build.buildId = createHash("sha256")
  .update(canonicalBuildIdentityPayload(build))
  .digest("hex");
let root: string;
let slot: string;
let userData: string;
let staging: string;
let ready: string;
const release = vi.fn(async () => undefined);
const quit = vi.fn();
const source = {
  digest: "f".repeat(64),
  version: build.version,
  buildId: build.buildId,
};
const target = {
  digest: manifest.artifactSha256,
  version: manifest.version,
  buildId: manifest.buildId,
};
// A restore intent that the stored-record schema accepts: build IDs are 64
// lowercase hex characters. The apply fence must refuse it as present, the same
// as a null, malformed or truncated record.
const validRestoreIntentText =
  JSON.stringify({
    schema: "farol.update-restore-intent/1",
    action: "rollback",
    operation: {
      operationId: "b".repeat(32),
      source: {
        digest: "1".repeat(64),
        version: "0.0.1",
        buildId: "2".repeat(64),
      },
      target: {
        digest: "3".repeat(64),
        version: "0.0.2",
        buildId: "4".repeat(64),
      },
    },
    priorPhase: "completed",
    helper: null,
  }) + "\n";
const ineligibleTargets = [
  { version: "0.0.9-owner.beta.1", buildVersion: manifest.buildVersion },
  { version: build.version, buildVersion: manifest.buildVersion },
  { version: manifest.version, buildVersion: build.buildVersion! },
  { version: manifest.version, buildVersion: "1" },
];
const repos = ["legrch/farol", "legrch/farol-releases"] as const;
// A compiled-core declaration for a build identity. Source composition only:
// attestation of the executable itself is mocked at the helper seams here and
// measured for real in the adapter and native lanes.
function compiledFor(selected: typeof build) {
  return {
    schema: "farol-core-artifact/1",
    build: {
      buildId: selected.buildId,
      sourceSHA: selected.sourceCommit,
      sourceTreeDigest: selected.sourceTreeDigest,
      platform: { goos: "darwin", goarch: "arm64" },
    },
    binary: { path: "farol-backend", size: 128, sha256: "a".repeat(64) },
  };
}
function options() {
  return {
    helperLifetime: { available: () => true, retain: async () => undefined },
    directory: path.join(slot, "Contents/Resources/app"),
    userData,
    build,
    // Every update runs the attested Go helper; a legacy build refuses.
    goCoreArtifact: compiledFor(build),
    copyApp: mocks.copyApp,
    physicalFiles: fs,
    removeDirectory: (directory: string, force: boolean) =>
      fs.rm(directory, { recursive: true, force }),
    acquireAdmission: async () => ({ ok: true as const, release }),
    quit,
    publish: vi.fn(),
  };
}
function localOptions(selected = manifest) {
  return {
    ...options(),
    localArchive: { path: path.join(root, "selected.zip"), manifest: selected },
  };
}
async function prepared(selectedBuild = build, goCoreArtifact?: unknown) {
  const controller = await createClassRuntime({
    ...options(),
    build: selectedBuild,
    goCoreArtifact: goCoreArtifact ?? compiledFor(selectedBuild),
  });
  expect(controller).not.toBeNull();
  await controller!.initialize();
  await controller!.check();
  expect(controller!.snapshot()).toMatchObject({ phase: "available" });
  await controller!.download();
  expect(controller!.snapshot().phase).toBe("ready");
  return controller!;
}
beforeEach(async () => {
  vi.resetAllMocks();
  mocks.goAdapter.mockImplementation(
    (
      await vi.importActual<typeof import("../../apps/desktop/update/binding")>(
        "../../apps/desktop/update/binding",
      )
    ).installedGoSlotBindingHelper,
  );
  // This scripted port is limited to empty stages inside this test's own root.
  mocks.retireLocalDownload.mockImplementation(
    async (_go, held: { fd: number }, directory: string, digest: string) => {
      const parent = path.join(userData, "installed-updates");
      if (
        path.dirname(directory) !== parent ||
        !/^download-[a-f0-9]{32}$/u.test(path.basename(directory))
      )
        throw new Error("fixture stage outside test root");
      const named = await fs.lstat(directory, { bigint: true });
      const original = fstatSync(held.fd, { bigint: true });
      if (
        !named.isDirectory() ||
        named.dev !== original.dev ||
        named.ino !== original.ino ||
        createHash("sha256")
          .update(await fs.readFile(path.join(parent, "download-pending.json")))
          .digest("hex") !== digest
      )
        throw new Error("fixture stage or intent changed");
      await fs.rmdir(directory);
      await fs.unlink(path.join(parent, "download-pending.json"));
    },
  );
  mocks.settleLocalDownload.mockImplementation(
    async (
      _go,
      held: { fd: number },
      directory: string,
      digest: string,
      readyDigest: string,
    ) => {
      const parent = path.join(userData, "installed-updates");
      if (
        path.dirname(directory) !== parent ||
        !/^download-[a-f0-9]{32}$/u.test(path.basename(directory))
      )
        throw new Error("fixture stage outside test root");
      const named = await fs.lstat(directory, { bigint: true });
      const original = fstatSync(held.fd, { bigint: true });
      const hash = async (file: string) =>
        createHash("sha256")
          .update(await fs.readFile(file))
          .digest("hex");
      if (
        !named.isDirectory() ||
        named.dev !== original.dev ||
        named.ino !== original.ino ||
        (await hash(path.join(parent, "download-pending.json"))) !== digest ||
        (await hash(path.join(parent, "ready.json"))) !== readyDigest
      )
        throw new Error("fixture stage or records changed");
      await fs.unlink(path.join(parent, "download-pending.json"));
    },
  );
  mocks.retireInterruptedDownload.mockImplementation(
    async (_go, held: { fd: number }, pending: string, receipt: string) => {
      const parent = path.join(userData, "installed-updates");
      const file = path.join(parent, "download-pending.json");
      const hash = async (name: string) =>
        createHash("sha256")
          .update(await fs.readFile(name))
          .digest("hex");
      if (
        fstatSync(held.fd).ino !== (await fs.lstat(parent)).ino ||
        (await hash(file)) !== pending ||
        (await hash(path.join(parent, "last-interrupted-download.json"))) !==
          receipt
      )
        throw new Error("fixture interrupted records changed");
      await fs.unlink(file);
    },
  );
  mocks.publishLocalRecord.mockImplementation(
    async (
      _go,
      held: { fd: number },
      temporary: string,
      digest: string,
      pending: string,
      previous: string,
    ) => {
      const parent = path.join(userData, "installed-updates");
      const match = /^(ready|download-pending)\.json\.[a-f0-9]{24}$/u.exec(
        temporary,
      );
      const sha = /^[a-f0-9]{64}$/u;
      if (
        !match ||
        !sha.test(digest) ||
        !(pending === "-" || sha.test(pending)) ||
        !(previous === "-" || sha.test(previous)) ||
        (match[1] === "download-pending" &&
          (pending !== "-" || previous !== "-")) ||
        (match[1] === "ready" && !sha.test(pending))
      )
        throw new Error("fixture invalid publication");
      const named = await fs.lstat(parent, { bigint: true });
      const original = fstatSync(held.fd, { bigint: true });
      if (
        !named.isDirectory() ||
        named.dev !== original.dev ||
        named.ino !== original.ino
      )
        throw new Error("fixture root changed");
      const hash = async (file: string) =>
        createHash("sha256")
          .update(await fs.readFile(file))
          .digest("hex");
      const destination = path.join(parent, `${match[1]}.json`);
      const temp = path.join(parent, temporary);
      if (
        (await hash(temp)) !== digest ||
        (match[1] === "ready" &&
          (await hash(path.join(parent, "download-pending.json"))) !== pending)
      )
        throw new Error("fixture publication changed");
      if (previous === "-") {
        try {
          await fs.lstat(destination);
          throw new Error("fixture destination already exists");
        } catch (error) {
          if ((error as NodeJS.ErrnoException).code !== "ENOENT") throw error;
        }
      } else if ((await hash(destination)) !== previous)
        throw new Error("fixture previous record changed");
      await fs.rename(temp, destination);
    },
  );
  mocks.captureStart.mockResolvedValue("fixture-start");
  mocks.recheckExecution.mockResolvedValue(undefined);
  mocks.captureExecution.mockImplementation(async (input) => ({
    app: path.join(userData, "private-execution/Farol.app"),
    directory: path.join(
      userData,
      "private-execution/Farol.app/Contents/Resources/app",
    ),
    executable: path.join(
      userData,
      "private-execution/Farol.app/Contents/MacOS/test-runtime",
    ),
    digest: input.expectedDigest,
    recheck: mocks.recheckExecution,
  }));
  // Runtime composition seams; native no-overwrite publication is independently
  // exercised by the Go publisher's own tests, not by this mocked transport.
  mocks.publishBinding.mockImplementation(
    async (_helper, op, location, before) => {
      before();
      await fs.writeFile(
        path.join(
          userData,
          "installed-updates",
          op.operationId,
          "slot-binding.json",
        ),
        installedSlotBindingBytes(op, location),
        { flag: "wx", mode: 0o600 },
      );
      before();
    },
  );
  root = await fs.mkdtemp(path.join(os.tmpdir(), "farol-update-composition-"));
  root = await fs.realpath(root);
  vi.spyOn(os, "userInfo").mockReturnValue({ ...os.userInfo(), homedir: root });
  slot = path.join(root, "Applications/Farol.app");
  userData = path.join(
    root,
    "Library/Application Support/io.github.legrch.farol",
  );
  staging = path.join(root, "verified-stage/Farol.app");
  ready = path.join(userData, "installed-updates/ready.json");
  await fs.mkdir(slot, { recursive: true });
  await fs.mkdir(userData, { recursive: true, mode: 0o700 });
  await fs.mkdir(staging, { recursive: true });
  await fs.writeFile(
    slot + ".receipt.json",
    JSON.stringify({
      schema: "farol.promotion-plan/1",
      operation: "applied",
      product: "Farol",
      version: build.version,
      sourceCommit: build.sourceCommit,
      sourceTreeDigest: build.sourceTreeDigest,
      sourceDirty: false,
      artifactSha256: source.digest,
      source: path.join(root, "accepted-package/Farol.app"),
      destination: slot,
      receipt: slot + ".receipt.json",
      overwrite: false,
      legacyMutation: false,
      activation: { userData, drained: true, obligations: [] },
      verifiedDestinationSha256: source.digest,
    }),
    { mode: 0o600 },
  );
  await fs.writeFile(path.join(staging, "verified-payload"), "fixture");
  mocks.discover.mockResolvedValue({ ok: true, value: { manifest } });
  mocks.discardPackage.mockResolvedValue(undefined);
  mocks.discardArchive.mockResolvedValue({ ok: true, value: undefined });
  mocks.reclaimArchive.mockResolvedValue({ ok: true, value: undefined });
  mocks.importLocal.mockResolvedValue({
    ok: true,
    value: {
      handle: path.join(root, "local-archive.zip"),
      size: manifest.archiveSize,
      sha256: manifest.archiveSha256,
    },
  });
  const identity = { ...manifest, updateChannel: "github-owner-beta" };
  mocks.download.mockResolvedValue({
    ok: true,
    value: {
      handle: path.join(root, "archive.zip"),
      manifest,
      identity,
      stagedAppPath: staging,
      stagingRoot: path.dirname(staging),
    },
  });
  mocks.verify.mockResolvedValue({
    ok: true,
    value: {
      identity,
      stagedAppPath: staging,
      stagingRoot: path.dirname(staging),
    },
  });
  mocks.exec.mockImplementation(async (_file: unknown, args: string[]) => ({
    stdout: JSON.stringify(
      args[0]!.endsWith("update-obligations.mjs")
        ? {
            drained: true,
            obligationCount: 0,
            unreadableCount: 0,
            changedCount: 0,
          }
        : source,
    ),
  }));
  mocks.copyApp.mockImplementation(
    async (source: string, destination: string) =>
      source === staging || source.includes(".verified-")
        ? fs.rename(source, destination)
        : fs.cp(source, destination, {
            recursive: true,
            force: false,
            errorOnExist: true,
            verbatimSymlinks: true,
            preserveTimestamps: true,
          }),
  );
  mocks.helper.mockImplementation(async (_path, _input, launchOptions) => {
    const operation = {
      completion: new Promise(() => undefined),
      observe: () => ({}),
      pid: 123,
      operationId: "fixture",
    };
    await launchOptions?.recordSpawn?.(operation);
    return { status: "ready", operation };
  });
});
afterEach(async () => {
  vi.restoreAllMocks();
  await fs.rm(root, { recursive: true, force: true });
});

describe("original Ready observation (disposable files, no package/process effects)", () => {
  const downloadId = "1".repeat(32);
  function originalArchive() {
    return path.join(
      userData,
      `installed-updates/download-${downloadId}/github-updates/3f0c4a52-8d1e-4b6f-9a37-5c2e71d80b94.zip`,
    );
  }
  async function original(extra: Record<string, unknown> = {}) {
    const record = {
      schema: "farol.ready-update/1",
      manifest,
      handle: originalArchive(),
      operation: null,
      downloadId,
      ...extra,
    };
    const bytes = JSON.stringify(record) + "\n";
    await fs.mkdir(path.dirname(ready), { recursive: true, mode: 0o700 });
    await fs.writeFile(ready, bytes, { mode: 0o600 });
    return {
      recordSha256: createHash("sha256").update(bytes).digest("hex"),
      buildId: manifest.buildId,
    };
  }
  it("observes exact original bytes/build without package verification or mutation", async () => {
    const expected = await original();
    expect(await observeSupervisedReadyUpdate(userData, expected)).toBe(true);
    expect(mocks.verify).not.toHaveBeenCalled();
    expect(mocks.helper).not.toHaveBeenCalled();
    expect(mocks.importLocal).not.toHaveBeenCalled();
  });
  const distinct = {
    buildId: "2".repeat(64),
    artifactSha256: "3".repeat(64),
    archiveSha256: "4".repeat(64),
  };
  it.each([
    ["distinct selection", distinct, true],
    ["same build", { ...distinct, buildId: manifest.buildId }, false],
    [
      "same artifact",
      { ...distinct, artifactSha256: manifest.artifactSha256 },
      false,
    ],
    [
      "same archive",
      { ...distinct, archiveSha256: manifest.archiveSha256 },
      false,
    ],
    ["exact repeat", manifest, false],
  ] as const)(
    "checks %s against the original Ready without effects",
    async (_kind, candidate, allowed) => {
      const expected = await original();
      const priorReady = await fs.readFile(ready);
      const archive = originalArchive();
      const priorArchive = Buffer.alloc(manifest.archiveSize, 0x5a);
      await fs.mkdir(path.dirname(archive), { recursive: true, mode: 0o700 });
      await fs.writeFile(archive, priorArchive, { mode: 0o600 });
      expect(
        await observeSupervisedReadyUpdate(userData, expected, candidate),
      ).toBe(allowed);
      expect(mocks.verify).not.toHaveBeenCalled();
      expect(mocks.importLocal).not.toHaveBeenCalled();
      expect(mocks.helper).not.toHaveBeenCalled();
      expect(await fs.readFile(ready)).toEqual(priorReady);
      expect(await fs.readFile(archive)).toEqual(priorArchive);
    },
  );
  it.each(["digest", "build", "changed-bytes"])(
    "refuses %s without settling it",
    async (kind) => {
      const expected = await original();
      if (kind === "digest") expected.recordSha256 = "2".repeat(64);
      if (kind === "build") expected.buildId = "2".repeat(64);
      if (kind === "changed-bytes") await fs.appendFile(ready, " ");
      expect(await observeSupervisedReadyUpdate(userData, expected)).toBe(
        false,
      );
      expect(mocks.helper).not.toHaveBeenCalled();
    },
  );
  it.each([
    { operation: { operationId: "a".repeat(32), source, target } },
    { preparation: { operationId: "a".repeat(32), source, target } },
    { helper: { pid: 4001, processStart: "fixture" } },
    { archiveReleased: true },
    { handle: "/private/unselected.zip" },
    { downloadId: "3".repeat(32) },
    { downloadId: undefined },
  ])("refuses non-archive-only or unbound Ready %#", async (extra) => {
    const expected = await original(extra);
    expect(await observeSupervisedReadyUpdate(userData, expected)).toBe(false);
    expect(mocks.helper).not.toHaveBeenCalled();
  });
  it.each(["symlink", "hardlink", "absent"])(
    "refuses %s original record",
    async (kind) => {
      const expected = await original();
      if (kind === "symlink") {
        await fs.rename(ready, ready + ".original");
        await fs.symlink(ready + ".original", ready);
      } else if (kind === "hardlink") await fs.link(ready, ready + ".alias");
      else await fs.unlink(ready);
      expect(await observeSupervisedReadyUpdate(userData, expected)).toBe(
        false,
      );
      expect(mocks.helper).not.toHaveBeenCalled();
    },
  );
});

describe("supervised installed updater (native files/lease, mocked package/process ports)", () => {
  let held: PromotionLeaseHandle | null;
  afterEach(async () => {
    if (held) await releasePromotionLease(held);
    held = null;
  });
  async function selected(originalBuild = build) {
    const app = path.join(root, "accepted-controller/Farol.app");
    const directory = path.join(app, "Contents/Resources/app");
    await fs.mkdir(directory, { recursive: true });
    await fs.mkdir(path.join(slot, "Contents/Resources/app"), {
      recursive: true,
    });
    await fs.writeFile(
      path.join(slot, "Contents/Resources/app/build-identity.json"),
      JSON.stringify(originalBuild),
      { mode: 0o644 },
    );
    held = await acquirePromotionLease(
      userData,
      "supervisor-fixture",
      "promotion",
    );
    expect(held).not.toBeNull();
    const state = await fs.stat(path.join(userData, "farol-state"), {
      bigint: true,
    });
    const original = {
      pid: 4001,
      processStart: "real-selected-start-fixture",
      startedAt: "2026-09-30T01:00:00.000Z",
    };
    const proof = {
      ...original,
      quitDigest: "a".repeat(64),
      stateIdentity: {
        device: state.dev.toString(),
        inode: state.ino.toString(),
      },
    };
    const observeClosed = vi.fn(async () => proof);
    // The supervised controller executes the accepted TARGET package's Go
    // helper: its declaration and canonical build identity, not the source's.
    const controllerBuild = {
      ...build,
      version: "0.3.0-owner.beta.1",
      buildVersion: "18",
      sourceCommit: "3".repeat(40),
    };
    controllerBuild.buildId = createHash("sha256")
      .update(canonicalBuildIdentityPayload(controllerBuild))
      .digest("hex");
    return {
      directory,
      userData,
      goCoreArtifact: compiledFor(controllerBuild),
      goCoreBuild: controllerBuild,
      localArchive: { path: path.join(root, "selected.zip"), manifest },
      copyApp: mocks.copyApp,
      removeDirectory: (directory: string, force: boolean) =>
        fs.rm(directory, { recursive: true, force }),
      publish: vi.fn(),
      predecessor: { original, requestQuit: vi.fn(), observeClosed },
      lease: held!,
      resources: { app, verify: vi.fn(async () => true) },
      observeHelper: vi.fn(),
    };
  }
  async function beta3Selected() {
    const predecessorBuild = {
      ...build,
      version: "0.2.0-owner.beta.3",
      buildVersion: "17",
      sourceCommit: "24cc7c32f12f2633156efef40c91ea0817109a4c",
    };
    predecessorBuild.buildId = createHash("sha256")
      .update(canonicalBuildIdentityPayload(predecessorBuild))
      .digest("hex");
    const input = await selected(predecessorBuild);
    const readiness = {
      visited: false,
      skipped: false,
      configured: false,
      reachable: "unknown",
      verified: null,
      needsAction: null,
      unavailable: null,
      outcomeUnknown: false,
    };
    const settings = ProductSettingsSchema.parse({
      schema: 1,
      revision: 1,
      general: {
        openAtLaunch: "settings",
        sidebarDefault: "full",
        activityDetail: "summary",
      },
      computer: {
        computerId: "00000000-0000-4000-8000-000000000001",
        generation: 1,
        name: "Fixture",
        workspaces: [],
      },
      setup: Object.fromEntries(
        ["chatgpt", "computer", "connect", "hosts", "verify"].map((key) => [
          key,
          readiness,
        ]),
      ),
    });
    writeSettings(path.join(userData, "farol-state"), settings);
    const file = path.join(userData, "farol-state/config.json");
    return {
      input: {
        ...input,
        preservedSettingsSha256: createHash("sha256")
          .update(await fs.readFile(file))
          .digest("hex"),
      },
      settings,
      file,
      predecessorBuild,
    };
  }

  it("binds the exact compatible beta3 Settings bytes preserved by the closed-pair owner", async () => {
    const f = await beta3Selected();
    const before = await fs.readFile(f.file);
    const request = vi.fn();
    const controller = await createSupervisedInstalledUpdateRuntime({
      ...f.input,
      // Not part of this route's options: the app is closed, so is its core.
      ...{ updateCore: { request } },
    });
    expect(controller).toBeInstanceOf(InstalledUpdater);
    expect(request).not.toHaveBeenCalled();
    expect(await fs.readFile(f.file)).toEqual(before);
    expect(mocks.helper).not.toHaveBeenCalled();
    await controller!.close();
  });

  it.each([
    "Home",
    "changed-bytes",
    "missing-preservation",
    "notes",
    "null-ready",
    "null-last-update",
  ])(
    "refuses original beta3 state %s without helper dispatch",
    async (kind) => {
      const f = await beta3Selected();
      if (kind === "Home") {
        f.settings.general.openAtLaunch = "home";
        writeSettings(path.dirname(f.file), f.settings);
        f.input.preservedSettingsSha256 = createHash("sha256")
          .update(await fs.readFile(f.file))
          .digest("hex");
      }
      if (kind === "changed-bytes") await fs.appendFile(f.file, " ");
      if (kind === "missing-preservation") f.input.preservedSettingsSha256 = "";
      if (kind === "notes") {
        await fs.mkdir(path.dirname(ready), { mode: 0o700 });
        await fs.writeFile(
          ready,
          JSON.stringify({
            schema: "farol.ready-update/1",
            handle: path.join(root, "retained.zip"),
            manifest,
            operation: null,
            notes: "new-reader-only",
          }),
          { mode: 0o600 },
        );
      }
      if (kind === "null-ready" || kind === "null-last-update") {
        // A present record holding JSON null is present, not absent.
        await fs.mkdir(path.dirname(ready), { mode: 0o700 });
        await fs.writeFile(
          path.join(
            path.dirname(ready),
            kind === "null-ready" ? "ready.json" : "last-update.json",
          ),
          "null\n",
          { mode: 0o600 },
        );
      }
      expect(await createSupervisedInstalledUpdateRuntime(f.input)).toBeNull();
      expect(mocks.helper).not.toHaveBeenCalled();
      expect(mocks.importLocal).not.toHaveBeenCalled();
    },
  );

  it("refuses changed Settings at final admission without dispatching the helper", async () => {
    const f = await beta3Selected();
    const measured = {
      ...source,
      version: f.predecessorBuild.version,
      buildId: f.predecessorBuild.buildId,
    };
    const oldReceipt = JSON.parse(
      await fs.readFile(slot + ".receipt.json", "utf8"),
    );
    await fs.writeFile(
      slot + ".receipt.json",
      JSON.stringify({
        ...oldReceipt,
        version: measured.version,
        sourceCommit: f.predecessorBuild.sourceCommit,
      }),
      { mode: 0o600 },
    );
    mocks.exec.mockImplementation(async (_file: unknown, args: string[]) => ({
      stdout: JSON.stringify(
        args[0]!.endsWith("update-obligations.mjs")
          ? {
              drained: true,
              obligationCount: 0,
              unreadableCount: 0,
              changedCount: 0,
            }
          : measured,
      ),
    }));
    const next = {
      ...manifest,
      version: "0.2.0-owner.beta.5",
      buildVersion: "19",
      archiveName: "Farol-0.2.0-owner.beta.5-darwin-arm64.zip",
    };
    f.input.localArchive.manifest = next;
    mocks.verify.mockResolvedValue({
      ok: true,
      value: {
        identity: { ...next, updateChannel: "github-owner-beta" },
        stagedAppPath: staging,
        stagingRoot: path.dirname(staging),
      },
    });
    const controller = await createSupervisedInstalledUpdateRuntime(f.input);
    expect(controller).not.toBeNull();
    await controller!.initialize();
    await controller!.prepareLocal();
    expect(controller!.snapshot().phase).toBe("ready");
    const changed = {
      ...f.settings,
      revision: f.settings.revision + 1,
      general: { ...f.settings.general, openAtLaunch: "home" as const },
    };
    writeSettings(path.dirname(f.file), changed);
    const refusedBytes = await fs.readFile(f.file);
    await controller!.restart();
    expect(controller!.snapshot()).toMatchObject({
      phase: "ready",
      blockedBy: "UPDATE_SUPERVISOR_UNCONFIRMED",
    });
    expect(mocks.helper).not.toHaveBeenCalled();
    expect(JSON.parse(await fs.readFile(ready, "utf8")).operation).toBeNull();
    expect(await fs.readFile(f.file)).toEqual(refusedBytes);
    await controller!.close();
  });

  it("uses the measured installed build, retained archive and original closed lifetime", async () => {
    const input = await selected();
    const originalOperation = {
      pid: 123,
      operationId: "fixture",
      completion: new Promise(() => undefined),
      observe: () => ({}),
    };
    mocks.helper.mockImplementation(async (_path, _request, launch) => {
      await launch.recordSpawn(originalOperation);
      await launch.promotionLease.release();
      return { status: "continued", operation: originalOperation };
    });
    const controller = await createSupervisedInstalledUpdateRuntime(input);
    expect(controller).not.toBeNull();
    await controller!.initialize();
    await controller!.prepareLocal();
    expect(controller!.snapshot().phase).toBe("ready");
    // The archive producer is this controller; it must not impersonate the
    // closed predecessor when the existing download intent is persisted.
    expect(mocks.captureStart).toHaveBeenCalledWith(process.pid);
    mocks.captureStart.mockClear();
    await controller!.restart();
    expect(controller!.snapshot().phase).toBe("applying");
    const request = mocks.helper.mock.calls[0]![1];
    expect(request).toMatchObject({
      action: "apply",
      relaunch: false,
      pid: 4001,
      processStart: input.predecessor.original.processStart,
      source,
      target,
      predecessor: {
        kind: "confirmed_closed",
        startedAt: input.predecessor.original.startedAt,
        lastQuitSha256: "a".repeat(64),
      },
    });
    // The closed helper is the accepted TARGET package's attested Go binary,
    // measured in the controller-verified resources, over the transferred lease.
    expect(mocks.helper.mock.calls[0]![0]).toMatchObject({
      kind: "go",
      helper: {
        buildId: input.goCoreBuild.buildId,
        qualify: expect.any(Function),
      },
    });
    expect(mocks.helper.mock.calls[0]![2].promotionLease).toBeDefined();
    expect(mocks.goAdapter).toHaveBeenLastCalledWith(
      expect.objectContaining({
        build: input.goCoreBuild,
        directory: input.directory,
      }),
    );
    expect(mocks.captureExecution).not.toHaveBeenCalled();
    expect(input.observeHelper).toHaveBeenCalledExactlyOnceWith(
      originalOperation,
    );
    expect(mocks.captureStart).not.toHaveBeenCalledWith(process.pid);
    expect(
      mocks.exec.mock.calls
        .filter((call) => call[1][0].endsWith("update-obligations.mjs"))
        .every((call) => call[1][2] === "4001"),
    ).toBe(true);
    expect(input.predecessor.requestQuit).not.toHaveBeenCalled();
    expect(quit).not.toHaveBeenCalled();
    expect(JSON.parse(await fs.readFile(ready, "utf8"))).toMatchObject({
      operation: { source, target },
      helper: { pid: 123 },
    });
    await controller!.close();
  });

  describe("first-launch adoption is never part of the supervised workflow", () => {
    const adopted = () =>
      path.join(userData, "installed-updates/adopted-baseline.json");
    const publishedBuild = () => ({
      ...manifest,
      version: build.version,
      buildVersion: build.buildVersion!,
      buildId: build.buildId,
      sourceCommit: build.sourceCommit,
      sourceTreeDigest: build.sourceTreeDigest,
      artifactSha256: source.digest,
      archiveName: `Farol-${build.version}-darwin-arm64.zip`,
    });
    async function withoutReceipt() {
      await fs.rm(slot + ".receipt.json");
      mocks.find.mockResolvedValue({ ok: true, value: publishedBuild() });
      const { localArchive: _local, ...input } = await selected();
      return input;
    }

    it("reports an unconfirmed source without a lookup or a record when there is no receipt", async () => {
      const input = await withoutReceipt();
      const controller = (await createSupervisedInstalledUpdateRuntime(input))!;
      await controller.initialize();
      await controller.check(true);
      expect(controller.snapshot()).toMatchObject({
        phase: "failed",
        code: "UPDATE_SOURCE_IDENTITY_UNCONFIRMED",
      });
      expect(mocks.find).not.toHaveBeenCalled();
      expect(mocks.discover).not.toHaveBeenCalled();
      await expect(fs.lstat(adopted())).rejects.toMatchObject({
        code: "ENOENT",
      });
      await controller.close();
    });

    it("does not use a valid adopted record and leaves its bytes untouched", async () => {
      const input = await withoutReceipt();
      await fs.mkdir(path.dirname(adopted()), { mode: 0o700 });
      await fs.writeFile(
        adopted(),
        `${JSON.stringify({
          schema: "farol.adopted-baseline/1",
          slot,
          userData,
          manifest: publishedBuild(),
          adoptedAt: "2026-10-21T00:00:00.000Z",
        })}\n`,
        { mode: 0o600 },
      );
      const bytes = await fs.readFile(adopted());
      const inode = (await fs.lstat(adopted())).ino;
      const controller = (await createSupervisedInstalledUpdateRuntime(input))!;
      await controller.initialize();
      await controller.check(true);
      expect(controller.snapshot()).toMatchObject({
        phase: "failed",
        code: "UPDATE_SOURCE_IDENTITY_UNCONFIRMED",
      });
      expect(mocks.find).not.toHaveBeenCalled();
      expect(mocks.discover).not.toHaveBeenCalled();
      expect(await fs.readFile(adopted())).toEqual(bytes);
      expect((await fs.lstat(adopted())).ino).toBe(inode);
      await controller.close();
    });
  });

  // The supervised controller never runs the extraction reclaim, so a stage its
  // own call created and settled is cleaned up on that call's own proof.
  describe("a supervised preparation that fails with a known result cleans its own stage", () => {
    const pendingFile = () =>
      path.join(userData, "installed-updates/download-pending.json");
    const stages = async () =>
      (await fs.readdir(path.join(userData, "installed-updates"))).filter(
        (name) => /^download-[0-9a-f]{32}(\.removing)?$/u.test(name),
      );
    // A known failure may retire only the still-held stage through the helper.
    describe("failed local import retirement", () => {
      const exists = (file: string) =>
        fs.lstat(file).then(
          () => true,
          () => false,
        );
      it.each([
        "failure",
        "replacement",
        "lost reply",
        "new intent",
        "lost after settle",
      ] as const)(
        "keeps the original and pending evidence after a %s at the handoff",
        async (kind) => {
          mocks.importLocal.mockResolvedValue({
            ok: false,
            kind: "archive_download_failed",
            certainty: "known",
          });
          const retire = mocks.retireLocalDownload.getMockImplementation()!;
          let stage = "";
          let pending: Buffer | undefined;
          mocks.retireLocalDownload.mockImplementationOnce(
            async (go, held, directory, digest) => {
              stage = directory;
              pending = await fs.readFile(pendingFile());
              expect(digest).toBe(
                createHash("sha256").update(pending).digest("hex"),
              );
              const original = fstatSync(held.fd, { bigint: true });
              const named = await fs.lstat(directory, { bigint: true });
              expect([original.dev, original.ino]).toEqual([
                named.dev,
                named.ino,
              ]);
              if (kind === "replacement") {
                await fs.rename(stage, `${stage}.away`);
                await fs.mkdir(stage, { mode: 0o700 });
                await fs.writeFile(path.join(stage, "sentinel"), "keep");
                return retire(go, held, directory, digest);
              }
              if (kind === "lost reply") await fs.rmdir(directory);
              if (kind === "lost after settle" || kind === "new intent") {
                await retire(go, held, directory, digest);
                if (kind === "new intent") {
                  pending = Buffer.from("other producer");
                  await fs.writeFile(pendingFile(), pending);
                  return;
                }
              }
              throw new Error("fixture lost retirement result");
            },
          );
          const removeDirectory = vi.fn(async () => {
            throw new Error("desktop must not remove stage");
          });
          const controller = (await createSupervisedInstalledUpdateRuntime({
            ...(await selected()),
            removeDirectory,
          }))!;
          await controller.initialize();
          await controller.prepareLocal();
          expect(stage).not.toBe("");
          expect(controller.snapshot()).toMatchObject({
            phase: "failed",
            recoveryRequired: true,
          });
          if (kind === "lost after settle")
            expect(await exists(pendingFile())).toBe(false);
          else expect(await fs.readFile(pendingFile())).toEqual(pending);
          if (kind === "replacement") {
            expect(
              await fs.readFile(path.join(stage, "sentinel"), "utf8"),
            ).toBe("keep");
            expect(await exists(`${stage}.away`)).toBe(true);
          } else expect(await exists(stage)).toBe(kind === "failure");
          await controller.prepareLocal();
          await controller.restart();
          expect(mocks.retireLocalDownload).toHaveBeenCalledTimes(1);
          expect(mocks.helper).not.toHaveBeenCalled();
          expect(removeDirectory).not.toHaveBeenCalled();
          if (kind === "lost after settle")
            expect(await exists(pendingFile())).toBe(false);
          else expect(await fs.readFile(pendingFile())).toEqual(pending);
          await controller.close();
        },
      );
    });

    it("keeps a replaced pending record after verified Ready and reports an unknown settlement", async () => {
      let replacement: Buffer | undefined;
      let savedReady: Buffer | undefined;
      mocks.discardPackage.mockImplementationOnce(async () => {
        savedReady = await fs.readFile(ready);
        replacement = Buffer.concat([
          await fs.readFile(pendingFile()),
          Buffer.from(" "),
        ]);
        await fs.writeFile(pendingFile(), replacement);
      });
      const removeDirectory = vi.fn(async () => {
        throw new Error("desktop must not remove stage");
      });
      const controller = (await createSupervisedInstalledUpdateRuntime({
        ...(await selected()),
        removeDirectory,
      }))!;
      await controller.initialize();
      await controller.prepareLocal();
      expect(savedReady).toBeDefined();
      expect(await fs.readFile(ready)).toEqual(savedReady);
      expect(await fs.readFile(pendingFile())).toEqual(replacement);
      expect(controller.snapshot()).toMatchObject({
        phase: "failed",
        recoveryRequired: true,
      });
      expect(mocks.settleLocalDownload).toHaveBeenCalledTimes(1);
      await controller.prepareLocal();
      await controller.restart();
      expect(mocks.settleLocalDownload).toHaveBeenCalledTimes(1);
      expect(mocks.helper).not.toHaveBeenCalled();
      expect(removeDirectory).not.toHaveBeenCalled();
      expect(await fs.readFile(pendingFile())).toEqual(replacement);
      await controller.close();
    });

    it.each([false, true])(
      "preserves the original Ready when pending changes during verification, replacing=%s",
      async (replacing) => {
        const controller = (await createSupervisedInstalledUpdateRuntime(
          await selected(),
        ))!;
        await controller.initialize();
        let original: Buffer | undefined;
        if (replacing) {
          await controller.prepareLocal();
          expect(controller.snapshot().phase).toBe("ready");
          original = await fs.readFile(ready);
        }
        const verify = mocks.verify.getMockImplementation()!;
        let replacement: Buffer | undefined;
        mocks.verify.mockImplementationOnce(async (...args) => {
          replacement = Buffer.concat([
            await fs.readFile(pendingFile()),
            Buffer.from(" "),
          ]);
          await fs.writeFile(pendingFile(), replacement);
          return verify(...args);
        });
        await controller.prepareLocal(replacing ? manifest.buildId : undefined);
        expect(replacement).toBeDefined();
        expect(await fs.readFile(pendingFile())).toEqual(replacement);
        if (original) expect(await fs.readFile(ready)).toEqual(original);
        else
          await expect(fs.lstat(ready)).rejects.toMatchObject({
            code: "ENOENT",
          });
        expect(controller.snapshot()).toMatchObject({
          phase: "failed",
          recoveryRequired: true,
        });
        expect(mocks.helper).not.toHaveBeenCalled();
        await controller.close();
      },
    );

    it("keeps replaced pending bytes before verifying or discarding a prior producer's Ready", async () => {
      const input = await selected();
      mocks.settleLocalDownload.mockRejectedValueOnce(
        new Error("fixture lost settlement"),
      );
      const first = (await createSupervisedInstalledUpdateRuntime(input))!;
      await first.initialize();
      await first.prepareLocal();
      const originalPending = await fs.readFile(pendingFile());
      const originalReady = await fs.readFile(ready);
      expect(JSON.parse(originalPending.toString()).download.id).toBe(
        JSON.parse(originalReady.toString()).downloadId,
      );
      await first.close();
      const replacement = Buffer.concat([originalPending, Buffer.from(" ")]);
      mocks.verify.mockClear();
      mocks.discardPackage.mockClear();
      const open = fs.open.bind(fs);
      let replaced = false;
      vi.spyOn(fs, "open").mockImplementation(async (...args) => {
        if (!replaced && args[0] === ready) {
          await fs.writeFile(pendingFile(), replacement);
          replaced = true;
        }
        return open(...args);
      });
      await releasePromotionLease(input.lease);
      held = null;
      const second = (await createSupervisedInstalledUpdateRuntime(
        await selected(),
      ))!;
      await second.initialize();
      expect(replaced).toBe(true);
      expect(mocks.verify).not.toHaveBeenCalled();
      expect(mocks.discardPackage).not.toHaveBeenCalled();
      expect(mocks.settleLocalDownload).toHaveBeenCalledTimes(1);
      expect(await fs.readFile(pendingFile())).toEqual(replacement);
      expect(await fs.readFile(ready)).toEqual(originalReady);
      expect(second.snapshot()).toMatchObject({
        phase: "failed",
        recoveryRequired: true,
      });
      expect(mocks.helper).not.toHaveBeenCalled();
      await second.close();
    });

    const knownFailures: [string, () => void, string][] = [
      [
        "an import checksum mismatch",
        () =>
          mocks.importLocal.mockResolvedValue({
            ok: true,
            value: {
              handle: path.join(root, "local-archive.zip"),
              size: manifest.archiveSize,
              sha256: "0".repeat(64),
            },
          }),
        "UPDATE_CHECKSUM_MISMATCH",
      ],
      [
        "a known verification failure",
        () =>
          mocks.verify.mockResolvedValue({
            ok: false,
            kind: "stage_unavailable",
            reason: "stage_capacity",
            certainty: "known",
          }),
        "UPDATE_STAGE_UNAVAILABLE",
      ],
    ];
    it.each(knownFailures)(
      "after %s, removes the stage and the intent with no recovery fence",
      async (_name, arrange, code) => {
        arrange();
        const input = await selected();
        const controller = await createSupervisedInstalledUpdateRuntime(input);
        await controller!.initialize();
        await controller!.prepareLocal();
        expect(controller!.snapshot()).toMatchObject({
          phase: "failed",
          code,
          recoveryRequired: false,
        });
        await expect(fs.lstat(pendingFile())).rejects.toMatchObject({
          code: "ENOENT",
        });
        expect(await stages()).toEqual([]);
        await expect(fs.lstat(ready)).rejects.toMatchObject({ code: "ENOENT" });
        expect(mocks.helper).not.toHaveBeenCalled();
        await controller!.close();
      },
    );
    it("takes no unsigned package once a team is pinned", async () => {
      const input = await selected();
      mocks.team = signedCases.team;
      try {
        const controller = await createSupervisedInstalledUpdateRuntime(input);
        await controller!.initialize();
        await controller!.prepareLocal();
        expect(controller!.snapshot()).toMatchObject({
          phase: "failed",
          code: "UPDATE_PACKAGE_MISMATCH",
        });
        expect(await stages()).toEqual([]);
        await expect(fs.lstat(ready)).rejects.toMatchObject({ code: "ENOENT" });
        expect(mocks.helper).not.toHaveBeenCalled();
        await controller!.close();
      } finally {
        mocks.team = undefined;
      }
    });
    it("keeps the original Ready when a replacing preparation fails with a known result", async () => {
      const input = await selected();
      const controller = await createSupervisedInstalledUpdateRuntime(input);
      await controller!.initialize();
      await controller!.prepareLocal();
      expect(controller!.snapshot().phase).toBe("ready");
      const original = await fs.readFile(ready);
      mocks.importLocal.mockResolvedValueOnce({
        ok: true,
        value: {
          handle: path.join(root, "local-archive.zip"),
          size: manifest.archiveSize,
          sha256: "0".repeat(64),
        },
      });
      await controller!.prepareLocal(manifest.buildId);
      expect(controller!.snapshot()).toMatchObject({
        phase: "ready",
        blockedBy: "UPDATE_CHECKSUM_MISMATCH",
      });
      expect(await fs.readFile(ready)).toEqual(original);
      await expect(fs.lstat(pendingFile())).rejects.toMatchObject({
        code: "ENOENT",
      });
      // Only the original Ready's own stage is left.
      expect(await stages()).toEqual([
        `download-${JSON.parse(original.toString()).downloadId}`,
      ]);
      await controller!.close();
    });
    // The verifier refuses a parent that already holds two extractions. A
    // download's parent is new, so what older work left cannot fail it.
    it("verifies every download in a new directory of its own", async () => {
      const input = await selected();
      const updates = path.join(userData, "installed-updates");
      await fs.mkdir(updates, { recursive: true, mode: 0o700 });
      for (const name of [
        "farol-update-verify-aaaaaa",
        "farol-update-verify-bbbbbb",
      ])
        await fs.mkdir(path.join(updates, name), { mode: 0o700 });
      let parent = "";
      mocks.verify.mockImplementationOnce(async () => {
        parent = mocks.stagingParents.at(-1)!;
        expect(await fs.readdir(parent)).toEqual([]);
        return { ok: false, kind: "network_failure", certainty: "known" };
      });
      const controller = await createSupervisedInstalledUpdateRuntime(input);
      await controller!.initialize();
      await controller!.prepareLocal();
      expect(path.dirname(parent)).toBe(updates);
      expect(path.basename(parent)).toMatch(/^download-[0-9a-f]{32}$/u);
      await controller!.close();
    });
    it("says the disk is full when the Ready record finds it so", async () => {
      const input = await selected();
      const open = fs.open.bind(fs);
      const spy = vi.spyOn(fs, "open").mockImplementation(async (...args) => {
        if (String(args[0]).startsWith(`${ready}.`))
          throw Object.assign(new Error("disk full"), { code: "ENOSPC" });
        return open(...args);
      });
      const controller = await createSupervisedInstalledUpdateRuntime(input);
      await controller!.initialize();
      await controller!.prepareLocal();
      spy.mockRestore();
      expect(controller!.snapshot()).toMatchObject({
        phase: "failed",
        code: "UPDATE_DISK_FULL",
        recoveryRequired: false,
      });
      await expect(fs.lstat(pendingFile())).rejects.toMatchObject({
        code: "ENOENT",
      });
      await controller!.close();
    });
    it("after a failed Ready write with confirmed absence, removes the stage and the intent", async () => {
      const input = await selected();
      const rename = fs.rename.bind(fs);
      const spy = vi
        .spyOn(fs, "rename")
        .mockImplementation(async (from, to) => {
          if (to === ready) throw new Error("fixture ready commit failure");
          return rename(from, to);
        });
      const controller = await createSupervisedInstalledUpdateRuntime(input);
      await controller!.initialize();
      await controller!.prepareLocal();
      spy.mockRestore();
      expect(controller!.snapshot()).toMatchObject({
        phase: "failed",
        code: "UPDATE_READY_PERSIST_FAILED",
        recoveryRequired: false,
      });
      await expect(fs.lstat(pendingFile())).rejects.toMatchObject({
        code: "ENOENT",
      });
      expect(await stages()).toEqual([]);
      await expect(fs.lstat(ready)).rejects.toMatchObject({ code: "ENOENT" });
      await controller!.close();
    });
    it("neither reclaims nor fences beside a kept extraction, so the Ready update stands", async () => {
      const input = await selected();
      const extraction = path.join(
        userData,
        "installed-updates",
        "farol-update-verify-kept",
      );
      await fs.mkdir(extraction, { recursive: true, mode: 0o700 });
      await fs.chmod(extraction, 0o700);
      await fs.chmod(path.join(userData, "installed-updates"), 0o700);
      await fs.writeFile(
        path.join(extraction, "lease.json"),
        JSON.stringify({
          schema: "farol.update-extraction-lease/1",
          ownerPid: 4242,
          ownerProcessStart: "Fri Nov 20 10:00:00 2026",
          ownerStartedAtMs: Date.parse("Fri Nov 20 10:00:00 2026"),
          handle: path.join(userData, "installed-updates/archive.zip"),
          zone: null,
          phase: "spawning",
          createdAt: Date.now() - 7_200_000,
          updatedAt: Date.now() - 3_600_000,
          children: [],
        }),
        { mode: 0o600 },
      );
      const controller = await createSupervisedInstalledUpdateRuntime(input);
      await controller!.initialize();
      await controller!.prepareLocal();
      expect(controller!.snapshot().phase).toBe("ready");
      expect(mocks.verify).toHaveBeenCalledTimes(1);
      await expect(fs.lstat(extraction)).resolves.toBeDefined();
      await controller!.close();
    });
    it("keeps the stage and the fence when the verifier outcome is unknown", async () => {
      mocks.verify.mockResolvedValue({
        ok: false,
        kind: "interrupted",
        reason: "stage_cleanup",
        certainty: "unknown",
      });
      const input = await selected();
      const controller = await createSupervisedInstalledUpdateRuntime(input);
      await controller!.initialize();
      await controller!.prepareLocal();
      expect(controller!.snapshot()).toMatchObject({
        phase: "failed",
        code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
        recoveryRequired: true,
      });
      await expect(fs.lstat(pendingFile())).resolves.toBeDefined();
      expect(await stages()).toHaveLength(1);
      await controller!.close();
    });
  });

  // Without an engine nobody judges an extraction, so only a stage that cannot
  // hold one goes. The engine of the next ordinary start settles the rest.
  describe("a download that an earlier process left, found by the supervised route", () => {
    const id = "7".repeat(32);
    const updates = () => path.join(userData, "installed-updates");
    const stage = () => path.join(updates(), `download-${id}`);
    const tombstone = () => `${stage()}.removing`;
    const pendingFile = () => path.join(updates(), "download-pending.json");
    const folder = async (name: string) => {
      await fs.mkdir(name, { mode: 0o700 });
      const { dev, ino, birthtimeNs } = await fs.lstat(name, { bigint: true });
      return {
        dev: String(dev),
        ino: String(ino),
        birthtimeNs: String(birthtimeNs),
      };
    };
    async function left(
      arrange: () => Promise<object | undefined>,
      phase: string | undefined = "downloading",
    ) {
      await fs.mkdir(updates(), { recursive: true, mode: 0o700 });
      const identity = await arrange();
      const intent = {
        schema: "farol.update-download-intent/1",
        buildId: manifest.buildId,
        archiveSha256: manifest.archiveSha256,
        download: {
          ...(phase ? { phase } : {}),
          id,
          producer: { pid: 4100, processStart: "fixture-start" },
          ...(identity ? { identity } : {}),
        },
      };
      await fs.writeFile(pendingFile(), JSON.stringify(intent), {
        mode: 0o600,
      });
      return intent;
    }
    const ended = async () => {
      throw { code: 1, stdout: "", stderr: "" };
    };
    async function start(ps: () => Promise<unknown> = ended) {
      const native = mocks.exec.getMockImplementation()!;
      mocks.exec.mockImplementation((file: string, args: string[]) =>
        file === "/bin/ps" ? ps() : native(file, args),
      );
      const controller = await createSupervisedInstalledUpdateRuntime(
        await selected(),
      );
      await controller!.initialize();
      const view = controller!.snapshot();
      await controller!.close();
      expect(mocks.importLocal).not.toHaveBeenCalled();
      expect(mocks.helper).not.toHaveBeenCalled();
      return view;
    }
    it.each([
      ".ready-exchange",
      ".retiring-interrupted",
      ".retiring-record-fixture",
    ])("blocks startup on unresolved %s", async (name) => {
      await left(async () => another);
      const file = path.join(updates(), name);
      await fs.writeFile(file, "held", { mode: 0o600 });
      expect(await start()).toMatchObject({
        phase: "failed",
        recoveryRequired: true,
      });
      expect(await fs.readFile(file, "utf8")).toBe("held");
      expect(mocks.retireInterruptedDownload).not.toHaveBeenCalled();
    });
    const listed = async () => (await fs.readdir(updates())).sort();
    const another = { dev: "1", ino: "2", birthtimeNs: "3" };
    const unrecorded = async () => {
      await folder(stage());
      return undefined;
    };

    it.each([
      ["a stage that is gone", async () => another],
      ["an empty stage that was never recorded", unrecorded],
    ])("settles %s and remembers it", async (_name, arrange) => {
      const intent = await left(arrange);
      expect(await start()).toMatchObject({
        phase: "failed",
        code: "UPDATE_DOWNLOAD_INTERRUPTED",
        recoveryRequired: false,
      });
      expect(await listed()).toEqual([
        "last-interrupted-download.json",
        "notice-preferences.json",
      ]);
      expect(
        JSON.parse(
          await fs.readFile(
            path.join(updates(), "last-interrupted-download.json"),
            "utf8",
          ),
        ),
      ).toMatchObject({ intent, outcome: "producer-ended-stage-removed" });
    });

    it("keeps a substituted pending intent when the interruption receipt is written", async () => {
      const intent = await left(async () => another);
      const replacement = JSON.stringify({ ...intent, buildId: "replacement" });
      const receipt = path.join(updates(), "last-interrupted-download.json");
      const rename = fs.rename.bind(fs);
      let replaced = false;
      vi.spyOn(fs, "rename").mockImplementation(async (from, to) => {
        await rename(from, to);
        if (to === receipt) {
          await fs.writeFile(pendingFile(), replacement, { mode: 0o600 });
          replaced = true;
        }
      });
      expect(await start()).toMatchObject({
        phase: "failed",
        code: "UPDATE_DOWNLOAD_STAGE_CHANGED",
        recoveryRequired: true,
      });
      expect(replaced).toBe(true);
      expect(await fs.readFile(pendingFile(), "utf8")).toBe(replacement);
    });

    it.each<[string, () => Promise<object | undefined>, string]>([
      [
        "a stage of an earlier process",
        () => folder(stage()),
        "UPDATE_DOWNLOAD_EXTRACTION_UNCONFIRMED",
      ],
      [
        "a stage that was half removed",
        () => folder(tombstone()),
        "UPDATE_DOWNLOAD_EXTRACTION_UNCONFIRMED",
      ],
      [
        "another folder at the name of the stage",
        async () => {
          await folder(stage());
          return another;
        },
        "UPDATE_DOWNLOAD_STAGE_CHANGED",
      ],
      [
        "another folder at the name of a removal",
        async () => {
          await folder(tombstone());
          return another;
        },
        "UPDATE_DOWNLOAD_STAGE_DISPLACED",
      ],
      [
        "a stage with contents that was never recorded",
        async () => {
          await unrecorded();
          await fs.writeFile(path.join(stage(), "unclaimed"), "keep");
          return undefined;
        },
        "UPDATE_STAGING_OUTCOME_UNKNOWN",
      ],
    ])("keeps %s with its record", async (_name, arrange, code) => {
      await left(arrange);
      const before = await listed();
      expect(await start()).toMatchObject({
        phase: "failed",
        code,
        recoveryRequired: true,
      });
      expect(await listed()).toEqual(before);
    });

    it.each<[string, string | undefined, () => Promise<unknown>]>([
      [
        "whose producer is at work",
        "downloading",
        async () => ({ stdout: "fixture-start\n", stderr: "" }),
      ],
      [
        "whose producer cannot be observed",
        "verifying",
        async () => {
          throw { code: "EPERM" };
        },
      ],
      ["that names no phase", undefined, ended],
    ])("keeps an empty stage %s", async (_name, phase, ps) => {
      await left(unrecorded, phase ?? "");
      const before = await listed();
      expect(await start(ps)).toMatchObject({
        phase: "failed",
        code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
        recoveryRequired: true,
      });
      expect(await listed()).toEqual(before);
    });
  });

  it("refuses a supervised package without a Go declaration before any helper", async () => {
    const { goCoreArtifact: _omitted, ...input } = await selected();
    const controller = await createSupervisedInstalledUpdateRuntime(input);
    expect(controller).not.toBeNull();
    await controller!.initialize();
    await controller!.prepareLocal();
    await controller!.restart();
    expect(controller!.snapshot()).toMatchObject({
      phase: "failed",
      code: "UPDATE_HELPER_GO_CORE_REQUIRED",
      recoveryRequired: false,
    });
    expect(mocks.importLocal).not.toHaveBeenCalled();
    expect(mocks.verify).not.toHaveBeenCalled();
    expect(
      (await fs.readdir(path.join(userData, "installed-updates"))).filter(
        (name) => name.startsWith("download-"),
      ),
    ).toEqual([]);
    expect(mocks.helper).not.toHaveBeenCalled();
    expect(mocks.publishBinding).not.toHaveBeenCalled();
    expect(JSON.stringify(mocks.exec.mock.calls)).not.toMatch(/python/u);
    await controller!.close();
  });

  it("refuses a target build that is not a canonical identity", async () => {
    const input = await selected();
    expect(
      await createSupervisedInstalledUpdateRuntime({
        ...input,
        goCoreBuild: { ...input.goCoreBuild, buildId: "0".repeat(64) },
      }),
    ).toBeNull();
  });

  it.each(["verified", "launch_requested", "completed"])(
    "admits only a closed supervised helper terminal: %s",
    async (phase) => {
      const input = await selected();
      const result = {
        code: 0,
        signal: null,
        protocolError: null,
        terminal: { phase, error: null },
      };
      const originalOperation = {
        pid: 123,
        operationId: "closed-terminal-fixture",
        completion: Promise.resolve(result),
        observe: () => ({}),
      };
      mocks.helper.mockImplementation(async (_path, _request, launch) => {
        await launch.recordSpawn(originalOperation);
        await launch.promotionLease.release();
        return { status: "terminal", operation: originalOperation, result };
      });
      const controller = await createSupervisedInstalledUpdateRuntime(input);
      await controller!.initialize();
      await controller!.prepareLocal();
      await controller!.restart();
      expect(controller!.snapshot()).toMatchObject(
        phase === "verified"
          ? { phase: "applying" }
          : {
              phase: "failed",
              code: "UPDATE_HANDOFF_UNKNOWN",
              recoveryRequired: true,
            },
      );
      expect(mocks.helper).toHaveBeenCalledTimes(1);
      expect(input.observeHelper).toHaveBeenCalledExactlyOnceWith(
        originalOperation,
      );
      expect(quit).not.toHaveBeenCalled();
      await controller!.close();
    },
  );

  it.each(["resources", "proof", "lease"])(
    "blocks changed %s before helper dispatch",
    async (boundary) => {
      const input = await selected();
      const controller = await createSupervisedInstalledUpdateRuntime(input);
      await controller!.initialize();
      await controller!.prepareLocal();
      expect(controller!.snapshot().phase).toBe("ready");
      if (boundary === "resources")
        input.resources.verify.mockResolvedValue(false);
      if (boundary === "proof")
        input.predecessor.observeClosed.mockImplementation(async () => {
          throw new Error("changed");
        });
      if (boundary === "lease") await releasePromotionLease(held!);
      await controller!.restart();
      expect(controller!.snapshot()).toMatchObject({
        phase: "ready",
        blockedBy: "UPDATE_SUPERVISOR_UNCONFIRMED",
      });
      const resourceChecks = input.resources.verify.mock.calls.length;
      const proofChecks = input.predecessor.observeClosed.mock.calls.length;
      await controller!.restart();
      expect(controller!.snapshot()).toMatchObject({
        phase: "ready",
        blockedBy: "UPDATE_SUPERVISOR_UNCONFIRMED",
      });
      expect(input.resources.verify).toHaveBeenCalledTimes(resourceChecks);
      expect(input.predecessor.observeClosed).toHaveBeenCalledTimes(
        proofChecks,
      );
      expect(mocks.helper).not.toHaveBeenCalled();
      await controller!.close();
    },
  );

  it("does not relax the ordinary installed-slot guard for a controller app", async () => {
    const input = await selected();
    expect(
      await createClassRuntime({
        ...options(),
        directory: input.directory,
      }),
    ).toBeNull();
    input.resources.verify.mockResolvedValue(false);
    expect(await createSupervisedInstalledUpdateRuntime(input)).toBeNull();
    expect(mocks.importLocal).not.toHaveBeenCalled();
    expect(mocks.helper).not.toHaveBeenCalled();
  });

  it("preserves an uncertain original helper and does not start a replacement", async () => {
    const input = await selected();
    const operation = {
      pid: 123,
      operationId: "original-unknown",
      completion: new Promise(() => undefined),
      observe: () => ({}),
    };
    mocks.helper.mockImplementation(async (_path, _request, launch) => {
      await launch.recordSpawn(operation);
      return {
        status: "outcome_unknown",
        reason: "promotion_lease_release_unknown",
        operation,
      };
    });
    const controller = await createSupervisedInstalledUpdateRuntime(input);
    await controller!.initialize();
    await controller!.prepareLocal();
    await controller!.restart();
    expect(controller!.snapshot()).toMatchObject({
      phase: "failed",
      code: "UPDATE_HANDOFF_UNKNOWN",
      recoveryRequired: true,
    });
    await controller!.restart();
    await controller!.prepareLocal();
    expect(mocks.helper).toHaveBeenCalledTimes(1);
    expect(input.observeHelper).toHaveBeenCalledExactlyOnceWith(operation);
    expect(JSON.parse(await fs.readFile(ready, "utf8"))).toMatchObject({
      operation: { source, target },
      helper: { pid: 123 },
    });
    await controller!.close();
  });

  it("retains the original helper before its identity observation can fail", async () => {
    const input = await selected();
    const operation = {
      pid: 123,
      operationId: "original-start-unknown",
      completion: new Promise(() => undefined),
      observe: () => ({}),
    };
    mocks.helper.mockImplementation(async (_path, _request, launch) => {
      try {
        await launch.recordSpawn(operation);
        throw new Error("fixture expected failed start observation");
      } catch {
        return {
          status: "outcome_unknown",
          reason: "spawn_record_unknown",
          operation,
        };
      }
    });
    const controller = await createSupervisedInstalledUpdateRuntime(input);
    await controller!.initialize();
    await controller!.prepareLocal();
    mocks.captureStart.mockImplementation(async (pid: number) => {
      if (pid === 123) {
        expect(input.observeHelper).toHaveBeenCalledExactlyOnceWith(operation);
        throw new Error("fixture original child start observation failed");
      }
      return "selected-start";
    });
    await controller!.restart();
    expect(controller!.snapshot()).toMatchObject({
      phase: "failed",
      code: "UPDATE_HANDOFF_UNKNOWN",
      recoveryRequired: true,
    });
    expect(input.observeHelper).toHaveBeenCalledExactlyOnceWith(operation);
    expect(JSON.parse(await fs.readFile(ready, "utf8"))).toMatchObject({
      helper: { pid: 123, processStart: null },
    });
    await controller!.restart();
    expect(mocks.helper).toHaveBeenCalledTimes(1);
    await controller!.close();
  });
});

describe("installed updater composition (disposable filesystem and mocked native/GitHub ports)", () => {
  async function completedOtaHistory() {
    const first = await prepared();
    await first.restart();
    const op = JSON.parse(await fs.readFile(ready, "utf8")).operation;
    const updateRoot = path.join(userData, "installed-updates");
    const journalFile = path.join(updateRoot, op.operationId, "journal.json");
    // Model an already completed OTA: the helper and installed build are
    // doubled, while the operation binding and state files use the fixture FS.
    await fs.writeFile(
      journalFile,
      JSON.stringify({
        schema: "farol.installed-update-journal/1",
        ...op,
        phase: "completed",
      }),
      { mode: 0o600 },
    );
    await fs.mkdir(path.join(updateRoot, op.operationId, "previous.app"));
    await first.close();
    mocks.exec.mockImplementation(async (file: string, args: string[]) => {
      if (file === "/bin/ps") throw { code: 1, stdout: "", stderr: "" };
      return {
        stdout: JSON.stringify(
          args[1]!.endsWith("previous.app") ? source : target,
        ),
      };
    });
    const updatedBuild = {
      ...build,
      version: manifest.version,
      buildVersion: manifest.buildVersion,
      buildId: manifest.buildId,
    };
    const updatedOptions = {
      ...options(),
      build: updatedBuild,
      goCoreArtifact: compiledFor(updatedBuild),
    };
    const updated = (await createClassRuntime(updatedOptions))!;
    await updated.initialize();
    expect(updated.snapshot()).toMatchObject({
      phase: "idle",
    });
    await updated.close();
    const receiptFile = path.join(updateRoot, "last-update.json");
    const receipt = JSON.parse(await fs.readFile(receiptFile, "utf8"));
    // Establish an unambiguous historic timestamp, independent of clock speed.
    await fs.writeFile(
      receiptFile,
      JSON.stringify({ ...receipt, observedAt: "2020-01-01T00:00:00.000Z" }),
      { mode: 0o600 },
    );
    return {
      updatedOptions,
      receiptFile,
      journalFile,
      receipt: await fs.readFile(receiptFile),
      journal: await fs.readFile(journalFile),
    };
  }

  // Which images go, and their removal, are Go's: apps/engine/modules/release,
  // infra/native/sweep. The desktop asks once for each, and only after a start.
  describe("the images of earlier versions", () => {
    const codexConfig = "/home/.codex/config.toml";
    const swept = (more: boolean, digest = false, kept: string[] = []) => ({
      more,
      digest,
      kept,
    });
    const asked = () =>
      mocks.sweep.mock.calls.map(([body]) => body as Record<string, unknown>);
    const settle = () => new Promise((resolve) => setTimeout(resolve, 50));

    it("go one call after another, with the digest once it is asked for", async () => {
      const { updatedOptions } = await completedOtaHistory();
      const said = vi.spyOn(console, "warn").mockImplementation(() => {});
      mocks.sweep
        .mockResolvedValueOnce(swept(true, true))
        .mockResolvedValueOnce(swept(true))
        .mockResolvedValueOnce(swept(true, false, ["one: in use"]))
        .mockResolvedValueOnce(swept(false));
      const updated = (await createClassRuntime({
        ...updatedOptions,
        codexConfig,
      }))!;
      await updated.initialize();
      await vi.waitFor(() => expect(mocks.sweep).toHaveBeenCalledTimes(4));
      await settle();
      const first = { codexConfig, buildId: manifest.buildId };
      const known = { ...first, digest: target.digest };
      expect(asked()).toEqual([first, known, known, known]);
      expect(said.mock.calls).toEqual([["App images kept: one: in use"]]);
      expect(updated.snapshot()).toMatchObject({ phase: "idle" });
      await updated.close();
    });

    it("measure nothing when nothing is there", async () => {
      const { updatedOptions } = await completedOtaHistory();
      let measured = -1;
      mocks.sweep.mockImplementation(async () => {
        measured = mocks.exec.mock.calls.length;
        return undefined;
      });
      const updated = (await createClassRuntime({
        ...updatedOptions,
        codexConfig,
      }))!;
      await updated.initialize();
      await vi.waitFor(() => expect(mocks.sweep).toHaveBeenCalledOnce());
      await settle();
      expect(mocks.exec).toHaveBeenCalledTimes(measured);
      expect(mocks.sweep).toHaveBeenCalledOnce();
      await updated.close();
    });

    it("stay while a start is not settled, and without a known configuration", async () => {
      const { updatedOptions } = await completedOtaHistory();
      const unknown = (await createClassRuntime(updatedOptions))!;
      await unknown.initialize();
      await settle();
      await unknown.close();
      await fs.writeFile(
        path.join(userData, "installed-updates/restore-pending.json"),
        validRestoreIntentText,
        { mode: 0o600 },
      );
      const updated = (await createClassRuntime({
        ...updatedOptions,
        codexConfig,
      }))!;
      await updated.initialize();
      expect(updated.snapshot()).toMatchObject({
        phase: "failed",
        recoveryRequired: true,
      });
      await settle();
      expect(mocks.sweep).not.toHaveBeenCalled();
      await updated.close();
    });

    it("stay when the running build is in doubt", async () => {
      const { updatedOptions, receiptFile } = await completedOtaHistory();
      const said = vi.spyOn(console, "warn").mockImplementation(() => {});
      mocks.sweep.mockImplementation(async () => {
        await fs.writeFile(receiptFile, "{}", { mode: 0o600 });
        return swept(true, true);
      });
      const updated = (await createClassRuntime({
        ...updatedOptions,
        codexConfig,
      }))!;
      await updated.initialize();
      await vi.waitFor(() => expect(said).toHaveBeenCalledOnce());
      expect(mocks.sweep).toHaveBeenCalledOnce();
      await updated.close();
    });

    describe.each(["Restart", "Quit"])("end for a %s", (way) => {
      /** A ready update while a sweep hangs, whether or not the desktop knows. */
      const during = async (lost: boolean, answered = false) => {
        const said = vi.spyOn(console, "warn").mockImplementation(() => {});
        let end = () => {};
        const ended = new Promise<void>((resolve) => (end = resolve));
        mocks.loseSweep.mockReturnValue(lost);
        mocks.sweep.mockImplementation(async () => {
          if (answered) return swept(false);
          await ended;
          throw new Error("stopped");
        });
        const admit = vi.fn(async () => ({ ok: true as const, release }));
        const controller = (await createClassRuntime({
          ...options(),
          acquireAdmission: admit,
          codexConfig,
        }))!;
        await controller.initialize();
        await vi.waitFor(() => expect(mocks.sweep).toHaveBeenCalledOnce());
        await controller.check();
        await controller.download();
        await controller.setInstallOnQuitPreference(true);
        expect(mocks.endSweep).not.toHaveBeenCalled();
        const apply = (budget = 10_000) =>
          way === "Restart"
            ? controller.restart()
            : controller.applyOnNormalQuit({
                kind: "ordinary-quit",
                deadlineAt: Date.now() + budget,
              });
        return { controller, apply, admit, ended, end, said };
      };

      it.each([
        ["known", false],
        ["whose begin was not answered", true],
      ])("which waits for the real end of one %s", async (_name, lost) => {
        const { controller, apply, admit, ended, end, said } =
          await during(lost);
        mocks.endSweep.mockImplementation(async () => {
          await ended;
          return true;
        });
        const applied = apply();
        await vi.waitFor(() => expect(mocks.endSweep).toHaveBeenCalledOnce());
        await settle();
        expect(mocks.helper).not.toHaveBeenCalled();
        // Until then nothing of the desktop is let go.
        expect(admit).not.toHaveBeenCalled();
        end();
        await applied;
        expect(mocks.helper).toHaveBeenCalledOnce();
        await settle();
        expect(mocks.sweep).toHaveBeenCalledOnce();
        expect(said).toHaveBeenCalledTimes(lost ? 1 : 0);
        await controller.close();
      });

      it("which is refused while one does not end", async () => {
        const { controller, apply, admit, end } = await during(true);
        // The core says so within its bound; a Quit may have less time than that.
        mocks.endSweep.mockImplementation(() =>
          way === "Restart" ? Promise.resolve(false) : new Promise(() => {}),
        );
        const outcome = await apply(300);
        if (way === "Restart")
          expect(controller.snapshot()).toMatchObject({
            phase: "ready",
            blockedBy: "UPDATE_WORK_PENDING",
          });
        else expect(outcome).toMatchObject({ status: "blocked" });
        await settle();
        expect(admit).not.toHaveBeenCalled();
        expect(mocks.helper).not.toHaveBeenCalled();
        expect(mocks.sweep).toHaveBeenCalledOnce();
        end();
        await controller.close();
      });

      it("without a question once the last one has answered", async () => {
        const { controller, apply, admit } = await during(false, true);
        mocks.endSweep.mockResolvedValue(false);
        await apply();
        expect(mocks.endSweep).not.toHaveBeenCalled();
        expect(admit).toHaveBeenCalledOnce();
        expect(mocks.helper).toHaveBeenCalledOnce();
        await controller.close();
      });
    });

    it("stay with an engine that is lost or does not know the question", async () => {
      const said = vi.spyOn(console, "warn").mockImplementation(() => {});
      mocks.sweep.mockRejectedValue(new Error("unknown"));
      const controller = (await createClassRuntime({
        ...options(),
        codexConfig,
      }))!;
      await controller.initialize();
      await vi.waitFor(() => expect(said).toHaveBeenCalledOnce());
      expect(mocks.sweep).toHaveBeenCalledOnce();
      expect(controller.snapshot()).toMatchObject({ phase: "idle" });
      await controller.check();
      expect(controller.snapshot()).toMatchObject({ phase: "available" });
      await controller.close();
    });
  });

  // Go plays only its part of the exchange here: it asks for one effect, and does
  // each work of an update as its test says, or at once.
  function scriptedCore(
    results: Record<string, object> = {},
    onWait?: (
      kind: string,
      body: unknown,
    ) => Promise<object | undefined | void>,
  ) {
    const nothing: Record<string, object> = {
      settle: { outcome: "idle" },
      retain: { record: "0".repeat(64) },
    };
    const methods: string[] = [];
    const answers: unknown[] = [];
    const works: { kind: string; body: unknown }[] = [];
    let held: ((reply: Outcome) => void) | undefined;
    const reply = (value: object) =>
      ({
        requestId: "request",
        context: { profileId: "profile", backendGeneration: "1" },
        ...value,
      }) as unknown as Outcome;
    const ok = (data: object = {}) => reply({ status: "ok", data });
    const state = ok({
      initializing: false,
      view: { phase: "idle" },
      quit: { status: "idle" },
      handoffSafe: true,
      pending: 0,
      lost: false,
    });
    const request = async (name: string, body: unknown): Promise<Outcome> => {
      if (name === "release.delivery.begin") {
        works.push(body as (typeof works)[number]);
        return ok({ work: "work" });
      }
      if (
        name === "release.delivery.wait" &&
        works.at(-1)?.kind === "dispatchIntent"
      ) {
        const result = await scriptDispatchIntent(
          ready,
          works.at(-1)!.body as Record<string, unknown>,
        );
        return ok(results.dispatchIntent ?? { state: "done", result });
      }
      if (
        name === "release.delivery.wait" &&
        works.at(-1)?.kind === "recordSpawn"
      ) {
        const body = works.at(-1)!.body as Record<string, unknown>;
        const result = await scriptRecordSpawn(ready, body);
        const override = await onWait?.("recordSpawn", body);
        return ok(override ?? results.recordSpawn ?? { state: "done", result });
      }
      if (
        name === "release.delivery.wait" &&
        works.at(-1)?.kind === "prepare"
      ) {
        const { handle } = JSON.parse(await fs.readFile(ready, "utf8"));
        const result = await scriptPreparation(
          ready,
          works.at(-1)!.body as Record<string, unknown>,
          handle,
          staging,
        );
        return ok(results.prepare ?? { state: "done", result });
      }
      if (name === "release.delivery.wait") {
        await onWait?.(works.at(-1)!.kind, works.at(-1)!.body);
        return ok(
          results[works.at(-1)!.kind] ?? {
            state: "done",
            result: nothing[works.at(-1)!.kind] ?? {},
          },
        );
      }
      const method = name.slice("release.update.".length);
      methods.push(method);
      if (method === "open" || method === "status") return state;
      if (method === "answer") answers.push(body);
      if (method === "close")
        held?.(reply({ status: "unavailable", code: "update_closed" }));
      if (method !== "next") return ok();
      if (methods.filter((sent) => sent === "next").length === 1)
        return ok({ effect: { effect: "1", kind: "recover" } });
      return new Promise<Outcome>((resolve) => {
        held = resolve;
      });
    };
    return { core: { request }, methods, answers, works };
  }

  // No core at all, and one that is gone before it asked for anything.
  it.each([
    ["no core started", {}],
    [
      "the core is lost",
      {
        updateCore: {
          request: async () => {
            throw new BridgeError("unavailable", "backend_unavailable");
          },
        },
      },
    ],
  ])("never decides itself where %s", async (_name, core) => {
    const publish = vi.fn();
    const controller = (await createInstalledUpdateRuntime({
      ...options(),
      ...core,
      publish,
    }))!;
    expect(controller).toBeInstanceOf(UpdateDriver);
    await controller.initialize();
    await controller.scheduledCheck();
    for (const command of [
      () => controller.check(true),
      () => controller.download(),
      () => controller.restart(),
    ])
      await expect(command()).rejects.toThrow("UPDATE_RESTART_REQUIRED");
    for (let turn = 0; turn < 10; turn++) await nextTurn();
    expect(mocks.discover).not.toHaveBeenCalled();
    expect(mocks.download).not.toHaveBeenCalled();
    expect(mocks.helper).not.toHaveBeenCalled();
    const said = { phase: "unavailable", code: "UPDATE_RESTART_REQUIRED" };
    expect(controller.snapshot()).toMatchObject(said);
    expect(publish).toHaveBeenLastCalledWith(expect.objectContaining(said));
    // Nothing was under way, so a Quit has nothing to wait for.
    await controller.close();
  });

  it("asks Go where a core started, and runs nothing before Go asks", async () => {
    const request = vi.fn(
      (_method: string) => new Promise<Outcome>(() => undefined),
    );
    const published = vi.fn();
    const controller = (await createInstalledUpdateRuntime({
      ...options(),
      publish: published,
      updateCore: { request },
    }))!;
    expect(controller).toBeInstanceOf(UpdateDriver);
    expect(request).not.toHaveBeenCalled();
    void controller.initialize();
    void controller.check(true);
    void controller.scheduledCheck();
    void controller.download();
    void controller.restart();
    for (let turn = 0; turn < 10; turn++) await nextTurn();
    expect(request.mock.calls.map(([method]) => method)).toStrictEqual([
      "release.update.open",
      "release.update.next",
    ]);
    expect(mocks.discover).not.toHaveBeenCalled();
    expect(mocks.download).not.toHaveBeenCalled();
    expect(mocks.helper).not.toHaveBeenCalled();
    expect(published).not.toHaveBeenCalled();
  });

  /** Go's answer at a start behind the ready record that is there. */
  const stillReady = async () => {
    const bytes = await fs.readFile(ready, "utf8");
    const { handle, downloadId } = JSON.parse(bytes);
    const record = createHash("sha256").update(bytes).digest("hex");
    return {
      state: "done",
      result: {
        outcome: "ready",
        handle,
        ...(downloadId ? { downloadId } : {}),
        record,
        manifest,
      },
    };
  };

  it("reads one profile's records in a start each owner decides", async () => {
    const first = await prepared();
    await first.close();
    const record = await fs.readFile(ready, "utf8");
    const downloads = mocks.download.mock.calls.length;

    const go = scriptedCore({ settle: await stillReady() });
    const second = (await createInstalledUpdateRuntime({
      ...options(),
      updateCore: go.core,
    }))!;
    expect(second).toBeInstanceOf(UpdateDriver);
    expect(go.methods).toStrictEqual([]);
    await second.initialize();
    await vi.waitFor(() => expect(go.answers).toHaveLength(1));
    expect(go.answers[0]).toMatchObject({ effect: "1" });
    expect(JSON.stringify(go.answers[0])).toContain(manifest.buildId);
    // Go read the records and judged the kept archive in one work.
    expect(go.works.map(({ kind }) => kind)).toStrictEqual(["settle"]);
    expect(go.works[0]!.body).toMatchObject({
      slot,
      version: build.version,
      buildVersion: build.buildVersion,
      buildId: build.buildId,
      channel: "owner-beta",
    });
    await second.close();
    expect(await fs.readFile(ready, "utf8")).toBe(record);
    expect(mocks.download).toHaveBeenCalledTimes(downloads);

    // An older build decides for itself.
    const third = (await createClassRuntime(options()))!;
    expect(third).toBeInstanceOf(InstalledUpdater);
    await third.initialize();
    expect(third.snapshot()).toMatchObject({
      phase: "ready",
      version: manifest.version,
    });
    await third.close();
  });

  // The class decides here as Go's updater does; the core brings the update in.
  const overCore = (
    core: ReturnType<typeof scriptedCore>["core"],
    selected: Partial<InstalledUpdateRuntimeOptions> = {},
  ) =>
    composeInstalledUpdates(
      { ...options(), ...selected },
      (ports) => new InstalledUpdater(decidedPorts(ports)),
      undefined,
      core,
    );
  const found = {
    state: "done",
    result: { manifest, notes: "What is new" },
  };

  // What Go says of a start, as the updater hears it.
  const recovered = async (go: ReturnType<typeof scriptedCore>) => {
    let recover: InstalledUpdaterPorts["recover"] | undefined;
    await composeInstalledUpdates(
      options(),
      (ports) => {
        recover = ports.recover;
        return new InstalledUpdater(decidedPorts(ports));
      },
      undefined,
      go.core,
    );
    return recover!();
  };
  it.each([
    [{ outcome: "idle" }, { ok: true, update: null }],
    [
      { outcome: "settled", phase: "completed" },
      { ok: true, update: null },
    ],
    [
      {
        outcome: "settled",
        phase: "rolled_back",
        declinedBuildId: manifest.buildId,
      },
      { ok: false, code: "UPDATE_ROLLED_BACK", recoveryRequired: false },
    ],
    [
      { outcome: "interrupted" },
      {
        ok: false,
        code: "UPDATE_DOWNLOAD_INTERRUPTED",
        recoveryRequired: false,
      },
    ],
  ])("says what Go ended at a start: %o", async (result, said) => {
    const go = scriptedCore({ settle: { state: "done", result } });
    expect(await recovered(go)).toEqual(said);
    expect(go.works.map(({ kind }) => kind)).toStrictEqual(["settle"]);
  });

  it("fences what Go does not know, and reads nothing instead", async () => {
    const code = "UPDATE_HELPER_EXIT_UNCONFIRMED";
    const go = scriptedCore({
      settle: { state: "failed", code, unknown: true },
    });
    const said = await recovered(go);
    expect(said).toMatchObject({ ok: false, code });
    expect(said).not.toHaveProperty("recoveryRequired", false);
    expect(mocks.exec).not.toHaveBeenCalled();
  });

  it("gives the accepted source only when Go asks for it", async () => {
    const go = scriptedCore({
      settle: { state: "done", result: { outcome: "source" } },
    });
    // It is told once: a second question for the source is no answer.
    const said = await recovered(go);
    expect(said).toMatchObject({
      ok: false,
      code: "UPDATE_RECOVERY_UNAVAILABLE",
    });
    expect(said).not.toHaveProperty("recoveryRequired", false);
    const [first, second, ...more] = go.works.map(
      ({ body }) => body as Record<string, unknown>,
    );
    expect(more).toEqual([]);
    expect(first).not.toHaveProperty("source");
    expect(second).toMatchObject({
      source: {
        digest: source.digest,
        image: { extractor: expect.any(String) },
      },
    });
  });

  it("keeps an update whose restart did not begin, and says why", async () => {
    await (await prepared()).close();
    const { state, result } = await stillReady();
    const { handle } = result;
    const blockedBy = "UPDATE_HELPER_NOT_STARTED";
    const go = scriptedCore({
      settle: { state, result: { ...result, blockedBy } },
    });
    expect(await recovered(go)).toMatchObject({
      ok: true,
      update: { handle, manifest },
      blockedBy,
    });
  });

  it("reads no record of an update that Go has admitted", async () => {
    await (await prepared()).close();
    const settle = await stillReady();
    await fs.unlink(ready);
    expect(await recovered(scriptedCore({ settle }))).toMatchObject({
      ok: true,
      update: { handle: settle.result.handle, manifest },
    });
  });

  it.each(["handle", "record", "manifest"])(
    "takes no ready update without its %s",
    async (missing) => {
      await (await prepared()).close();
      const { state, result } = await stillReady();
      const go = scriptedCore({
        settle: {
          state,
          result: Object.fromEntries(
            Object.entries(result).filter(([name]) => name !== missing),
          ),
        },
      });
      const said = await recovered(go);
      expect(said).toMatchObject({
        ok: false,
        code: "UPDATE_RETAINED_MANIFEST_INVALID",
      });
      expect(said).not.toHaveProperty("recoveryRequired", false);
    },
  );

  // Another record under the same handle, which nobody has admitted.
  it.each(["before the Restart", "while its package is checked"] as const)(
    "writes over no record that was exchanged %s",
    async (when) => {
      await (await prepared()).close();
      const root = path.dirname(ready);
      const other = JSON.stringify({
        ...JSON.parse(await fs.readFile(ready, "utf8")),
        notes: "Another one",
      });
      const go = scriptedCore({
        settle: await stillReady(),
        get verify() {
          if (when !== "before the Restart") writeFileSync(ready, other);
          return { state: "done", result: {} };
        },
      });
      const controller = (await overCore(go.core))!;
      await controller.initialize();
      expect(controller.snapshot().phase).toBe("ready");
      if (when === "before the Restart") await fs.writeFile(ready, other);
      const before = await fs.readdir(root);
      await controller.restart();
      expect(controller.snapshot()).toMatchObject({
        phase: "ready",
        blockedBy: "UPDATE_ORIGINAL_READY_CHANGED",
      });
      expect(await fs.readFile(ready, "utf8")).toBe(other);
      expect(await fs.readdir(root)).toEqual(before);
      expect(go.works.map(({ kind }) => kind)).toStrictEqual(
        when === "before the Restart"
          ? ["settle"]
          : ["settle", "verify", "discard"],
      );
      expect(mocks.copyApp).not.toHaveBeenCalled();
      expect(mocks.helper).not.toHaveBeenCalled();
      await controller.close();
    },
  );

  it("has Go find, download and offer an update", async () => {
    const downloadId = "9".repeat(32);
    const handle = path.join(path.dirname(ready), "download", "archive.zip");
    const go = scriptedCore({
      find: found,
      download: { state: "done", result: { handle, downloadId } },
    });
    const controller = (await overCore(go.core))!;
    await controller.initialize();
    await controller.check();
    expect(controller.snapshot()).toMatchObject({
      phase: "available",
      version: manifest.version,
    });
    await controller.download();
    expect(controller.snapshot()).toMatchObject({
      phase: "ready",
      version: manifest.version,
    });
    expect(go.works.map(({ kind }) => kind)).toStrictEqual([
      "settle",
      "find",
      "download",
      "retain",
    ]);
    expect(go.works[1]!.body).toStrictEqual({
      version: build.version,
      buildVersion: build.buildVersion,
      channel: "owner-beta",
    });
    expect(go.works[2]!.body).toMatchObject({
      buildId: manifest.buildId,
      image: {
        extractor: expect.stringMatching(/\/update-archive\.py$/u),
        verifier: expect.stringMatching(/\/update-package\.mjs$/u),
        node: expect.stringMatching(/^\//u),
      },
    });
    expect(go.works[3]!.body).toStrictEqual({ handle });
    // Go writes the record, and nothing of the desktop did the work beside it.
    expect(mocks.discover).not.toHaveBeenCalled();
    expect(mocks.download).not.toHaveBeenCalled();
    await expect(fs.access(ready)).rejects.toThrow();
    await controller.close();
  });

  it.each([
    [
      "find",
      { code: "UPDATE_RATE_LIMITED", unknown: false },
      { phase: "failed", code: "UPDATE_RATE_LIMITED" },
    ],
    [
      "download",
      { code: "UPDATE_DISK_FULL", unknown: false },
      { phase: "failed", code: "UPDATE_DISK_FULL" },
    ],
    [
      "download",
      { code: "UPDATE_PACKAGE_MISMATCH", unknown: true },
      {
        phase: "failed",
        code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
        recoveryRequired: true,
      },
    ],
    [
      "retain",
      { code: "UPDATE_READY_COMMIT_UNKNOWN", unknown: true },
      {
        phase: "failed",
        code: "UPDATE_READY_COMMIT_UNKNOWN",
        recoveryRequired: true,
      },
    ],
  ] as const)(
    "says what Go could not do in %s: %o",
    async (kind, failure, view) => {
      const go = scriptedCore({
        find: found,
        download: {
          state: "done",
          result: { handle: "/stage/archive.zip", downloadId: "9".repeat(32) },
        },
        [kind]: { state: "failed", ...failure },
      });
      const controller = (await overCore(go.core))!;
      await controller.initialize();
      await controller.check();
      if (kind !== "find") await controller.download();
      expect(controller.snapshot()).toMatchObject(view);
      expect(mocks.discover).not.toHaveBeenCalled();
      expect(mocks.download).not.toHaveBeenCalled();
      await controller.close();
    },
  );

  // The image is captured of the running application. One that is no longer what
  // it was has no tools to judge a package with.
  it("says that a package cannot be judged without the captured image", async () => {
    await shared();
    const go = scriptedCore({ find: found });
    const controller = (await overCore(go.core))!;
    await controller.initialize();
    await controller.check();
    mocks.recheckExecution.mockRejectedValueOnce(new Error("changed"));
    await controller.download();
    const view = controller.snapshot();
    expect(view).toMatchObject({
      phase: "failed",
      code: "UPDATE_PACKAGE_MISMATCH",
    });
    expect(view).not.toMatchObject({ recoveryRequired: true });
    expect(go.works.map(({ kind }) => kind)).toStrictEqual(["settle", "find"]);
    await controller.close();
  });

  it.each(["Restart", "Install on Quit"] as const)(
    "refuses %s known and leaves no fence without the captured image",
    async (way) => {
      await shared();
      const first = await prepared();
      await first.close();
      const go = scriptedCore({
        settle: await stillReady(),
        verify: { state: "done", result: {} },
      });
      const controller = (await overCore(go.core))!;
      await controller.initialize();
      expect(controller.snapshot().phase).toBe("ready");
      expect(await controller.setInstallOnQuitPreference(true)).toMatchObject({
        status: "confirmed",
      });
      const asked = go.works.length;
      // The start of this process is the last thing read before the package.
      mocks.captureStart.mockImplementationOnce(async () => {
        mocks.recheckExecution.mockRejectedValueOnce(new Error("changed"));
        return "fixture-start";
      });
      const code = "UPDATE_RETAINED_PACKAGE_INVALID";
      if (way === "Restart") {
        await controller.restart();
        expect(controller.snapshot()).toMatchObject({
          phase: "ready",
          blockedBy: code,
        });
      } else
        expect(
          await controller.applyOnNormalQuit({
            kind: "ordinary-quit",
            deadlineAt: Date.now() + 10_000,
          }),
        ).toMatchObject({ status: "blocked", code });
      expect(go.works).toHaveLength(asked);
      await expect(
        fs.lstat(
          path.join(path.dirname(ready), "package-cleanup-pending.json"),
        ),
      ).rejects.toMatchObject({ code: "ENOENT" });
      expect(release).toHaveBeenCalledOnce();
      expect(mocks.helper).not.toHaveBeenCalled();
      await controller.close();
    },
  );

  it.each(["lost reply", "unknown result"] as const)(
    "fences manual Restart after Go opened the archive with a %s",
    async (outcome) => {
      await (await prepared()).close();
      // Model the retained extraction in Go, even when its reply never arrives.
      let opened = false;
      const go = scriptedCore(
        {
          settle: await stillReady(),
          verify: {
            state: "failed",
            code: "UPDATE_RECOVERY_UNAVAILABLE",
            unknown: true,
          },
        },
        async (kind) => {
          if (kind !== "verify") return;
          opened = true;
          if (outcome === "lost reply")
            throw new BridgeError("unknown", "invalid_response");
        },
      );
      const controller = (await overCore(go.core))!;
      await controller.initialize();
      expect(controller.snapshot().phase).toBe("ready");
      expect(await controller.setInstallOnQuitPreference(true)).toMatchObject({
        status: "confirmed",
      });
      await controller.restart();
      expect(opened).toBe(true);
      expect(release).not.toHaveBeenCalled();
      const first = controller.snapshot();
      await controller.restart();
      await controller.applyOnNormalQuit({
        kind: "ordinary-quit",
        deadlineAt: Date.now() + 10_000,
      });
      expect(go.works.map(({ kind }) => kind)).toEqual(["settle", "verify"]);
      expect(mocks.helper).not.toHaveBeenCalled();
      expect(quit).not.toHaveBeenCalled();
      expect(first).toMatchObject({
        phase: "failed",
        recoveryRequired: true,
        code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
      });
      expect(controller.snapshot()).toEqual(first);
      await controller.close();
    },
  );

  it.each([
    ["Quit", "lost wait reply"],
    ["Quit", "busy before begin"],
    ["Restart", "busy before begin"],
  ] as const)(
    "distinguishes %s verification ownership on %s",
    async (way, outcome) => {
      await (await prepared()).close();
      const settle = await stillReady();
      const go = scriptedCore({ settle });
      const attempts: string[] = [];
      const controller = (await overCore({
        async request(name, body) {
          if (name === "release.delivery.begin") {
            const { kind } = body as { kind: string };
            attempts.push(kind);
            if (kind === "verify" && outcome === "busy before begin")
              return {
                status: "refused",
                code: "update_delivery_busy",
              } as Outcome;
          }
          const reply = await go.core.request(name, body);
          if (
            name === "release.delivery.wait" &&
            go.works.at(-1)?.kind === "verify"
          )
            throw new BridgeError("unknown", "invalid_response");
          return reply;
        },
      }))!;
      await controller.initialize();
      expect(await controller.setInstallOnQuitPreference(true)).toMatchObject({
        status: "confirmed",
      });
      const request = {
        kind: "ordinary-quit" as const,
        deadlineAt: Date.now() + 10_000,
      };
      const marker = path.join(
        path.dirname(ready),
        "package-cleanup-pending.json",
      );
      if (way === "Restart") {
        await controller.restart();
        expect(controller.snapshot()).toMatchObject({
          phase: "ready",
          blockedBy: "UPDATE_PREPARE_FAILED",
        });
      } else {
        const receipt = await controller.applyOnNormalQuit(request);
        expect(receipt).toMatchObject(
          outcome === "lost wait reply"
            ? { status: "unknown", code: "UPDATE_STAGING_OUTCOME_UNKNOWN" }
            : { status: "blocked", code: "UPDATE_PREPARE_FAILED" },
        );
        expect(await controller.applyOnNormalQuit(request)).toEqual(receipt);
      }
      if (outcome === "lost wait reply") {
        expect(controller.snapshot()).toMatchObject({
          phase: "failed",
          recoveryRequired: true,
        });
        expect(JSON.parse(await fs.readFile(marker, "utf8"))).toEqual({
          schema: "farol.update-package-cleanup/1",
          handle: settle.result.handle,
        });
        expect(release).not.toHaveBeenCalled();
        await controller.restart();
      } else {
        await expect(fs.lstat(marker)).rejects.toMatchObject({
          code: "ENOENT",
        });
        expect(release).toHaveBeenCalledOnce();
      }
      expect(attempts).toEqual(["settle", "verify"]);
      expect(go.works.map(({ kind }) => kind)).toEqual(
        outcome === "lost wait reply" ? ["settle", "verify"] : ["settle"],
      );
      expect(mocks.helper).not.toHaveBeenCalled();
      expect(quit).not.toHaveBeenCalled();
      await controller.close();
    },
  );

  it.each(["is discarded", "cannot be discarded"] as const)(
    "blocks a Restart before the copy, whose package %s",
    async (end) => {
      const first = await prepared();
      await first.close();
      // Go keeps one package open, and takes no other until it is discarded.
      let opened = false;
      let stays = false;
      const go = scriptedCore({
        settle: await stillReady(),
        get verify() {
          if (opened)
            return {
              state: "failed",
              code: "UPDATE_PACKAGE_MISMATCH",
              unknown: false,
            };
          opened = true;
          return { state: "done", result: {} };
        },
        get discard() {
          if (stays)
            return {
              state: "failed",
              code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
              unknown: true,
            };
          opened = false;
          return { state: "done", result: {} };
        },
      });
      let rechecks = 0;
      const recheck = async () =>
        ++rechecks === 1
          ? { ok: false as const, code: "UPDATE_BROWSER_BUSY" }
          : { ok: true as const };
      const controller = (await overCore(go.core, {
        acquireAdmission: async () => ({ ok: true, release, recheck }),
      }))!;
      await controller.initialize();
      expect(controller.snapshot().phase).toBe("ready");
      stays = end === "cannot be discarded";
      await controller.restart();
      expect(mocks.copyApp).not.toHaveBeenCalled();
      if (stays) {
        expect(controller.snapshot()).toMatchObject({
          phase: "failed",
          code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
          recoveryRequired: true,
        });
        expect(mocks.helper).not.toHaveBeenCalled();
      } else {
        expect(controller.snapshot()).toMatchObject({
          phase: "ready",
          blockedBy: "UPDATE_BROWSER_BUSY",
        });
        expect(opened).toBe(false);
        // The owner confirms a Restart over the busy browser.
        await controller.restartConfirmed(manifest.version);
        expect(mocks.helper).toHaveBeenCalledOnce();
        expect(quit).toHaveBeenCalledOnce();
      }
      await controller.close();
    },
  );

  it.each(["initialize", "manual next discovery"] as const)(
    "preserves completed OTA evidence during %s",
    async (stage) => {
      const history = await completedOtaHistory();
      const next = (await createClassRuntime(history.updatedOptions))!;
      await next.initialize();
      if (stage === "manual next discovery") {
        const beforeDiscovery = await fs.readFile(history.receiptFile);
        const nextManifest = {
          ...manifest,
          version: "0.1.2-owner.beta.1",
          archiveName: "Farol-0.1.2-owner.beta.1-darwin-arm64.zip",
          buildVersion: "4",
          buildId: "8".repeat(64),
          artifactSha256: "7".repeat(64),
        };
        mocks.discover.mockResolvedValueOnce({
          ok: true,
          value: { manifest: nextManifest },
        });
        await next.check(true);
        expect(next.snapshot()).toMatchObject({
          phase: "available",
          version: nextManifest.version,
        });
        expect(await fs.readFile(history.receiptFile)).toEqual(beforeDiscovery);
      } else {
        expect(next.snapshot()).toMatchObject({
          phase: "idle",
        });
      }
      expect(await fs.readFile(history.journalFile)).toEqual(history.journal);
      expect(await fs.readFile(history.receiptFile)).toEqual(history.receipt);
      await next.close();
    },
  );

  it.each([
    "clear",
    "partial",
    "conflicting",
    "symlink",
    "archive-temporary-sync",
    "archive-file-sync",
    "archive-directory-sync",
  ] as const)(
    "settles a second OTA with a best-effort prior receipt archive (%s)",
    async (archiveState) => {
      const history = await completedOtaHistory();
      const nextManifest = {
        ...manifest,
        version: "0.1.2-owner.beta.1",
        archiveName: "Farol-0.1.2-owner.beta.1-darwin-arm64.zip",
        buildVersion: "4",
        buildId: "8".repeat(64),
        artifactSha256: "7".repeat(64),
      };
      const nextTarget = {
        digest: nextManifest.artifactSha256,
        version: nextManifest.version,
        buildId: nextManifest.buildId,
      };
      mocks.discover.mockResolvedValueOnce({
        ok: true,
        value: { manifest: nextManifest },
      });
      mocks.download.mockResolvedValueOnce({
        ok: true,
        value: {
          handle: path.join(root, "next.zip"),
          manifest: nextManifest,
          identity: { ...nextManifest, updateChannel: "github-owner-beta" },
          stagedAppPath: staging,
          stagingRoot: path.dirname(staging),
        },
      });
      mocks.verify.mockResolvedValueOnce({
        ok: true,
        value: {
          identity: { ...nextManifest, updateChannel: "github-owner-beta" },
          stagedAppPath: staging,
          stagingRoot: path.dirname(staging),
        },
      });
      mocks.exec.mockImplementation(async (file: string, args: string[]) => {
        if (file === "/bin/ps") throw { code: 1, stdout: "", stderr: "" };
        return {
          stdout: JSON.stringify(
            args[0]!.endsWith("update-obligations.mjs")
              ? {
                  drained: true,
                  obligationCount: 0,
                  unreadableCount: 0,
                  changedCount: 0,
                }
              : args[1]!.endsWith("staged.app")
                ? nextTarget
                : args[1]!.endsWith("previous.app")
                  ? source
                  : target,
          ),
        };
      });
      const next = (await createClassRuntime(history.updatedOptions))!;
      await next.initialize();
      await next.check(true);
      expect(next.snapshot()).toMatchObject({
        phase: "available",
        version: nextManifest.version,
      });
      await next.download();
      expect(next.snapshot().phase).toBe("ready");
      await next.restart();
      expect(next.snapshot().phase).toBe("applying");
      const operation = JSON.parse(await fs.readFile(ready, "utf8")).operation;
      const previousOperation = JSON.parse(
        history.receipt.toString(),
      ).operation;
      expect(operation.operationId).not.toBe(previousOperation.operationId);
      expect(operation).toMatchObject({ source: target, target: nextTarget });
      const nextRoot = path.join(
        userData,
        "installed-updates",
        operation.operationId,
      );
      // Model the helper's completed journal and successor build on disposable files.
      await fs.writeFile(
        path.join(nextRoot, "journal.json"),
        JSON.stringify({
          schema: "farol.installed-update-journal/1",
          ...operation,
          phase: "completed",
        }),
        { mode: 0o600 },
      );
      await fs.mkdir(path.join(nextRoot, "previous.app"));
      await next.close();
      mocks.exec.mockImplementation(async (file: string, args: string[]) => {
        if (file === "/bin/ps") throw { code: 1, stdout: "", stderr: "" };
        return {
          stdout: JSON.stringify(
            args[1]!.endsWith("previous.app") ? target : nextTarget,
          ),
        };
      });
      const successorBuild = {
        ...build,
        version: nextManifest.version,
        buildVersion: nextManifest.buildVersion,
        buildId: nextManifest.buildId,
      };
      const archive = path.join(
        path.dirname(history.journalFile),
        "settled-receipt.json",
      );
      if (archiveState === "partial")
        await fs.writeFile(archive, "{", { mode: 0o600 });
      if (archiveState === "conflicting")
        await fs.writeFile(archive, "{}", { mode: 0o600 });
      if (archiveState === "symlink")
        await fs.symlink(history.receiptFile, archive);
      const successorOptions = {
        ...options(),
        build: successorBuild,
        goCoreArtifact: compiledFor(successorBuild),
      };
      const syncFault =
        archiveState === "archive-temporary-sync" ||
        archiveState === "archive-file-sync" ||
        archiveState === "archive-directory-sync";
      const open = fs.open.bind(fs);
      let injected = 0;
      let archiveOpened = false;
      const openSpy = syncFault
        ? vi.spyOn(fs, "open").mockImplementation(async (...args) => {
            const fd = await open(...args);
            const name = String(args[0]);
            if (name === archive) archiveOpened = true;
            const shouldFail =
              (archiveState === "archive-temporary-sync" &&
                path.dirname(name) === path.dirname(archive) &&
                /^\.settled-receipt-[0-9a-f]+$/.test(path.basename(name))) ||
              (archiveState === "archive-file-sync" && name === archive) ||
              (archiveState === "archive-directory-sync" &&
                name === path.dirname(archive) &&
                archiveOpened);
            if (shouldFail && injected === 0) {
              vi.spyOn(fd, "sync").mockImplementation(async () => {
                injected++;
                throw new Error("fixture archive durability failure");
              });
            }
            return fd;
          })
        : null;
      const successor = (await createClassRuntime(successorOptions))!;
      await successor.initialize();
      openSpy?.mockRestore();
      if (syncFault) expect(injected).toBe(1);
      if (archiveState === "symlink")
        expect((await fs.lstat(archive)).isSymbolicLink()).toBe(true);
      if (archiveState === "partial" || archiveState === "conflicting")
        expect(await fs.readFile(archive, "utf8")).toBe(
          archiveState === "partial" ? "{" : "{}",
        );
      expect(successor.snapshot()).toMatchObject({
        phase: "idle",
      });
      await successor.close();

      const latest = JSON.parse(await fs.readFile(history.receiptFile, "utf8"));
      expect(latest).toMatchObject({
        operation,
        runningBuildId: nextManifest.buildId,
      });
      expect(await fs.readFile(history.journalFile)).toEqual(history.journal);
      if (archiveState === "clear")
        expect(await fs.readFile(archive)).toEqual(history.receipt);
      await expect(fs.access(ready)).rejects.toMatchObject({ code: "ENOENT" });
    },
  );

  it("keeps historic OTA evidence and refuses success while the next helper outcome is unknown", async () => {
    const history = await completedOtaHistory();
    const nextManifest = {
      ...manifest,
      version: "0.1.2-owner.beta.1",
      archiveName: "Farol-0.1.2-owner.beta.1-darwin-arm64.zip",
      buildVersion: "4",
      buildId: "8".repeat(64),
      artifactSha256: "7".repeat(64),
    };
    mocks.discover.mockResolvedValueOnce({
      ok: true,
      value: { manifest: nextManifest },
    });
    mocks.download.mockResolvedValueOnce({
      ok: true,
      value: {
        handle: path.join(root, "next.zip"),
        manifest: nextManifest,
        identity: { ...nextManifest, updateChannel: "github-owner-beta" },
        stagedAppPath: staging,
        stagingRoot: path.dirname(staging),
      },
    });
    mocks.verify.mockResolvedValueOnce({
      ok: true,
      value: {
        identity: { ...nextManifest, updateChannel: "github-owner-beta" },
        stagedAppPath: staging,
        stagingRoot: path.dirname(staging),
      },
    });
    mocks.exec.mockImplementation(async (file: string, args: string[]) => {
      if (file === "/bin/ps") throw { code: 1, stdout: "", stderr: "" };
      return {
        stdout: JSON.stringify(
          args[0]!.endsWith("update-obligations.mjs")
            ? {
                drained: true,
                obligationCount: 0,
                unreadableCount: 0,
                changedCount: 0,
              }
            : args[1]!.endsWith("staged.app")
              ? {
                  digest: nextManifest.artifactSha256,
                  version: nextManifest.version,
                  buildId: nextManifest.buildId,
                }
              : args[1]!.endsWith("previous.app")
                ? source
                : target,
        ),
      };
    });
    const next = (await createClassRuntime(history.updatedOptions))!;
    await next.initialize();
    await next.check(true);
    expect(next.snapshot()).toMatchObject({
      phase: "available",
      version: nextManifest.version,
    });
    await next.download();
    expect(next.snapshot().phase).toBe("ready");
    await next.restart();
    expect(next.snapshot(), JSON.stringify(next.snapshot())).toMatchObject({
      phase: "applying",
    });
    const pending = await fs.readFile(ready);
    const operation = JSON.parse(pending.toString()).operation;
    const nextJournal = path.join(
      userData,
      "installed-updates",
      operation.operationId,
      "journal.json",
    );
    // The mocked helper has no terminal result and produced no journal. Do not
    // invent one: an unobservable process must retain this unknown outcome.
    await expect(fs.lstat(nextJournal)).rejects.toMatchObject({
      code: "ENOENT",
    });
    await next.close();
    const measured = mocks.exec.getMockImplementation()!;
    mocks.exec.mockImplementation((file: string, args: string[]) =>
      file === "/bin/ps"
        ? Promise.reject(new Error("process observation unavailable"))
        : measured(file, args),
    );
    const reopened = (await createClassRuntime(history.updatedOptions))!;
    await reopened.initialize();
    expect(reopened.snapshot()).toMatchObject({
      phase: "failed",
      recoveryRequired: true,
      code: "UPDATE_HELPER_EXIT_UNCONFIRMED",
    });
    expect(await fs.readFile(ready)).toEqual(pending);
    await expect(fs.lstat(nextJournal)).rejects.toMatchObject({
      code: "ENOENT",
    });
    expect(await fs.readFile(history.journalFile)).toEqual(history.journal);
    expect(mocks.helper).toHaveBeenCalledTimes(2);
    expect(await fs.readFile(history.receiptFile)).toEqual(history.receipt);
    await reopened.close();
  });

  it("retains bounded release notes with the verified archive across a new lifetime", async () => {
    mocks.discover.mockResolvedValue({
      ok: true,
      value: { manifest, notes: "A clearer Setup.\nNo automatic restart." },
    });
    const first = await createClassRuntime(options());
    await first!.initialize();
    await first!.check();
    expect(first!.snapshot()).toMatchObject({
      phase: "available",
      notes: "A clearer Setup.\nNo automatic restart.",
    });
    await first!.download();
    expect(first!.snapshot()).toMatchObject({
      phase: "ready",
      notes: "A clearer Setup.\nNo automatic restart.",
    });
    expect(JSON.parse(await fs.readFile(ready, "utf8"))).toMatchObject({
      notes: "A clearer Setup.\nNo automatic restart.",
    });
    await first!.close();
    const second = await createClassRuntime(options());
    await second!.initialize();
    expect(second!.snapshot()).toMatchObject({
      phase: "ready",
      notes: "A clearer Setup.\nNo automatic restart.",
    });
    expect(mocks.download).toHaveBeenCalledTimes(1);
    await second!.close();
  });

  function noticeKey(
    controller: NonNullable<Awaited<ReturnType<typeof createClassRuntime>>>,
  ) {
    const view = controller.snapshot();
    if (!("notice" in view) || !view.notice) throw new Error("NOTICE_MISSING");
    return view.notice.key;
  }

  it("persists a version notice through relaunch and Ready without Skip or Later, and surfaces a newer version", async () => {
    const first = await createClassRuntime(options());
    await first!.initialize();
    await first!.check(true);
    const key = noticeKey(first!);
    await first!.acknowledgeNotice("version:stale");
    await first!.acknowledgeNotice(key);
    expect(first!.snapshot()).toMatchObject({
      phase: "available",
      deferred: false,
      notice: { seen: true },
    });
    const preference = path.join(
      userData,
      "installed-updates/notice-preferences.json",
    );
    expect(JSON.parse(await fs.readFile(preference, "utf8"))).toEqual({
      schema: "farol.installed-update-notices/1",
      failureNotice: null,
      seenVersion: manifest.version,
    });
    await expect(
      fs.lstat(path.join(userData, "installed-updates/preferences.json")),
    ).rejects.toMatchObject({ code: "ENOENT" });
    expect(mocks.download).not.toHaveBeenCalled();
    expect(mocks.helper).not.toHaveBeenCalled();
    expect(quit).not.toHaveBeenCalled();
    await first!.close();
    const second = await createClassRuntime(options());
    await second!.initialize();
    await second!.check(true);
    expect(second!.snapshot()).toMatchObject({
      phase: "available",
      deferred: false,
      notice: { key, seen: true },
    });
    await second!.download();
    expect(second!.snapshot()).toMatchObject({
      phase: "ready",
      deferred: false,
      notice: { key, seen: true },
    });
    await second!.close();
    const third = await createClassRuntime(options());
    await third!.initialize();
    expect(third!.snapshot()).toMatchObject({
      phase: "ready",
      notice: { key, seen: true },
    });
    await third!.close();
    // Dispose only the fixture's retained records to model a different offered release.
    await fs.rm(ready);
    mocks.discover.mockResolvedValue({
      ok: true,
      value: {
        manifest: {
          ...manifest,
          version: "0.1.2-owner.beta.1",
          buildId: "8".repeat(64),
        },
      },
    });
    const fourth = await createClassRuntime(options());
    await fourth!.initialize();
    await fourth!.check(true);
    expect(fourth!.snapshot()).toMatchObject({
      phase: "available",
      notice: { seen: false },
    });
    expect(noticeKey(fourth!)).not.toBe(key);
    await fourth!.close();
  });

  it("persists dismissal of a Ready notice without deferring or invoking the helper", async () => {
    const controller = await prepared();
    await controller.acknowledgeNotice(noticeKey(controller));
    expect(controller.snapshot()).toMatchObject({
      phase: "ready",
      deferred: false,
      blockedBy: null,
      notice: { seen: true },
    });
    expect(mocks.helper).not.toHaveBeenCalled();
    expect(quit).not.toHaveBeenCalled();
    await controller.close();
    const next = await createClassRuntime(options());
    await next!.initialize();
    expect(next!.snapshot()).toMatchObject({
      phase: "ready",
      notice: { seen: true },
    });
    await next!.close();
  });

  it("deduplicates consecutive failures but starts a new notice after a successful check", async () => {
    const controller = await createClassRuntime(options());
    await controller!.initialize();
    await controller!.check(true);
    await controller!.acknowledgeNotice(noticeKey(controller!));
    mocks.discover.mockResolvedValue({ ok: false, code: "network_failure" });
    await controller!.check(true);
    expect(controller!.snapshot()).toMatchObject({
      phase: "failed",
      notice: { seen: false },
    });
    const firstFailure = noticeKey(controller!);
    await controller!.acknowledgeNotice(firstFailure);
    const acknowledged = controller!.snapshot();
    expect(acknowledged).toMatchObject({
      phase: "failed",
      recoveryRequired: false,
      notice: { seen: true },
    });
    await controller!.check(true);
    const secondFailure = noticeKey(controller!);
    expect(secondFailure).toBe(firstFailure);
    expect(controller!.snapshot()).toMatchObject({
      phase: "failed",
      notice: { seen: true },
    });
    mocks.discover.mockResolvedValue({ ok: true, value: null });
    await controller!.check(true);
    expect(controller!.snapshot()).toMatchObject({ phase: "idle" });
    mocks.discover.mockResolvedValue({ ok: false, code: "network_failure" });
    await controller!.check(true);
    const thirdFailure = noticeKey(controller!);
    expect(thirdFailure).not.toBe(firstFailure);
    expect(controller!.snapshot()).toMatchObject({ notice: { seen: false } });
    await controller!.acknowledgeNotice(firstFailure);
    expect(controller!.snapshot()).toMatchObject({ notice: { seen: false } });
    mocks.discover.mockResolvedValue({
      ok: false,
      code: "invalid_release_metadata",
    });
    await controller!.check(true);
    const fourthFailure = noticeKey(controller!);
    expect(fourthFailure).not.toBe(thirdFailure);
    await controller!.acknowledgeNotice(thirdFailure);
    expect(controller!.snapshot()).toMatchObject({ notice: { seen: false } });
    await controller!.acknowledgeNotice(fourthFailure);
    const preference = JSON.parse(
      await fs.readFile(
        path.join(userData, "installed-updates/notice-preferences.json"),
        "utf8",
      ),
    );
    expect(preference).toMatchObject({
      seenVersion: manifest.version,
      failureNotice: {
        version: manifest.version,
        key: fourthFailure,
        seen: true,
      },
    });
    expect(mocks.helper).not.toHaveBeenCalled();
    await controller!.close();
  });

  it("retains a dismissed failure across restart until a successful check ends the streak", async () => {
    const first = await createClassRuntime(options());
    await first!.initialize();
    await first!.check(true);
    mocks.discover.mockResolvedValue({ ok: false, code: "network_failure" });
    await first!.check(true);
    const dismissed = noticeKey(first!);
    await first!.acknowledgeNotice(dismissed);
    await first!.close();

    const second = await createClassRuntime(options());
    await second!.initialize();
    await second!.check(true);
    expect(second!.snapshot()).toMatchObject({
      phase: "failed",
      notice: { key: dismissed, seen: true },
    });
    mocks.discover.mockResolvedValue({ ok: true, value: null });
    await second!.check(true);
    const preferences = JSON.parse(
      await fs.readFile(
        path.join(userData, "installed-updates/notice-preferences.json"),
        "utf8",
      ),
    );
    expect(preferences.failureNotice).toBeNull();
    await second!.close();

    mocks.discover.mockResolvedValue({ ok: false, code: "network_failure" });
    const third = await createClassRuntime(options());
    await third!.initialize();
    await third!.check(true);
    expect(third!.snapshot()).toMatchObject({
      phase: "failed",
      notice: { seen: false },
    });
    expect(noticeKey(third!)).not.toBe(dismissed);
    await third!.close();
  });

  it("fences a lost failure-resolution write without retrying or losing successful check truth", async () => {
    const controller = await createClassRuntime(options());
    await controller!.initialize();
    mocks.discover.mockResolvedValue({ ok: false, code: "network_failure" });
    await controller!.check(true);
    const preference = path.join(
      userData,
      "installed-updates/notice-preferences.json",
    );
    const rename = fs.rename.bind(fs);
    let writes = 0;
    vi.spyOn(fs, "rename").mockImplementation(async (from, to) => {
      await rename(from, to);
      if (to === preference) {
        writes++;
        throw new Error("lost failure-resolution acknowledgment");
      }
    });
    mocks.discover.mockResolvedValue({ ok: true, value: null });
    await controller!.check(true);
    expect(controller!.snapshot()).toMatchObject({ phase: "idle" });
    await controller!.check(true);
    expect(writes).toBe(1);
    mocks.discover.mockResolvedValue({ ok: false, code: "network_failure" });
    await controller!.check(true);
    expect(controller!.snapshot()).toMatchObject({
      phase: "failed",
      notice: { blockedBy: "UPDATE_NOTICE_OUTCOME_UNKNOWN" },
    });
    expect(writes).toBe(1);
    await controller!.close();
  });

  it("keeps a lost notice acknowledgment fenced while a fresh lifetime reads the persisted mark", async () => {
    const controller = await createClassRuntime(options());
    await controller!.initialize();
    await controller!.check(true);
    const key = noticeKey(controller!);
    const preference = path.join(
      userData,
      "installed-updates/notice-preferences.json",
    );
    const rename = fs.rename.bind(fs);
    vi.spyOn(fs, "rename").mockImplementation(async (from, to) => {
      await rename(from, to);
      if (to === preference)
        throw new Error("fixture lost notice acknowledgement");
    });
    await controller!.acknowledgeNotice(key);
    await controller!.acknowledgeNotice(key);
    await controller!.download();
    expect(controller!.snapshot()).toMatchObject({
      phase: "ready",
      deferred: false,
      notice: { seen: false, blockedBy: "UPDATE_NOTICE_OUTCOME_UNKNOWN" },
    });
    expect(mocks.download).toHaveBeenCalledTimes(1);
    vi.mocked(fs.rename).mockRestore();
    await controller!.close();
    const next = await createClassRuntime(options());
    await next!.initialize();
    await next!.check(true);
    expect(next!.snapshot()).toMatchObject({
      phase: "ready",
      notice: { key, seen: true },
    });
    await next!.close();
  });

  it("retains acknowledgement of the same known startup failure across lifetimes without recovering it", async () => {
    await fs.mkdir(path.dirname(ready), { mode: 0o700 });
    await fs.writeFile(ready, JSON.stringify({ invalid: true }), {
      mode: 0o600,
    });
    const first = await createClassRuntime(options());
    await first!.initialize();
    expect(first!.snapshot()).toMatchObject({
      phase: "failed",
      code: "UPDATE_RECOVERY_UNAVAILABLE",
      recoveryRequired: true,
      notice: { seen: false },
    });
    const key = noticeKey(first!);
    await first!.acknowledgeNotice(key);
    expect(first!.snapshot()).toMatchObject({
      phase: "failed",
      recoveryRequired: true,
      notice: { seen: true },
    });
    await first!.close();
    const second = await createClassRuntime(options());
    await second!.initialize();
    expect(second!.snapshot()).toMatchObject({
      phase: "failed",
      code: "UPDATE_RECOVERY_UNAVAILABLE",
      recoveryRequired: true,
      notice: { key, seen: true },
    });
    expect(mocks.discover).not.toHaveBeenCalled();
    expect(mocks.download).not.toHaveBeenCalled();
    expect(mocks.helper).not.toHaveBeenCalled();
    expect(JSON.parse(await fs.readFile(ready, "utf8"))).toEqual({
      invalid: true,
    });
    await second!.close();
  });

  it("fences malformed notice preferences without blocking download or rewriting preferences", async () => {
    const controller = await createClassRuntime(options());
    const noticeFile = path.join(
      userData,
      "installed-updates/notice-preferences.json",
    );
    const invalid = JSON.stringify({
      schema: "farol.installed-update-notices/1",
      seenVersion: true,
    });
    await fs.writeFile(noticeFile, invalid, { mode: 0o600 });
    await controller!.initialize();
    await controller!.check(true);
    expect(controller!.snapshot()).toMatchObject({
      phase: "available",
      deferred: false,
      notice: { seen: false, blockedBy: "UPDATE_PREFERENCES_UNREADABLE" },
    });
    await controller!.acknowledgeNotice(noticeKey(controller!));
    await controller!.download();
    await controller!.skip();
    expect(mocks.download).toHaveBeenCalledTimes(1);
    expect(await fs.readFile(noticeFile, "utf8")).toBe(invalid);
    await expect(
      fs.lstat(path.join(userData, "installed-updates/preferences.json")),
    ).rejects.toMatchObject({ code: "ENOENT" });
    await controller!.close();
  });

  it("preserves existing Later/Skip preferences and notice marks without changing the legacy preference schema", async () => {
    const controller = await createClassRuntime(options());
    await controller!.initialize();
    await controller!.check(true);
    await controller!.later();
    await controller!.acknowledgeNotice(noticeKey(controller!));
    await controller!.skip();
    expect(
      JSON.parse(
        await fs.readFile(
          path.join(userData, "installed-updates/preferences.json"),
          "utf8",
        ),
      ),
    ).toEqual({
      schema: "farol.installed-update-preferences/1",
      skipped: { version: manifest.version, buildId: manifest.buildId },
      deferredVersion: null,
    });
    expect(
      JSON.parse(
        await fs.readFile(
          path.join(userData, "installed-updates/notice-preferences.json"),
          "utf8",
        ),
      ),
    ).toEqual({
      schema: "farol.installed-update-notices/1",
      seenVersion: manifest.version,
      failureNotice: null,
    });
    await controller!.close();
  });

  it("persists Later for the available version without suppressing it or a newer release", async () => {
    const first = await createClassRuntime(options());
    await first!.initialize();
    await first!.check();
    await first!.later();
    expect(first!.snapshot()).toMatchObject({
      phase: "available",
      deferred: true,
    });
    const preference = path.join(
      userData,
      "installed-updates/preferences.json",
    );
    expect(JSON.parse(await fs.readFile(preference, "utf8"))).toEqual({
      schema: "farol.installed-update-preferences/1",
      skipped: null,
      deferredVersion: manifest.version,
    });
    expect(mocks.download).not.toHaveBeenCalled();
    await first!.close();

    const second = await createClassRuntime(options());
    await second!.initialize();
    await second!.check(true);
    expect(second!.snapshot()).toMatchObject({
      phase: "available",
      deferred: true,
    });
    mocks.discover.mockResolvedValue({
      ok: true,
      value: {
        manifest: {
          ...manifest,
          version: "0.1.2-owner.beta.1",
          buildId: "8".repeat(64),
        },
      },
    });
    await second!.check(true);
    expect(second!.snapshot()).toMatchObject({
      phase: "available",
      deferred: false,
    });
    expect(mocks.download).not.toHaveBeenCalled();
    await second!.close();
  });

  it("persists an exact skipped build across lifetimes without downloading or hiding a newer build", async () => {
    const first = await createClassRuntime(options());
    await first!.initialize();
    await first!.check();
    await first!.later();
    expect(first!.snapshot()).toMatchObject({
      phase: "available",
      deferred: true,
    });
    await first!.skip();
    expect(first!.snapshot().phase).toBe("idle");
    const preference = path.join(
      userData,
      "installed-updates/preferences.json",
    );
    expect(JSON.parse(await fs.readFile(preference, "utf8"))).toEqual({
      schema: "farol.installed-update-preferences/1",
      skipped: { version: manifest.version, buildId: manifest.buildId },
      deferredVersion: null,
    });
    await first!.close();

    const second = await createClassRuntime(options());
    await second!.initialize();
    await second!.check(true);
    expect(second!.snapshot().phase).toBe("idle");
    expect(mocks.download).not.toHaveBeenCalled();
    mocks.discover.mockResolvedValue({
      ok: true,
      value: { manifest: { ...manifest, buildId: "7".repeat(64) } },
    });
    await second!.check(true);
    expect(second!.snapshot().phase).toBe("idle");
    const newer = {
      ...manifest,
      version: "0.1.2-owner.beta.1",
      buildId: "8".repeat(64),
    };
    mocks.discover.mockResolvedValue({ ok: true, value: { manifest: newer } });
    await second!.check(true);
    expect(second!.snapshot()).toMatchObject({
      phase: "available",
      version: newer.version,
    });
    expect(mocks.download).not.toHaveBeenCalled();
    await second!.close();
  });

  it("refuses an unreadable skip preference before offering an update", async () => {
    const preference = path.join(
      userData,
      "installed-updates/preferences.json",
    );
    await fs.mkdir(path.dirname(preference), { mode: 0o700 });
    await fs.writeFile(
      preference,
      JSON.stringify({ skipped: manifest.buildId }),
      { mode: 0o600 },
    );
    const controller = await createClassRuntime(options());
    await controller!.initialize();
    await controller!.check();
    expect(controller!.snapshot()).toMatchObject({
      phase: "failed",
      code: "UPDATE_PREFERENCES_UNREADABLE",
      recoveryRequired: true,
    });
    expect(mocks.download).not.toHaveBeenCalled();
    await controller!.close();
  });

  it("keeps a lost Skip acknowledgment unknown while a new lifetime observes the exact persisted choice", async () => {
    const preference = path.join(
      userData,
      "installed-updates/preferences.json",
    );
    const first = await createClassRuntime(options());
    await first!.initialize();
    await first!.check();
    const rename = fs.rename.bind(fs);
    vi.spyOn(fs, "rename").mockImplementation(async (from, to) => {
      await rename(from, to);
      if (to === preference)
        throw new Error("fixture lost preference acknowledgment after rename");
    });
    await first!.skip();
    expect(first!.snapshot()).toMatchObject({
      phase: "failed",
      code: "UPDATE_SKIP_OUTCOME_UNKNOWN",
      recoveryRequired: true,
    });
    expect(JSON.parse(await fs.readFile(preference, "utf8"))).toMatchObject({
      skipped: { version: manifest.version, buildId: manifest.buildId },
    });
    await first!.close();
    vi.mocked(fs.rename).mockImplementation(rename);
    const second = await createClassRuntime(options());
    await second!.initialize();
    await second!.check(true);
    expect(second!.snapshot().phase).toBe("idle");
    expect(mocks.download).not.toHaveBeenCalled();
    await second!.close();
  });

  it.each(["before-copy", "after-copy", "observation-error"] as const)(
    "rechecks browser admission %s and never dispatches after a late refusal",
    async (boundary) => {
      const recheck = vi
        .fn()
        .mockResolvedValueOnce(
          boundary === "before-copy"
            ? { ok: false, code: "UPDATE_BROWSER_BUSY" }
            : { ok: true },
        )
        .mockImplementationOnce(async () => {
          if (boundary === "observation-error")
            throw new Error("fixture observation failed");
          return { ok: false, code: "UPDATE_BROWSER_DRAFT" };
        });
      const controller = await createClassRuntime({
        ...options(),
        acquireAdmission: async () => ({ ok: true, release, recheck }),
      });
      await controller!.initialize();
      await controller!.check();
      await controller!.download();
      await controller!.restart();
      const code =
        boundary === "before-copy"
          ? "UPDATE_BROWSER_BUSY"
          : boundary === "after-copy"
            ? "UPDATE_BROWSER_DRAFT"
            : "UPDATE_BROWSER_STATE_UNKNOWN";
      expect(controller!.snapshot()).toMatchObject({
        phase: "ready",
        blockedBy: code,
      });
      const retained = JSON.parse(await fs.readFile(ready, "utf8"));
      expect(retained.operation).toBeNull();
      expect(retained.preparation).toBeUndefined();
      expect(mocks.helper).not.toHaveBeenCalled();
      expect(quit).not.toHaveBeenCalled();
      expect(release).toHaveBeenCalledOnce();
      const stateFiles = await fs.readdir(
        path.join(userData, "installed-updates"),
      );
      const allocations = stateFiles.filter((name) =>
        /^[a-f0-9]{32}$/u.test(name),
      );
      expect(allocations).toHaveLength(boundary === "before-copy" ? 0 : 1);
      for (const id of allocations)
        expect(
          await fs.readdir(path.join(userData, "installed-updates", id)),
        ).toEqual(["slot-binding.json"]);
      if (boundary === "before-copy")
        expect(mocks.copyApp).not.toHaveBeenCalled();
      else expect(mocks.copyApp).toHaveBeenCalledOnce();
      await controller!.close();
    },
  );
  it("leaves a published preparation for recovery when its answer is lost", async () => {
    await (await prepared()).close();
    const go = scriptedCore({
      settle: await stillReady(),
      verify: { state: "done", result: {} },
      prepare: {
        state: "failed",
        code: "UPDATE_RECOVERY_UNAVAILABLE",
        unknown: true,
      },
    });
    const giveBack = vi.fn(async () => {});
    const controller = (await overCore(go.core, {
      acquireAdmission: async () => ({ ok: true, release: giveBack }),
    }))!;
    await controller.initialize();
    await controller.restart();
    expect(controller.snapshot()).toMatchObject({
      phase: "failed",
      recoveryRequired: true,
      code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
    });
    const bytes = await fs.readFile(ready, "utf8");
    const { preparation } = JSON.parse(bytes);
    expect(preparation.operationId).toMatch(/^[a-f0-9]{32}$/u);
    await controller.restart();
    expect(go.works.filter(({ kind }) => kind === "prepare")).toHaveLength(1);
    expect(go.works.some(({ kind }) => kind === "unprepare")).toBe(false);
    expect(await fs.readFile(ready, "utf8")).toEqual(bytes);
    expect(mocks.helper).not.toHaveBeenCalled();
    expect(mocks.copyApp).not.toHaveBeenCalled();
    expect(go.works.some(({ kind }) => kind === "discard")).toBe(false);
    expect(giveBack).not.toHaveBeenCalled();
    await controller.close();
  });

  it("leaves a durable dispatch intent for recovery when its answer is lost", async () => {
    await (await prepared()).close();
    const go = scriptedCore({
      settle: await stillReady(),
      verify: { state: "done", result: {} },
      dispatchIntent: {
        state: "failed",
        code: "UPDATE_RECOVERY_UNAVAILABLE",
        unknown: true,
      },
    });
    const giveBack = vi.fn(async () => {});
    const controller = (await overCore(go.core, {
      acquireAdmission: async () => ({ ok: true, release: giveBack }),
    }))!;
    await controller.initialize();
    await controller.restart();
    expect(controller.snapshot()).toMatchObject({
      phase: "failed",
      recoveryRequired: true,
      code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
    });
    const bytes = await fs.readFile(ready, "utf8");
    const { operation } = JSON.parse(bytes);
    expect(operation.operationId).toMatch(/^[a-f0-9]{32}$/u);
    await controller.restart();
    expect(
      go.works.filter(({ kind }) => kind === "dispatchIntent"),
    ).toHaveLength(1);
    expect(go.works.some(({ kind }) => kind === "unprepare")).toBe(false);
    expect(await fs.readFile(ready, "utf8")).toEqual(bytes);
    expect(mocks.helper).not.toHaveBeenCalled();
    expect(mocks.copyApp).not.toHaveBeenCalled();
    expect(go.works.some(({ kind }) => kind === "discard")).toBe(false);
    expect(giveBack).not.toHaveBeenCalled();
    await controller.close();
  });

  it("does not repeat a withdrawal whose answer was lost", async () => {
    await (await prepared()).close();
    const go = scriptedCore({
      settle: await stillReady(),
      verify: { state: "done", result: {} },
      unprepare: {
        state: "failed",
        code: "UPDATE_RECOVERY_UNAVAILABLE",
        unknown: true,
      },
    });
    const recheck = vi
      .fn()
      .mockResolvedValueOnce({ ok: true })
      .mockResolvedValueOnce({ ok: false, code: "UPDATE_BROWSER_DRAFT" });
    const giveBack = vi.fn(async () => {});
    const controller = (await overCore(go.core, {
      acquireAdmission: async () => ({ ok: true, release: giveBack, recheck }),
    }))!;
    await controller.initialize();
    await controller.restart();
    expect(controller.snapshot()).toMatchObject({
      phase: "failed",
      recoveryRequired: true,
      code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
    });
    expect(giveBack).not.toHaveBeenCalled();
    const bytes = await fs.readFile(ready, "utf8");
    const { preparation } = JSON.parse(bytes);
    const calls = go.works.length;
    expect(go.works.at(-1)).toMatchObject({
      kind: "unprepare",
      body: {
        operationId: preparation.operationId,
        record: createHash("sha256").update(bytes).digest("hex"),
      },
    });
    await controller.restart();
    await controller.applyOnNormalQuit({
      kind: "ordinary-quit",
      deadlineAt: Date.now() + 10_000,
    });
    expect(go.works).toHaveLength(calls);
    expect(giveBack).not.toHaveBeenCalled();
    expect(mocks.helper).not.toHaveBeenCalled();
    expect(mocks.copyApp).not.toHaveBeenCalled();
    expect(go.works.filter(({ kind }) => kind === "prepare")).toHaveLength(1);
    await fs.access(
      path.join(
        path.dirname(ready),
        preparation.operationId,
        "staged.app",
        "verified-payload",
      ),
    );
    await controller.close();
  });

  it.each([
    ["no process", "helper_spawn_failed"],
    ["exited helper", "process_identity"],
  ] as const)(
    "sends the exact confirmed %s refusal to Go and never repeats a lost reply",
    async (kind, reason) => {
      await (await prepared()).close();
      let atWithdrawal: Buffer | undefined;
      const removeDirectory = vi.fn(
        async (_directory: string, _force: boolean) => {
          throw new Error("desktop must not remove a staged copy on refusal");
        },
      );
      const go = scriptedCore(
        {
          settle: await stillReady(),
          verify: { state: "done", result: {} },
          withdrawRefusal: {
            state: "failed",
            code: "UPDATE_RECOVERY_UNAVAILABLE",
            unknown: true,
          },
        },
        async (work) => {
          if (work === "withdrawRefusal")
            atWithdrawal = await fs.readFile(ready);
        },
      );
      mocks.helper.mockImplementationOnce(async (_path, _request, options) => {
        const handoff =
          kind === "no process"
            ? {
                status: "not_started" as const,
                reason: "helper_spawn_failed",
                operation: {
                  pid: null,
                  completion: Promise.resolve({
                    code: -2,
                    signal: null,
                    terminal: null,
                    protocolError: "helper_spawn_failed",
                  }),
                },
              }
            : {
                status: "refused" as const,
                reason: "process_identity",
                operation: {
                  pid: 123,
                  completion: Promise.resolve({
                    code: 70,
                    signal: null,
                    protocolError: null,
                    terminal: {
                      phase: "refused" as const,
                      error: "process_identity",
                    },
                  }),
                },
              };
        if (handoff.status === "refused")
          await options?.recordSpawn?.(handoff.operation);
        return handoff;
      });
      const controller = (await overCore(go.core, { removeDirectory }))!;
      await controller.initialize();
      await controller.restart();
      expect(atWithdrawal).toBeDefined();
      const bytes = atWithdrawal!;
      const saved = JSON.parse(bytes.toString("utf8"));
      expect(saved.operation.operationId).toMatch(/^[a-f0-9]{32}$/u);
      expect(saved.preparation).toBeUndefined();
      const calls = go.works.filter(({ kind }) => kind === "withdrawRefusal");
      expect(calls).toEqual([
        {
          kind: "withdrawRefusal",
          root: path.dirname(ready),
          body: {
            slot,
            version: source.version,
            buildId: source.buildId,
            operationId: saved.operation.operationId,
            record: createHash("sha256").update(bytes).digest("hex"),
            reason,
            status: kind === "no process" ? "not_started" : "refused",
          },
        },
      ]);
      expect(controller.snapshot()).toMatchObject({
        phase: "failed",
        recoveryRequired: true,
        code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
      });
      expect(await fs.readFile(ready)).toEqual(bytes);
      expect(removeDirectory).not.toHaveBeenCalled();
      await fs.access(
        path.join(
          path.dirname(ready),
          saved.operation.operationId,
          "staged.app",
          "verified-payload",
        ),
      );
      const count = go.works.length;
      await controller.restart();
      await controller.applyOnNormalQuit({
        kind: "ordinary-quit",
        deadlineAt: Date.now() + 10_000,
      });
      expect(go.works).toHaveLength(count);
      expect(mocks.helper).toHaveBeenCalledTimes(1);
      expect(quit).not.toHaveBeenCalled();
      expect(removeDirectory).not.toHaveBeenCalled();
      expect(await fs.readFile(ready)).toEqual(bytes);
      await controller.close();
    },
  );

  it.each(["pid", "start"] as const)(
    "keeps a durable %s record when its reply is lost without sending or retrying",
    async (lost) => {
      await (await prepared()).close();
      const send = vi.fn();
      const go = scriptedCore(
        { settle: await stillReady(), verify: { state: "done", result: {} } },
        async (kind, body) => {
          if (kind !== "recordSpawn") return;
          const start = (body as { processStart?: string }).processStart;
          if ((lost === "pid") === (start === undefined))
            return {
              state: "failed",
              code: "UPDATE_RECOVERY_UNAVAILABLE",
              unknown: true,
            };
          return undefined;
        },
      );
      mocks.helper.mockImplementationOnce(async (_path, input, launch) => {
        const operation = {
          operationId: input.operationId,
          pid: 123,
          completion: new Promise(() => undefined),
          observe: () => ({}),
        };
        await launch.recordSpawn(operation);
        await launch.beforeRequest();
        send();
        return { status: "ready", operation };
      });
      const controller = (await overCore(go.core))!;
      await controller.initialize();
      await controller.restart();
      const bytes = await fs.readFile(ready);
      const saved = JSON.parse(bytes.toString("utf8"));
      expect(saved.helper).toEqual({
        pid: 123,
        processStart: lost === "pid" ? null : "fixture-start",
      });
      expect(controller.snapshot()).toMatchObject({
        phase: "failed",
        recoveryRequired: true,
      });
      const calls = go.works.filter(({ kind }) => kind === "recordSpawn");
      expect(calls).toHaveLength(lost === "pid" ? 1 : 2);
      await controller.restart();
      await controller.applyOnNormalQuit({
        kind: "ordinary-quit",
        deadlineAt: Date.now() + 10_000,
      });
      expect(
        go.works.filter(({ kind }) => kind === "recordSpawn"),
      ).toHaveLength(calls.length);
      expect(await fs.readFile(ready)).toEqual(bytes);
      expect(send).not.toHaveBeenCalled();
      expect(mocks.helper).toHaveBeenCalledTimes(1);
      expect(quit).not.toHaveBeenCalled();
      await controller.close();
    },
  );

  it.each(["admitted", "refused"])(
    "keeps a changed preparation after the browser is %s and never dispatches it",
    async (answer) => {
      const recheck = vi
        .fn()
        .mockResolvedValueOnce({ ok: true })
        .mockImplementationOnce(async () => {
          await fs.appendFile(ready, " ");
          return answer === "admitted"
            ? { ok: true }
            : { ok: false, code: "UPDATE_BROWSER_DRAFT" };
        });
      const controller = (await createClassRuntime({
        ...options(),
        acquireAdmission: async () => ({ ok: true, release, recheck }),
      }))!;
      await controller.initialize();
      await controller.check();
      await controller.download();
      await controller.restart();
      expect(controller.snapshot()).toMatchObject({
        phase: "failed",
        recoveryRequired: true,
        code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
      });
      const bytes = await fs.readFile(ready, "utf8");
      const { preparation } = JSON.parse(bytes);
      expect(bytes.endsWith(" ")).toBe(true);
      await controller.restart();
      expect(await fs.readFile(ready, "utf8")).toBe(bytes);
      expect(
        await fs.readdir(
          path.join(path.dirname(ready), preparation.operationId),
        ),
      ).toContain("staged.app");
      expect(mocks.helper).not.toHaveBeenCalled();
      expect(mocks.copyApp).toHaveBeenCalledOnce();
      await controller.close();
    },
  );

  it("rejects identical staged bytes under a replacement inode during admission", async () => {
    let displaced = "";
    const recheck = vi
      .fn()
      .mockResolvedValueOnce({ ok: true })
      .mockImplementationOnce(async () => {
        const { preparation } = JSON.parse(await fs.readFile(ready, "utf8"));
        displaced = path.join(
          path.dirname(ready),
          preparation.operationId,
          "staged.app",
        );
        const original = path.join(root, "original.app");
        await fs.rename(displaced, original);
        await fs.cp(original, displaced, { recursive: true });
        return { ok: true };
      });
    const c = (await createClassRuntime({
      ...options(),
      acquireAdmission: async () => ({ ok: true, release, recheck }),
    }))!;
    await c.initialize();
    await c.check();
    await c.download();
    await c.restart();
    expect(c.snapshot()).toMatchObject({
      phase: "failed",
      code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
      recoveryRequired: true,
    });
    expect(JSON.parse(await fs.readFile(ready, "utf8")).operation).toBeNull();
    await c.restart();
    expect(
      await fs.readFile(path.join(displaced, "verified-payload"), "utf8"),
    ).toBe("fixture");
    expect(mocks.helper).not.toHaveBeenCalled();
    expect(mocks.copyApp).toHaveBeenCalledOnce();
    expect(release).not.toHaveBeenCalled();
    await c.close();
  });
  it("holds admission through helper handoff after two fresh idle observations", async () => {
    const recheck = vi.fn(async () => ({ ok: true as const }));
    const controller = await createClassRuntime({
      ...options(),
      acquireAdmission: async () => ({ ok: true, release, recheck }),
    });
    await controller!.initialize();
    await controller!.check();
    await controller!.download();
    await controller!.restart();
    expect(recheck).toHaveBeenCalledTimes(2);
    expect(mocks.helper).toHaveBeenCalledOnce();
    expect(quit).toHaveBeenCalledOnce();
    expect(release).not.toHaveBeenCalled();
    expect(
      JSON.parse(await fs.readFile(ready, "utf8")).operation,
    ).not.toBeNull();
    await controller!.close();
  });
  it.each([
    ["obligationCount", false],
    ["unreadableCount", false],
    ["obligationCount", true],
    ["unreadableCount", true],
  ] as const)(
    "checks durable Desktop work by %s, release failure=%s",
    async (blocker, releaseUnconfirmed) => {
      mocks.exec.mockImplementation(async (file: string, args: string[]) => {
        if (file === "/bin/ps") throw { code: 1, stdout: "", stderr: "" };
        return {
          stdout: JSON.stringify(
            args[0]!.endsWith("update-obligations.mjs")
              ? {
                  drained: false,
                  obligationCount: 0,
                  unreadableCount: 0,
                  changedCount: 0,
                  [blocker]: 1,
                }
              : args[1]!.endsWith("staged.app")
                ? target
                : source,
          ),
        };
      });
      const stopOwnedClients = vi.fn(async () => undefined);
      const controller = await createClassRuntime({
        ...options(),
        acquireAdmission: async (desktopWorkSettled) => {
          // The runtime must settle even an injected successful admission when
          // its independent durable-work check refuses the operation.
          if (releaseUnconfirmed) return { ok: true as const, release };
          const drained = await drainInstalledComputerWork({
            exclusive: (work) => work(),
            desktopWorkSettled,
            taskKeys: async () => [],
            stillCurrent: () => true,
            stopOwnedClients,
          });
          if (!drained.ok) {
            await release();
            return drained;
          }
          return { ok: true as const, release };
        },
      });
      await controller!.initialize();
      await controller!.check();
      await controller!.download();
      mocks.helper.mockClear();
      quit.mockClear();
      release.mockClear();
      if (releaseUnconfirmed)
        release.mockRejectedValue(
          new Error("fixture browser resume unconfirmed"),
        );
      await controller!.restart();
      expect(stopOwnedClients).not.toHaveBeenCalled();
      expect(controller!.snapshot()).toMatchObject({
        phase: "ready",
        blockedBy: releaseUnconfirmed
          ? "UPDATE_BROWSER_RELEASE_UNCONFIRMED"
          : "UPDATE_WORK_PENDING",
      });
      expect(mocks.helper).not.toHaveBeenCalled();
      expect(quit).not.toHaveBeenCalled();
      expect(release).toHaveBeenCalledOnce();
      if (releaseUnconfirmed) {
        await controller!.restart();
        expect(release).toHaveBeenCalledOnce();
        expect(mocks.helper).not.toHaveBeenCalled();
      }
      await controller!.close();
    },
  );
  it.each(["apply-unknown", "apply-ready"] as const)(
    "keeps the real promotion lease through GC after %s returns and closes",
    async (scenario) => {
      let leaseWitness: WeakRef<PromotionLeaseHandle> | undefined;
      const controller = await createClassRuntime({
        ...options(),
        acquireAdmission: async () => {
          const lease = await acquirePromotionLease(
            userData,
            build.buildId,
            "promotion",
          );
          if (!lease) return { ok: false as const, code: "FIXTURE_LEASE_HELD" };
          // No strong test reference may keep the production lease alive.
          leaseWitness = new WeakRef(lease);
          return {
            ok: true as const,
            release: () => releasePromotionLease(lease),
          };
        },
      });
      await controller!.initialize();
      await controller!.check();
      await controller!.download();
      let lostDispatch = 0;
      if (scenario === "apply-unknown") {
        const write = fs.writeFile.bind(fs);
        vi.spyOn(fs, "writeFile").mockImplementation(async (...args) => {
          await write(...args);
          const to = args[0];
          if (
            to === ready &&
            JSON.parse(await fs.readFile(ready, "utf8")).operation
          ) {
            lostDispatch++;
            throw new Error("fixture lost dispatch commit acknowledgment");
          }
        });
      }
      setFlagsFromString("--expose_gc");
      const collect = runInNewContext("gc") as () => void;
      const probe = () =>
        spawnSync(
          process.execPath,
          [
            fileURLToPath(
              new URL("./fixtures/promotion-lease-child.mjs", import.meta.url),
            ),
            userData,
            "probe",
            "competing-promotion",
          ],
          { encoding: "utf8", timeout: 5000, maxBuffer: 65536 },
        );
      try {
        await controller!.restart();
        expect(controller!.snapshot()).toMatchObject(
          scenario === "apply-ready"
            ? { phase: "applying" }
            : { phase: "failed", recoveryRequired: true },
        );
        if (scenario === "apply-unknown") {
          expect(lostDispatch).toBe(1);
          expect(mocks.helper).not.toHaveBeenCalled();
        }
        for (const closing of [false, true]) {
          if (closing) await controller!.close();
          for (let cycle = 0; cycle < 5; cycle += 1) {
            await nextTurn();
            collect();
            await nextTurn();
          }
          const competitor = probe();
          expect(competitor.error).toBeUndefined();
          expect(competitor.signal).toBeNull();
          expect(competitor.status).toBe(1);
          expect(competitor.stdout).toBe("REFUSED\n");
        }
      } finally {
        await controller!.close();
        const lease = leaseWitness?.deref();
        if (lease) await releasePromotionLease(lease);
        const afterCleanup = probe();
        expect(afterCleanup.error).toBeUndefined();
        expect(afterCleanup.signal).toBeNull();
        expect(afterCleanup.status).toBe(0);
        expect(afterCleanup.stdout).toBe("ACQUIRED\nRELEASED\n");
      }
    },
  );

  it.each(["complete", "cleanup-interrupted"] as const)(
    "reconciles a crashed download as %s without another request",
    async (scenario) => {
      mocks.download.mockRejectedValue(new Error("fixture process crash"));
      const first = await createClassRuntime(options());
      await first!.initialize();
      await first!.check();
      await first!.download();
      await first!.close();
      const pending = path.join(
        userData,
        "installed-updates/download-pending.json",
      );
      const intent = JSON.parse(await fs.readFile(pending, "utf8"));
      const stage = intent.download
        ? path.join(
            userData,
            "installed-updates",
            `download-${intent.download.id}`,
          )
        : path.join(userData, "installed-updates", "untracked-old-stage");
      await fs.mkdir(path.join(stage, "github-updates"), { recursive: true });
      await fs.writeFile(
        path.join(stage, "github-updates/partial.zip"),
        "partial bytes",
      );
      const outside = path.join(root, "outside-stage");
      await fs.mkdir(outside);
      await fs.writeFile(path.join(outside, "sentinel"), "keep");
      await fs.symlink(outside, path.join(stage, "outside-link"));
      const predecessor = path.join(
        userData,
        "installed-updates",
        "older-operation",
      );
      await fs.mkdir(predecessor);
      await fs.writeFile(path.join(predecessor, "sentinel"), "rollback");
      const native = mocks.exec.getMockImplementation()!;
      mocks.exec.mockImplementation((file: string, args: string[]) => {
        if (file === "/bin/ps") throw { code: 1, stdout: "", stderr: "" };
        return native(file, args);
      });
      const unlink = fs.unlink.bind(fs);
      if (scenario === "cleanup-interrupted") {
        vi.spyOn(fs, "unlink").mockImplementationOnce(async (file) => {
          expect(file).toBe(pending);
          throw Object.assign(new Error("fixture interrupted acknowledgment"), {
            code: "EIO",
          });
        });
        const interrupted = await createClassRuntime(options());
        await interrupted!.initialize();
        expect(interrupted!.snapshot()).toMatchObject({
          phase: "failed",
          recoveryRequired: true,
        });
        await interrupted!.close();
        vi.mocked(fs.unlink).mockImplementation(unlink);
      }
      const recovered = await createClassRuntime(options());
      await recovered!.initialize();
      expect(recovered!.snapshot()).toMatchObject({
        phase: "failed",
        code: "UPDATE_DOWNLOAD_INTERRUPTED",
        recoveryRequired: false,
      });
      await expect(fs.lstat(stage)).rejects.toMatchObject({ code: "ENOENT" });
      await expect(fs.lstat(pending)).rejects.toMatchObject({ code: "ENOENT" });
      expect(mocks.download).toHaveBeenCalledTimes(1);
      expect(mocks.helper).not.toHaveBeenCalled();
      mocks.discover.mockClear();
      mocks.discover.mockResolvedValue({ ok: true, value: null });
      await recovered!.check(true);
      expect(recovered!.snapshot()).toMatchObject({ phase: "idle" });
      expect(mocks.discover).toHaveBeenCalledTimes(1);
      expect(mocks.download).toHaveBeenCalledTimes(1);
      expect(quit).not.toHaveBeenCalled();
      expect(await fs.readFile(path.join(outside, "sentinel"), "utf8")).toBe(
        "keep",
      );
      expect(
        await fs.readFile(path.join(predecessor, "sentinel"), "utf8"),
      ).toBe("rollback");
      await recovered!.close();
    },
  );

  it("projects measured bytes through the installed runtime and marks verification separately", async () => {
    const completed = await mocks.download();
    const opts = options();
    const shown = (progress: object) =>
      vi.waitFor(() =>
        expect(opts.publish).toHaveBeenLastCalledWith(
          expect.objectContaining({ phase: "downloading", progress }),
        ),
      );
    mocks.download.mockImplementation(async (_manifest, progress) => {
      progress.received(50);
      await shown({
        stage: "transferring",
        receivedBytes: 50,
        totalBytes: 100,
      });
      await progress.verifying();
      await shown({ stage: "verifying" });
      return completed;
    });
    const controller = await createClassRuntime(opts);
    await controller!.initialize();
    await controller!.check();
    await controller!.download();
    expect(controller!.snapshot()).toMatchObject({ phase: "ready" });
    expect(mocks.helper).not.toHaveBeenCalled();
    await controller!.close();
  });

  it.each(["matching", "mismatched", "missing"] as const)(
    "measures the installed plist before accepting a %s build baseline",
    async (scenario) => {
      const { createBuildIdentity } = await vi.importActual<{
        createBuildIdentity: (input: unknown) => unknown;
      }>("../../tooling/build-identity-contract.mjs");
      const app = path.join(slot, "Contents/Resources/app");
      await fs.mkdir(app, { recursive: true });
      await fs.writeFile(
        path.join(app, "build-identity.json"),
        JSON.stringify(createBuildIdentity(build)),
      );
      await fs.writeFile(
        path.join(slot, "Contents/Info.plist"),
        `<?xml version="1.0"?><plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>${build.bundleId}</string>
<key>CFBundleShortVersionString</key><string>${build.version.split("-", 1)[0]}</string>
${scenario === "missing" ? "" : `<key>CFBundleVersion</key><string>${scenario === "matching" ? build.buildVersion : "9"}</string>`}
</dict></plist>`,
      );
      const result = spawnSync(
        process.execPath,
        [path.resolve("tooling/update-slot.mjs"), slot],
        { encoding: "utf8", timeout: 5000, killSignal: "SIGKILL" },
      );
      expect(result.error).toBeUndefined();
      expect(result.signal).toBeNull();
      if (scenario === "matching") {
        expect(result.status, result.stderr).toBe(0);
        expect(JSON.parse(result.stdout)).toMatchObject({
          version: build.version,
        });
      } else {
        expect(result.status).not.toBe(0);
        expect(result.stdout).toBe("");
      }
    },
  );

  it.each([
    "accepted",
    "wrong-path",
    "changed-predecessor",
    "wrong-build",
    "unsafe-receipt",
    "missing-journal",
    "pending-journal",
    "different-journal-receipt",
    "replaced-slot",
    "replaced-predecessor",
    "missing-quarantine",
    "replaced-quarantine",
    "unsafe-container",
    "journal-only-allocate",
    "journal-only-copy",
    "journal-only-installed",
  ])(
    "binds the explicit closed-repair installed baseline (%s)",
    async (scenario) => {
      const operationId = "7".repeat(32);
      const previous = path.join(
        root,
        "Applications",
        `.farol-repair-${operationId}`,
        "previous.app",
      );
      await fs.mkdir(path.dirname(previous), { mode: 0o700 });
      await fs.mkdir(previous, { mode: 0o755 });
      if (scenario === "unsafe-container")
        await fs.chmod(path.dirname(previous), 0o755);
      const predecessor = {
        digest: "8".repeat(64),
        version: "0.0.9-owner.beta.1",
        buildId: "6".repeat(64),
      };
      const receipt = {
        schema: "farol.closed-repair/1",
        operationId,
        phase: "installed",
        destination: slot,
        userData,
        source: predecessor,
        target: source,
        sourceCommit: build.sourceCommit,
        sourceTreeDigest: build.sourceTreeDigest,
        sourceDirty: false,
        previous,
        quarantine: path.join(
          userData,
          `installed-updates-quarantine-${operationId}`,
        ),
        quarantined: true,
        quitDigest: "5".repeat(64),
      };
      if (scenario === "wrong-path")
        receipt.previous = path.join(root, "other.app");
      if (scenario === "wrong-build") receipt.sourceCommit = "0".repeat(40);
      await fs.writeFile(slot + ".repair.json", JSON.stringify(receipt), {
        mode: 0o600,
      });
      if (scenario === "unsafe-receipt")
        await fs.chmod(slot + ".repair.json", 0o644);
      await fs.mkdir(receipt.quarantine, { mode: 0o700 });
      await fs.writeFile(
        path.join(receipt.quarantine, "retained.bin"),
        "unknown retained bytes",
      );
      const slotStat = await fs.lstat(slot);
      const previousStat = await fs.lstat(previous);
      const quarantineStat = await fs.lstat(receipt.quarantine);
      if (scenario !== "missing-journal")
        await fs.writeFile(
          path.join(root, "Applications", ".farol-closed-repair.json"),
          JSON.stringify({
            schema: "farol.closed-repair-journal/1",
            phase:
              scenario === "pending-journal"
                ? "receipt_intent"
                : scenario === "journal-only-allocate"
                  ? "allocate_intent"
                  : scenario === "journal-only-copy"
                    ? "copy_intent"
                    : "installed",
            receipt:
              scenario === "different-journal-receipt"
                ? { ...receipt, quitDigest: "4".repeat(64) }
                : receipt,
            sourceInode: [previousStat.dev, previousStat.ino],
            targetInode:
              scenario === "journal-only-allocate" ||
              scenario === "journal-only-copy"
                ? null
                : [slotStat.dev, slotStat.ino],
            updatesInode: [quarantineStat.dev, quarantineStat.ino],
          }),
          { mode: 0o600 },
        );
      if (scenario.startsWith("journal-only-")) {
        await fs.unlink(slot + ".repair.json");
        // Before repair swaps the slot, the genuine normal receipt still
        // matches the running predecessor. An unresolved journal must fence it.
      }
      if (scenario === "replaced-slot" || scenario === "replaced-predecessor") {
        const changed = scenario === "replaced-slot" ? slot : previous;
        await fs.rename(changed, changed + ".saved");
        await fs.cp(changed + ".saved", changed, { recursive: true });
      }
      if (
        scenario === "missing-quarantine" ||
        scenario === "replaced-quarantine"
      ) {
        await fs.rename(receipt.quarantine, receipt.quarantine + ".saved");
        if (scenario === "replaced-quarantine")
          await fs.cp(receipt.quarantine + ".saved", receipt.quarantine, {
            recursive: true,
          });
      }
      // The old normal promotion receipt refers to the predecessor, not the repair target.
      const original = JSON.parse(
        await fs.readFile(slot + ".receipt.json", "utf8"),
      );
      await fs.writeFile(
        slot + ".receipt.json",
        JSON.stringify({
          ...original,
          artifactSha256: scenario.startsWith("journal-only-")
            ? source.digest
            : predecessor.digest,
          verifiedDestinationSha256: scenario.startsWith("journal-only-")
            ? source.digest
            : predecessor.digest,
        }),
      );
      const measured = mocks.exec.getMockImplementation()!;
      mocks.exec.mockImplementation((file: unknown, args: string[]) =>
        args[0]!.endsWith("update-slot.mjs") && args[1] === previous
          ? Promise.resolve({
              stdout: JSON.stringify(
                scenario === "changed-predecessor"
                  ? { ...predecessor, digest: "0".repeat(64) }
                  : predecessor,
              ),
            })
          : measured(file, args),
      );
      const controller = await createClassRuntime(options());
      await controller!.initialize();
      await controller!.check();
      if (scenario === "accepted") {
        expect(controller!.snapshot().phase).toBe("available");
        await controller!.download();
        expect(controller!.snapshot().phase).toBe("ready");
        expect(mocks.discover).toHaveBeenCalledTimes(1);
      } else {
        expect(controller!.snapshot().phase).toBe("failed");
        expect(mocks.discover).not.toHaveBeenCalled();
        expect(mocks.download).not.toHaveBeenCalled();
        expect(mocks.helper).not.toHaveBeenCalled();
      }
      await controller!.close();
    },
  );

  it.each([
    "changed-bytes",
    "missing-receipt",
    "wrong-destination",
    "writable-receipt",
    "symlink-receipt",
  ] as const)(
    "requires accepted installed bytes before discovery (%s)",
    async (scenario) => {
      const receipt = slot + ".receipt.json";
      if (scenario === "missing-receipt") await fs.unlink(receipt);
      if (scenario === "wrong-destination") {
        const data = JSON.parse(await fs.readFile(receipt, "utf8"));
        await fs.writeFile(
          receipt,
          JSON.stringify({ ...data, destination: slot + ".other" }),
        );
      }
      if (scenario === "writable-receipt") await fs.chmod(receipt, 0o644);
      if (scenario === "symlink-receipt") {
        await fs.rename(receipt, receipt + ".original");
        await fs.symlink(receipt + ".original", receipt);
      }
      if (scenario === "changed-bytes")
        mocks.exec.mockResolvedValue({
          stdout: JSON.stringify({ ...source, digest: "0".repeat(64) }),
        });
      const controller = await createClassRuntime(options());
      await controller!.initialize();
      await controller!.check();
      expect(controller!.snapshot()).toMatchObject({ phase: "failed" });
      expect(mocks.discover).not.toHaveBeenCalled();
      expect(mocks.download).not.toHaveBeenCalled();
      expect(mocks.helper).not.toHaveBeenCalled();
      await controller!.close();
    },
  );

  it("rechecks the accepted source after download before copying or launching a helper", async () => {
    const controller = await prepared();
    const measured = mocks.exec.getMockImplementation()!;
    mocks.exec.mockImplementation((file: unknown, args: string[]) =>
      args[0]!.endsWith("update-slot.mjs") && args[1] === slot
        ? Promise.resolve({
            stdout: JSON.stringify({ ...source, digest: "0".repeat(64) }),
          })
        : measured(file, args),
    );
    await controller.restart();
    expect(mocks.copyApp).not.toHaveBeenCalled();
    expect(mocks.helper).not.toHaveBeenCalled();
    expect(quit).not.toHaveBeenCalled();
    expect(JSON.parse(await fs.readFile(ready, "utf8")).operation).toBeNull();
    await controller.close();
  });

  it.each(["unreadable", "changed-build"] as const)(
    "refuses %s installed identity before GitHub discovery or download",
    async (scenario) => {
      const controller = await createClassRuntime(options());
      await controller!.initialize();
      if (scenario === "unreadable")
        mocks.exec.mockRejectedValue(new Error("UPDATE_SLOT_IDENTITY_INVALID"));
      else mocks.exec.mockResolvedValue({ stdout: JSON.stringify(target) });
      await controller!.check();
      expect(controller!.snapshot()).toMatchObject({ phase: "failed" });
      expect(mocks.discover).not.toHaveBeenCalled();
      expect(mocks.download).not.toHaveBeenCalled();
      expect(mocks.helper).not.toHaveBeenCalled();
      controller!.close();
    },
  );

  it.each(["profile", "ancestor", "update-root"] as const)(
    "refuses a symlinked %s before creating or reading updater state",
    async (kind) => {
      const outside = path.join(root, "unrelated-private-state");
      await fs.mkdir(outside, { mode: 0o700 });
      const sentinel = path.join(outside, "sentinel");
      await fs.writeFile(sentinel, "unchanged", { mode: 0o600 });
      const replaced =
        kind === "profile"
          ? userData
          : kind === "ancestor"
            ? path.dirname(userData)
            : path.join(userData, "installed-updates");
      if (kind !== "update-root")
        await fs.rename(replaced, replaced + ".original");
      if (kind === "ancestor") {
        await fs.mkdir(path.join(outside, "io.github.legrch.farol"), {
          mode: 0o700,
        });
      }
      await fs.symlink(outside, replaced);
      const before = await fs.readdir(outside, { recursive: true });
      const read = vi.spyOn(fs, "open");
      await expect(createClassRuntime(options())).rejects.toThrow(
        "UPDATE_PRIVATE_STATE_INVALID",
      );
      expect(read).not.toHaveBeenCalled();
      expect(await fs.readdir(outside, { recursive: true })).toEqual(before);
      expect(await fs.readFile(sentinel, "utf8")).toBe("unchanged");
      expect(mocks.discover).not.toHaveBeenCalled();
      expect(mocks.download).not.toHaveBeenCalled();
      expect(mocks.helper).not.toHaveBeenCalled();
    },
  );

  it.each(["completed", "cancelled"] as const)(
    "reconciles a %s download on normal Quit and recovers on the next launch",
    async (outcome) => {
      const downloaded = await mocks.download();
      let finish!: (value: unknown) => void;
      mocks.download.mockImplementation(
        () =>
          new Promise((resolve) => {
            finish = resolve;
          }),
      );
      const controller = await createClassRuntime(options());
      await controller!.initialize();
      await controller!.check();
      const checking = controller!.download();
      const pending = path.join(
        userData,
        "installed-updates/download-pending.json",
      );
      await vi.waitFor(async () => {
        expect(await fs.readFile(pending, "utf8")).toContain(manifest.buildId);
        expect(finish).toBeTypeOf("function");
      });
      const closing = controller!.close();
      finish(
        outcome === "completed"
          ? downloaded
          : { ok: false, code: "archive_download_failed" },
      );
      await Promise.all([checking, closing]);
      expect(mocks.giveUp).toHaveBeenCalledTimes(1);
      expect(mocks.cancelPending).toHaveBeenCalledTimes(1);
      await expect(fs.stat(pending)).rejects.toMatchObject({ code: "ENOENT" });
      const restarted = await createClassRuntime(options());
      await restarted!.initialize();
      expect(restarted!.snapshot().phase).toBe(
        outcome === "completed" ? "ready" : "idle",
      );
      expect(mocks.helper).not.toHaveBeenCalled();
      expect(quit).not.toHaveBeenCalled();
    },
  );

  it.each(["before-commit", "after-commit", "cleanup-unknown"] as const)(
    "reconciles retention write failure %s without losing or replaying the archive",
    async (fault) => {
      const rename = fs.rename.bind(fs);
      vi.spyOn(fs, "rename").mockImplementation(async (from, to) => {
        if (to === ready) {
          if (fault === "after-commit") await rename(from, to);
          throw new Error("fixture ready commit failure");
        }
        return rename(from, to);
      });
      if (fault === "cleanup-unknown")
        mocks.discardArchive.mockResolvedValue({
          ok: false,
          certainty: "unknown",
        });
      const first = await createClassRuntime(localOptions());
      await first!.initialize();
      await first!.prepareLocal();
      const state = first!.snapshot();
      vi.mocked(fs.rename).mockImplementation(rename);
      await first!.close();
      const second = await createClassRuntime(options());
      await second!.initialize();
      if (fault === "before-commit") {
        expect(state).toMatchObject({
          phase: "failed",
          code: "UPDATE_READY_PERSIST_FAILED",
          recoveryRequired: false,
        });
        expect(second!.snapshot().phase).toBe("idle");
        expect(mocks.discardArchive).toHaveBeenCalledExactlyOnceWith(
          path.join(root, "local-archive.zip"),
        );
        await expect(
          fs.stat(
            path.join(userData, "installed-updates/download-pending.json"),
          ),
        ).rejects.toMatchObject({ code: "ENOENT" });
      } else {
        expect(state).toMatchObject({
          phase: "failed",
          recoveryRequired: true,
          ...(fault === "after-commit"
            ? { code: "UPDATE_READY_COMMIT_UNKNOWN" }
            : {}),
        });
        expect(second!.snapshot().phase).toBe(
          fault === "after-commit" ? "ready" : "failed",
        );
        if (fault === "after-commit")
          expect(mocks.discardArchive).not.toHaveBeenCalled();
      }
      expect(mocks.importLocal).toHaveBeenCalledTimes(1);
      expect(mocks.helper).not.toHaveBeenCalled();
      await second!.close();
    },
  );

  // Every way the readback after a failed ready write can fail to show that the
  // write did not happen. Each is an unknown commit, reported as itself with
  // recovery required, and neither reclaims the archive nor clears the intent.
  type Leave = (
    realRename: typeof fs.rename,
    from: string,
    to: string,
    spies: { mockRestore(): void }[],
  ) => Promise<void>;
  const leaves =
    (bytes: Buffer | string): Leave =>
    async (_r, _from, to) => {
      await fs.writeFile(to, bytes, { mode: 0o600 });
    };
  const uncertainCommits: [string, Leave][] = [
    ["a null record", leaves("null\n")],
    ["a record with a repeated key", leaves('{"a":1,"a":2}\n')],
    ["a record with invalid UTF-8", leaves(Buffer.from([0x7b, 0xff, 0x7d]))],
    [
      "a record with a byte-order mark",
      leaves(Buffer.from('\ufeff{"schema":"x"}\n')),
    ],
    ["a truncated record", leaves('{"schema":"farol.ready-')],
    [
      "a record that changes while it is read",
      async (realRename, from, to, spies) => {
        await realRename(from, to);
        const lstat = fs.lstat.bind(fs) as (...a: unknown[]) => Promise<any>;
        let seen = 0;
        spies.push(
          vi.spyOn(fs, "lstat").mockImplementation((async (
            file: string,
            ...rest: unknown[]
          ) => {
            const stat = await lstat(file, ...rest);
            if (file !== to || ++seen !== 2) return stat;
            return Object.assign(
              Object.create(Object.getPrototypeOf(stat)),
              stat,
              { mtimeMs: stat.mtimeMs + 1 },
            );
          }) as typeof fs.lstat),
        );
      },
    ],
    [
      "a record that cannot be opened",
      async (realRename, from, to, spies) => {
        await realRename(from, to);
        const open = fs.open.bind(fs) as (...a: unknown[]) => Promise<unknown>;
        spies.push(
          vi.spyOn(fs, "open").mockImplementation((async (
            file: string,
            ...rest: unknown[]
          ) => {
            if (file === to)
              throw Object.assign(new Error("fixture I/O error"), {
                code: "EIO",
              });
            return open(file, ...rest);
          }) as typeof fs.open),
        );
      },
    ],
  ];
  it.each(uncertainCommits)(
    "reports an unknown ready commit as itself when the readback finds %s",
    async (_name, leave) => {
      const rename = fs.rename.bind(fs);
      const spies: { mockRestore(): void }[] = [];
      spies.push(
        vi.spyOn(fs, "rename").mockImplementation(async (from, to) => {
          if (to !== ready) return rename(from, to);
          await leave(rename, from as string, to as string, spies);
          throw new Error("fixture ready commit failure");
        }),
      );
      const first = await createClassRuntime(localOptions());
      await first!.initialize();
      await first!.prepareLocal();
      const state = first!.snapshot();
      for (const spy of spies) spy.mockRestore();
      expect(state).toMatchObject({
        phase: "failed",
        code: "UPDATE_READY_COMMIT_UNKNOWN",
        recoveryRequired: true,
      });
      expect(mocks.discardArchive).not.toHaveBeenCalled();
      await expect(
        fs.stat(path.join(userData, "installed-updates/download-pending.json")),
      ).resolves.toBeDefined();
      await first!.close();
    },
  );

  it("keeps the archive and the intent when a failed retention write finds a download intent with a repeated key", async () => {
    // A last-key-wins decoder would accept this intent as valid, discard the
    // verified stage and report a retryable failure, erasing the recovery
    // evidence that startup (which refuses these bytes) would keep.
    const rename = fs.rename.bind(fs);
    const intentFile = path.join(
      userData,
      "installed-updates/download-pending.json",
    );
    vi.spyOn(fs, "rename").mockImplementation(async (from, to) => {
      if (to === ready) {
        const text = await fs.readFile(intentFile, "utf8");
        await fs.writeFile(intentFile, text.replace("{", '{"schema":"x",'), {
          mode: 0o600,
        });
        throw new Error("fixture ready commit failure");
      }
      return rename(from, to);
    });
    const first = await createClassRuntime(localOptions());
    await first!.initialize();
    await first!.prepareLocal();
    const state = first!.snapshot();
    vi.mocked(fs.rename).mockImplementation(rename);
    expect(state).toMatchObject({ phase: "failed", recoveryRequired: true });
    expect(state).not.toMatchObject({ code: "UPDATE_READY_PERSIST_FAILED" });
    expect(mocks.discardArchive).not.toHaveBeenCalled();
    await expect(fs.stat(intentFile)).resolves.toBeDefined();
    await first!.close();
  });

  it.each([
    [
      "a repeated key",
      (text: string) => Buffer.from(text.replace("{", '{"schema":"x",')),
    ],
    [
      "invalid UTF-8",
      (text: string) =>
        Buffer.concat([
          Buffer.from(text.slice(0, text.lastIndexOf("}"))),
          Buffer.from(',"x":"'),
          Buffer.from([0xff]),
          Buffer.from('"}\n'),
        ]),
    ],
  ])(
    "refuses a ready record with %s at startup and keeps it",
    async (_name, damage) => {
      const first = await createClassRuntime(options());
      await first!.initialize();
      await first!.check();
      await first!.download();
      expect(first!.snapshot().phase).toBe("ready");
      await first!.close();
      const damaged = damage(await fs.readFile(ready, "utf8"));
      await fs.writeFile(ready, damaged, { mode: 0o600 });
      const second = await createClassRuntime(options());
      await second!.initialize();
      expect(second!.snapshot()).toMatchObject({
        phase: "failed",
        recoveryRequired: true,
      });
      expect(await fs.readFile(ready)).toEqual(damaged);
      expect(mocks.helper).not.toHaveBeenCalled();
      await second!.close();
    },
  );

  it.each(["selection", "spawn", "PID sync", "start time", "last admission"])(
    "preserves a replacement ready during helper %s without sending the request",
    async (boundary) => {
      const controller = await prepared();
      const foreign = await fs.readFile(ready);
      const replace = () => writeFileSync(ready, foreign);
      const qualify = mocks.goAdapter.getMockImplementation()!;
      if (boundary === "selection")
        mocks.goAdapter.mockImplementationOnce((...args) => {
          replace();
          return qualify(...args);
        });
      if (boundary === "start time")
        mocks.captureStart.mockImplementation(async (pid) => {
          if (pid === 123) replace();
          return "fixture-start";
        });
      if (boundary === "PID sync") {
        const read = fs.readFile.bind(fs);
        vi.spyOn(fs, "readFile").mockImplementation(async (...args) => {
          const bytes = await read(...args);
          if (args[0] === ready && mocks.helper.mock.calls.length > 0) {
            const record = JSON.parse(String(bytes));
            if (record.operation && record.helper == null) replace();
          }
          return bytes;
        });
      }
      const send = vi.fn();
      mocks.helper.mockImplementation(async (_helper, input, launch) => {
        const operation = {
          operationId: input.operationId,
          pid: 123,
          completion: new Promise(() => undefined),
          observe: () => ({}),
        };
        if (boundary === "spawn") replace();
        await launch.recordSpawn(operation);
        if (boundary === "last admission") replace();
        await launch.beforeRequest();
        send();
        return { status: "ready", operation };
      });
      await controller.restart();
      expect(controller.snapshot()).toMatchObject({
        phase: "failed",
        recoveryRequired: true,
      });
      await controller.restart();
      expect(mocks.helper).toHaveBeenCalledTimes(
        boundary === "selection" ? 0 : 1,
      );
      expect(send).not.toHaveBeenCalled();
      expect(await fs.readFile(ready)).toEqual(foreign);
      expect(release).not.toHaveBeenCalled();
      expect(quit).not.toHaveBeenCalled();
      await controller.close();
    },
  );

  it("recovers the recorded helper after interruption before readiness returns", async () => {
    const first = await prepared();
    let observed!: () => void;
    const atSpawn = new Promise<void>((resolve) => {
      observed = resolve;
    });
    mocks.helper.mockImplementation(async (_path, _input, launchOptions) => {
      await launchOptions?.recordSpawn?.({
        pid: 123,
        completion: new Promise(() => undefined),
        observe: () => ({}),
      });
      observed();
      // The crashed lifetime never resumes. This mock owns no live child or I/O.
      return new Promise(() => undefined);
    });
    void first.restart();
    await atSpawn;
    const dispatched = JSON.parse(await fs.readFile(ready, "utf8"));
    expect(dispatched.helper).toEqual({
      pid: 123,
      processStart: "fixture-start",
    });
    mocks.exec.mockImplementation(async (file: string, args: string[]) => {
      if (file === "/bin/ps") throw { code: 1, stdout: "", stderr: "" };
      return {
        stdout: JSON.stringify(
          args[1]!.endsWith("staged.app") ? target : source,
        ),
      };
    });
    const second = await createClassRuntime(options());
    await second!.initialize();
    expect(second!.snapshot()).toMatchObject({
      phase: "failed",
      recoveryRequired: false,
      code: "UPDATE_ROLLED_BACK",
    });
    await expect(fs.stat(ready)).rejects.toMatchObject({ code: "ENOENT" });
    const saved = JSON.parse(
      await fs.readFile(
        path.join(userData, "installed-updates/last-update.json"),
        "utf8",
      ),
    );
    expect(saved.phase).toBe("rolled_back");
    expect(saved.operation).toEqual(dispatched.operation);
    expect(mocks.helper).toHaveBeenCalledTimes(1);
    expect(mocks.download).toHaveBeenCalledTimes(1);
    expect(quit).not.toHaveBeenCalled();
    await second!.close();
  });

  it.each([
    ["JSON null", () => "null\n"],
    ["truncated JSON", (text: string) => text.slice(0, text.length / 2)],
    ["trailing garbage", (text: string) => `${text}garbage\n`],
    ["an empty file", () => ""],
    ["an object that is not a journal", () => '{"schema":"wrong"}\n'],
    ["a byte-order mark", (text: string) => `\ufeff${text}`],
    ["a repeated key", (text: string) => text.replace("{", '{"schema":"x",')],
  ])(
    "reports a recorded operation's journal with %s as invalid, and keeps the fence",
    async (_name, damage) => {
      const first = await prepared();
      let observed!: () => void;
      const atSpawn = new Promise<void>((resolve) => {
        observed = resolve;
      });
      mocks.helper.mockImplementation(async (_path, _input, launchOptions) => {
        await launchOptions?.recordSpawn?.({
          pid: 123,
          completion: new Promise(() => undefined),
          observe: () => ({}),
        });
        observed();
        return new Promise(() => undefined);
      });
      void first.restart();
      await atSpawn;
      const dispatched = JSON.parse(await fs.readFile(ready, "utf8"));
      const journalFile = path.join(
        userData,
        "installed-updates",
        dispatched.operation.operationId,
        "journal.json",
      );
      // The helper never wrote one before the lifetime died; give it the
      // journal it would have, then damage it.
      const text = `${JSON.stringify({
        schema: "farol.installed-update-journal/1",
        ...dispatched.operation,
        phase: "prepared",
      })}\n`;
      const damaged = damage(text);
      await fs.writeFile(journalFile, damaged, { mode: 0o600 });
      mocks.exec.mockImplementation(async (file: string, args: string[]) => {
        if (file === "/bin/ps") throw { code: 1, stdout: "", stderr: "" };
        return {
          stdout: JSON.stringify(
            args[1]!.endsWith("staged.app") ? target : source,
          ),
        };
      });
      const second = await createClassRuntime(options());
      await second!.initialize();
      expect(second!.snapshot()).toMatchObject({
        phase: "failed",
        recoveryRequired: true,
        code: "UPDATE_OPERATION_JOURNAL_INVALID",
      });
      expect(await fs.readFile(journalFile, "utf8")).toBe(damaged);
      await expect(fs.stat(ready)).resolves.toBeDefined();
      await second!.close();
    },
  );

  it("bounds abandoned extraction directories before invoking a verifier or opening an archive", async () => {
    const { createUpdatePackageVerifier } = await vi.importActual<
      typeof import("../../src/modules/release/infra/native/verifier")
    >("../../src/modules/release/infra/native/verifier");
    const directory = path.join(root, "bounded-extractions");
    await fs.mkdir(directory, { mode: 0o700 });
    for (const name of [
      "farol-update-verify-abandoned1",
      "farol-update-verify-abandoned2",
    ])
      await fs.mkdir(path.join(directory, name));
    const lookup = vi.fn();
    const verifier = createUpdatePackageVerifier({
      stagingParent: directory,
      extractorPath: "/unused",
      verifierPath: "/unused",
      archivePathForHandle: lookup,
    });
    await expect(
      verifier.verifyPackage("opaque", manifest),
    ).rejects.toMatchObject({ code: "stage_capacity" });
    expect(lookup).not.toHaveBeenCalled();
    expect(mocks.exec).not.toHaveBeenCalled();
    expect((await fs.readdir(directory)).sort()).toEqual([
      "farol-update-verify-abandoned1",
      "farol-update-verify-abandoned2",
    ]);
  });

  it("retains the intent and imports nothing more when rejection cleanup is unknown", async () => {
    mocks.importLocal.mockResolvedValue({
      ok: true,
      value: {
        handle: path.join(root, "local-archive.zip"),
        size: manifest.archiveSize,
        sha256: "0".repeat(64),
      },
    });
    mocks.discardArchive.mockResolvedValue({
      ok: false,
      kind: "interrupted",
      certainty: "unknown",
      reason: "stage_cleanup",
    });
    const controller = await createClassRuntime(localOptions());
    await controller!.initialize();
    await controller!.prepareLocal();
    expect(controller!.snapshot()).toMatchObject({
      phase: "failed",
      recoveryRequired: true,
      code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
    });
    await fs.access(
      path.join(userData, "installed-updates/download-pending.json"),
    );
    await controller!.prepareLocal();
    expect(mocks.importLocal).toHaveBeenCalledTimes(1);
    controller!.close();
  });
  it("never enables updates for a task-run copy or redirected installed slot", async () => {
    expect(
      await createClassRuntime({
        ...options(),
        directory: path.join(root, "temporary/Contents/Resources/app"),
      }),
    ).toBeNull();
    expect(mocks.discover).not.toHaveBeenCalled();
  });
  it("persists the exact archive before showing ready and restores Later without another download", async () => {
    const first = await prepared();
    await first.later();
    first.close();
    const retained = JSON.parse(await fs.readFile(ready, "utf8"));
    expect(retained.operation).toBeNull();
    expect(retained.manifest.buildId).toBe(manifest.buildId);
    const second = await createClassRuntime(options());
    await second!.initialize();
    expect(second!.snapshot()).toMatchObject({
      phase: "ready",
      deferred: true,
    });
    expect(mocks.verify).toHaveBeenCalledTimes(1);
    expect(mocks.download).toHaveBeenCalledTimes(1);
    expect(quit).not.toHaveBeenCalled();
  });

  it("retires a ready-only download when its exact build is already installed", async () => {
    const first = await prepared();
    await first.close();
    const record = JSON.parse(await fs.readFile(ready, "utf8"));
    record.manifest = {
      ...record.manifest,
      version: build.version,
      buildVersion: build.buildVersion,
      buildId: build.buildId,
      sourceCommit: build.sourceCommit,
      sourceTreeDigest: build.sourceTreeDigest,
      artifactSha256: source.digest,
      archiveName: `Farol-${build.version}-darwin-arm64.zip`,
    };
    await fs.writeFile(ready, JSON.stringify(record), { mode: 0o600 });
    const second = await createClassRuntime(options());
    await second!.initialize();
    expect(second!.snapshot()).not.toMatchObject({
      phase: "failed",
      code: "UPDATE_RETAINED_VERSION_MISMATCH",
    });
    expect(mocks.reclaimArchive).toHaveBeenCalledExactlyOnceWith(
      record.handle,
      expect.objectContaining({ buildId: build.buildId }),
    );
    await expect(fs.lstat(ready)).rejects.toMatchObject({ code: "ENOENT" });
    expect(mocks.helper).not.toHaveBeenCalled();
    expect(quit).not.toHaveBeenCalled();
    await second!.close();
  });

  it("retires an operation-free older download after a newer build is accepted", async () => {
    const first = await prepared();
    await first.close();
    const record = JSON.parse(await fs.readFile(ready, "utf8"));
    record.manifest = {
      ...record.manifest,
      version: "0.0.9-owner.beta.1",
      buildVersion: "1",
      archiveName: "Farol-0.0.9-owner.beta.1-darwin-arm64.zip",
    };
    await fs.writeFile(ready, JSON.stringify(record), { mode: 0o600 });
    const second = await createClassRuntime(options());
    await second!.initialize();
    expect(second!.snapshot()).toMatchObject({ phase: "idle" });
    expect(mocks.reclaimArchive).toHaveBeenCalledExactlyOnceWith(
      record.handle,
      expect.objectContaining({ version: "0.0.9-owner.beta.1" }),
    );
    await expect(fs.lstat(ready)).rejects.toMatchObject({ code: "ENOENT" });
    expect(mocks.helper).not.toHaveBeenCalled();
    expect(quit).not.toHaveBeenCalled();
    await second!.close();
  });

  it("does not retire an older download that still records a helper", async () => {
    const first = await prepared();
    await first.close();
    const record = JSON.parse(await fs.readFile(ready, "utf8"));
    record.manifest = {
      ...record.manifest,
      version: "0.0.9-owner.beta.1",
      buildVersion: "1",
      archiveName: "Farol-0.0.9-owner.beta.1-darwin-arm64.zip",
    };
    record.helper = { pid: 12345, processStart: "fixture-start" };
    await fs.writeFile(ready, JSON.stringify(record), { mode: 0o600 });
    const original = await fs.readFile(ready);
    const second = await createClassRuntime(options());
    await second!.initialize();
    expect(second!.snapshot()).toMatchObject({
      phase: "failed",
      recoveryRequired: true,
      code: "UPDATE_RETAINED_VERSION_MISMATCH",
    });
    expect(await fs.readFile(ready)).toEqual(original);
    expect(mocks.reclaimArchive).not.toHaveBeenCalled();
    expect(mocks.helper).not.toHaveBeenCalled();
    await second!.close();
  });

  it("preserves an older download when a download intent is unresolved", async () => {
    const first = await prepared();
    await first.close();
    const record = JSON.parse(await fs.readFile(ready, "utf8"));
    record.manifest = {
      ...record.manifest,
      version: "0.0.9-owner.beta.1",
      buildVersion: "1",
      archiveName: "Farol-0.0.9-owner.beta.1-darwin-arm64.zip",
    };
    await fs.writeFile(ready, JSON.stringify(record), { mode: 0o600 });
    const pending = path.join(
      userData,
      "installed-updates/download-pending.json",
    );
    const intent = {
      schema: "farol.update-download-intent/1",
      buildId: record.manifest.buildId,
      archiveSha256: record.manifest.archiveSha256,
    };
    await fs.writeFile(pending, JSON.stringify(intent), { mode: 0o600 });
    const original = await fs.readFile(ready);
    const second = await createClassRuntime(options());
    await second!.initialize();
    expect(second!.snapshot()).toMatchObject({
      phase: "failed",
      recoveryRequired: true,
      code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
    });
    expect(await fs.readFile(ready)).toEqual(original);
    expect(JSON.parse(await fs.readFile(pending, "utf8"))).toEqual(intent);
    expect(mocks.reclaimArchive).not.toHaveBeenCalled();
    expect(mocks.helper).not.toHaveBeenCalled();
    await second!.close();
  });

  it.each([
    "changed-digest",
    "wrong-channel",
    "old-repository",
    "helper-present",
    "cleanup-refused",
  ] as const)(
    "preserves the ready record when same-build retirement is unsafe: %s",
    async (scenario) => {
      const first = await prepared();
      await first.close();
      const record = JSON.parse(await fs.readFile(ready, "utf8"));
      record.manifest = {
        ...record.manifest,
        version: build.version,
        buildVersion: build.buildVersion,
        buildId: build.buildId,
        sourceCommit: build.sourceCommit,
        sourceTreeDigest: build.sourceTreeDigest,
        artifactSha256:
          scenario === "changed-digest" ? "0".repeat(64) : source.digest,
        channel: scenario === "wrong-channel" ? "stable" : manifest.channel,
        repository:
          scenario === "old-repository"
            ? "legrch/farol-releases"
            : manifest.repository,
        archiveName: `Farol-${build.version}-darwin-arm64.zip`,
      };
      if (scenario === "helper-present")
        record.helper = { pid: 12345, processStart: "fixture-start" };
      if (scenario === "cleanup-refused")
        mocks.reclaimArchive.mockResolvedValue({
          ok: false,
          kind: "interrupted",
          certainty: "unknown",
          reason: "stage_cleanup",
        });
      await fs.writeFile(ready, JSON.stringify(record), { mode: 0o600 });
      const original = await fs.readFile(ready);
      const second = await createClassRuntime(options());
      await second!.initialize();
      expect(second!.snapshot()).toMatchObject({
        phase: "failed",
        recoveryRequired: true,
        code:
          scenario === "cleanup-refused"
            ? "UPDATE_ARCHIVE_CLEANUP_UNCONFIRMED"
            : scenario === "wrong-channel"
              ? "UPDATE_RETAINED_MANIFEST_INVALID"
              : "UPDATE_RETAINED_VERSION_MISMATCH",
      });
      expect(await fs.readFile(ready)).toEqual(original);
      if (scenario !== "cleanup-refused")
        expect(mocks.reclaimArchive).not.toHaveBeenCalled();
      expect(mocks.helper).not.toHaveBeenCalled();
      expect(quit).not.toHaveBeenCalled();
      await second!.close();
    },
  );

  it.each(ineligibleTargets)(
    "refuses an ineligible retained target before restoring Ready: %j",
    async (change) => {
      const first = await prepared();
      await first.close();
      const record = JSON.parse(await fs.readFile(ready, "utf8"));
      record.manifest = {
        ...record.manifest,
        ...change,
        archiveName: `Farol-${change.version}-darwin-arm64.zip`,
      };
      await fs.writeFile(ready, JSON.stringify(record), { mode: 0o600 });
      await fs.writeFile(record.handle, "retained archive fixture");
      const originalReady = await fs.readFile(ready);
      const originalArchive = await fs.readFile(record.handle);
      mocks.discardPackage.mockClear();
      const second = await createClassRuntime(options());
      await second!.initialize();
      expect(second!.snapshot()).toMatchObject({
        phase: "failed",
        recoveryRequired: true,
        code: "UPDATE_RETAINED_VERSION_MISMATCH",
      });
      await second!.restart();
      await second!.close();
      expect(await fs.readFile(ready)).toEqual(originalReady);
      expect(await fs.readFile(record.handle)).toEqual(originalArchive);
      expect(mocks.verify).not.toHaveBeenCalled();
      expect(mocks.discardPackage).not.toHaveBeenCalled();
      expect(mocks.discardArchive).not.toHaveBeenCalled();
      expect(mocks.reclaimArchive).not.toHaveBeenCalled();
      expect(mocks.copyApp).not.toHaveBeenCalled();
      expect(mocks.helper).not.toHaveBeenCalled();
      expect(quit).not.toHaveBeenCalled();
      expect(mocks.download).toHaveBeenCalledTimes(1);
    },
  );

  it.each(ineligibleTargets)(
    "refuses an ineligible Ready target again before handoff: %j",
    async (change) => {
      const selected = {
        ...manifest,
        ...change,
        archiveName: `Farol-${change.version}-darwin-arm64.zip`,
      };
      // Discovery/download are doubled so an already-Ready ineligible target
      // reaches the independent handoff guard without a startup refusal.
      mocks.discover.mockResolvedValue({
        ok: true,
        value: { manifest: selected },
      });
      mocks.download.mockResolvedValue({
        ok: true,
        value: {
          handle: path.join(root, "archive.zip"),
          manifest: selected,
          identity: { ...selected, updateChannel: "github-owner-beta" },
          stagedAppPath: staging,
          stagingRoot: path.dirname(staging),
        },
      });
      const controller = await prepared();
      const record = JSON.parse(await fs.readFile(ready, "utf8"));
      await fs.writeFile(record.handle, "retained archive fixture");
      const originalReady = await fs.readFile(ready);
      const originalArchive = await fs.readFile(record.handle);
      mocks.discardPackage.mockClear();
      mocks.captureStart.mockClear();
      await controller.restart();
      expect(controller.snapshot()).toMatchObject({
        phase: "ready",
        blockedBy: "UPDATE_RETAINED_VERSION_MISMATCH",
      });
      expect(release).toHaveBeenCalledTimes(1);
      await controller.close();
      expect(await fs.readFile(ready)).toEqual(originalReady);
      expect(await fs.readFile(record.handle)).toEqual(originalArchive);
      expect(mocks.verify).not.toHaveBeenCalled();
      expect(mocks.discardPackage).not.toHaveBeenCalled();
      expect(mocks.discardArchive).not.toHaveBeenCalled();
      expect(mocks.reclaimArchive).not.toHaveBeenCalled();
      expect(mocks.captureStart).not.toHaveBeenCalled();
      expect(mocks.copyApp).not.toHaveBeenCalled();
      expect(mocks.helper).not.toHaveBeenCalled();
      expect(quit).not.toHaveBeenCalled();
    },
  );

  it.each(["missing-anchor", "changed-source"] as const)(
    "qualifies the accepted source before rejecting a retained version: %s",
    async (scenario) => {
      const first = await prepared();
      await first.close();
      const record = JSON.parse(await fs.readFile(ready, "utf8"));
      record.manifest.buildVersion = build.buildVersion;
      await fs.writeFile(ready, JSON.stringify(record), { mode: 0o600 });
      const originalReady = await fs.readFile(ready);
      if (scenario === "missing-anchor")
        await fs.unlink(slot + ".receipt.json");
      else
        mocks.exec.mockResolvedValue({
          stdout: JSON.stringify({ ...source, digest: "0".repeat(64) }),
        });
      const second = await createClassRuntime(options());
      await second!.initialize();
      expect(second!.snapshot()).toMatchObject({
        phase: "failed",
        recoveryRequired: true,
        code: "UPDATE_SOURCE_IDENTITY_UNCONFIRMED",
      });
      expect(await fs.readFile(ready)).toEqual(originalReady);
      expect(mocks.verify).not.toHaveBeenCalled();
      expect(mocks.helper).not.toHaveBeenCalled();
      await second!.close();
    },
  );

  it.each([
    ["stage_capacity", "known", "UPDATE_VERIFICATION_RECOVERY_REQUIRED"],
    ["stage_cleanup", "unknown", "UPDATE_STAGING_OUTCOME_UNKNOWN"],
  ])(
    "retains an archive after startup verification reports %s",
    async (reason, certainty, code) => {
      const first = await prepared();
      await first.close();
      const original = await fs.readFile(ready);
      mocks.verify.mockResolvedValue({
        ok: false,
        kind: "interrupted",
        reason,
        certainty,
      });
      mocks.discardPackage.mockClear();
      mocks.discardArchive.mockClear();
      mocks.download.mockClear();
      const second = await createClassRuntime(options());
      await second!.initialize();
      expect(second!.snapshot()).toMatchObject({
        phase: "failed",
        recoveryRequired: true,
        code,
      });
      expect(await fs.readFile(ready)).toEqual(original);
      expect(mocks.verify).toHaveBeenCalledTimes(1);
      expect(mocks.discardPackage).not.toHaveBeenCalled();
      expect(mocks.discardArchive).not.toHaveBeenCalled();
      expect(mocks.download).not.toHaveBeenCalled();
      await second!.close();
    },
  );

  it.each([
    [
      "stage_capacity",
      "known",
      "blocked",
      "UPDATE_VERIFICATION_RECOVERY_REQUIRED",
    ],
    ["stage_cleanup", "unknown", "unknown", "UPDATE_STAGING_OUTCOME_UNKNOWN"],
  ])(
    "does not dispatch an update helper after handoff verification reports %s",
    async (reason, certainty, status, code) => {
      const controller = await prepared();
      const original = await fs.readFile(ready);
      mocks.verify.mockResolvedValue({
        ok: false,
        kind: "interrupted",
        reason,
        certainty,
      });
      await controller.restart();
      expect(controller.snapshot()).toMatchObject(
        status === "unknown"
          ? { phase: "failed", code, recoveryRequired: true }
          : { phase: "ready", blockedBy: code },
      );
      expect(mocks.helper).not.toHaveBeenCalled();
      expect(await fs.readFile(ready)).toEqual(original);
      expect(mocks.verify).toHaveBeenCalledTimes(1);
      await controller.close();
    },
  );

  it("reverifies an existing old-feed Ready archive without fetching or rewriting its manifest", async () => {
    const first = await prepared();
    await first.close();
    const record = JSON.parse(await fs.readFile(ready, "utf8"));
    const historical = { ...manifest, repository: "legrch/farol-releases" };
    await fs.writeFile(
      ready,
      JSON.stringify({ ...record, manifest: historical }),
      {
        mode: 0o600,
      },
    );
    mocks.discover.mockClear();
    mocks.download.mockClear();
    const second = await createClassRuntime(options());
    await second!.initialize();
    await second!.check(true);
    expect(second!.snapshot()).toMatchObject({
      phase: "ready",
      deferred: true,
    });
    expect(mocks.verify).toHaveBeenCalledExactlyOnceWith(
      record.handle,
      historical,
    );
    expect(JSON.parse(await fs.readFile(ready, "utf8")).manifest).toEqual(
      historical,
    );
    expect(mocks.discover).not.toHaveBeenCalled();
    expect(mocks.download).not.toHaveBeenCalled();
    expect(mocks.helper).not.toHaveBeenCalled();
    await second!.close();
  });

  it.each(["digest", "version", "buildId"] as const)(
    "refuses an old-feed retained operation with a mismatched target %s",
    async (field) => {
      const first = await prepared();
      await first.close();
      const record = JSON.parse(await fs.readFile(ready, "utf8"));
      await fs.writeFile(
        ready,
        JSON.stringify({
          ...record,
          manifest: { ...manifest, repository: "legrch/farol-releases" },
          operation: {
            operationId: "a".repeat(32),
            source,
            target: {
              ...target,
              [field]: field === "version" ? source.version : "f".repeat(64),
            },
          },
        }),
        { mode: 0o600 },
      );
      const invalid = JSON.parse(await fs.readFile(ready, "utf8")).operation;
      const boundRoot = path.join(
        userData,
        "installed-updates",
        invalid.operationId,
      );
      await fs.mkdir(boundRoot, { mode: 0o700 });
      await fs.writeFile(
        path.join(boundRoot, "slot-binding.json"),
        installedSlotBindingBytes(invalid, "legacy"),
        { mode: 0o600 },
      );
      const retainedBytes = await fs.readFile(ready);
      mocks.discover.mockClear();
      mocks.download.mockClear();
      const second = await createClassRuntime(options());
      await second!.initialize();
      await second!.check(true);
      expect(second!.snapshot()).toMatchObject({
        phase: "failed",
        recoveryRequired: true,
        code: "UPDATE_RETAINED_MANIFEST_INVALID",
      });
      expect(await fs.readFile(ready)).toEqual(retainedBytes);
      expect(mocks.verify).not.toHaveBeenCalled();
      expect(mocks.reclaimArchive).not.toHaveBeenCalled();
      expect(mocks.discover).not.toHaveBeenCalled();
      expect(mocks.download).not.toHaveBeenCalled();
      expect(mocks.helper).not.toHaveBeenCalled();
      await second!.close();
    },
  );
  it("recovers the same archive if the app exits during retention cleanup", async () => {
    let entered!: () => void;
    const atCleanup = new Promise<void>((resolve) => {
      entered = resolve;
    });
    mocks.discardPackage.mockImplementationOnce(async () => {
      entered();
      // Freeze this lifetime at the crash boundary. It never resumes effects.
      await new Promise(() => undefined);
    });
    const first = await createClassRuntime(options());
    await first!.initialize();
    await first!.check();
    void first!.download();
    await atCleanup;
    first!.close();
    const recovered = await createClassRuntime(options());
    await recovered!.initialize();
    expect(recovered!.snapshot()).toMatchObject({
      phase: "ready",
      deferred: true,
    });
    expect(mocks.download).toHaveBeenCalledTimes(1);
    expect(mocks.verify).toHaveBeenCalledExactlyOnceWith(
      path.join(root, "archive.zip"),
      manifest,
    );
    expect(mocks.helper).not.toHaveBeenCalled();
    recovered!.close();
  });
  it.each(["before-copy", "after-copy"])(
    "reconciles an interrupted %s preparation before permitting another helper",
    async (boundary) => {
      const first = await prepared();
      let entered!: () => void;
      let destination = "";
      const atCopy = new Promise<void>((resolve) => {
        entered = resolve;
      });
      mocks.copyApp.mockImplementationOnce(async (from: string, to: string) => {
        destination = to;
        if (boundary === "after-copy") await fs.rename(from, to);
        entered();
        await new Promise(() => undefined);
      });
      void first.restart();
      await atCopy;
      first.close();
      const recorded = JSON.parse(await fs.readFile(ready, "utf8"));
      expect(recorded.preparation).toMatchObject({ source, target });
      expect(recorded.operation).toBeNull();
      const recovered = await createClassRuntime(options());
      await recovered!.initialize();
      expect(recovered!.snapshot()).toMatchObject({
        phase: "ready",
        deferred: true,
      });
      expect(await fs.readdir(path.dirname(destination))).toEqual([
        "slot-binding.json",
      ]);
      expect(
        await fs.readFile(
          path.join(path.dirname(destination), "slot-binding.json"),
        ),
      ).toEqual(installedSlotBindingBytes(recorded.preparation, "legacy"));
      expect(
        JSON.parse(await fs.readFile(ready, "utf8")).preparation,
      ).toBeUndefined();
      expect(mocks.download).toHaveBeenCalledTimes(1);
      expect(mocks.copyApp).toHaveBeenCalledTimes(1);
      expect(mocks.helper).not.toHaveBeenCalled();
      expect(quit).not.toHaveBeenCalled();
      recovered!.close();
    },
  );
  it.each(["journal", "source"])(
    "does not reclaim preparation when %s contradicts its pre-dispatch identity",
    async (conflict) => {
      const first = await prepared();
      first.close();
      const operationId = "7".repeat(32);
      const opRoot = path.join(userData, "installed-updates", operationId);
      await fs.mkdir(path.join(opRoot, "staged.app"), {
        recursive: true,
        mode: 0o700,
      });
      await fs.chmod(opRoot, 0o700);
      await fs.writeFile(path.join(opRoot, "staged.app/payload"), "keep");
      await fs.writeFile(
        path.join(opRoot, "slot-binding.json"),
        installedSlotBindingBytes({ operationId, source, target }, "legacy"),
        { mode: 0o600 },
      );
      const record = JSON.parse(await fs.readFile(ready, "utf8"));
      await fs.writeFile(
        ready,
        JSON.stringify({
          ...record,
          preparation: { operationId, source, target },
        }),
      );
      if (conflict === "journal")
        await fs.writeFile(path.join(opRoot, "journal.json"), "{}", {
          mode: 0o600,
        });
      else mocks.exec.mockResolvedValue({ stdout: JSON.stringify(target) });
      const recovered = await createClassRuntime(options());
      await recovered!.initialize();
      expect(recovered!.snapshot()).toMatchObject({
        phase: "failed",
        recoveryRequired: true,
        code: "UPDATE_PREPARATION_UNRECONCILED",
      });
      expect(
        await fs.readFile(path.join(opRoot, "staged.app/payload"), "utf8"),
      ).toBe("keep");
      expect(mocks.verify).not.toHaveBeenCalled();
      expect(mocks.helper).not.toHaveBeenCalled();
      recovered!.close();
    },
  );
  it("reconciles an interrupted ready-record commit without downloading or sending again", async () => {
    const unlink = fs.unlink.bind(fs);
    const pending = path.join(
      userData,
      "installed-updates/download-pending.json",
    );
    vi.spyOn(fs, "unlink").mockImplementationOnce(async (file) => {
      expect(file).toBe(pending);
      throw Object.assign(new Error("fixture interrupted unlink"), {
        code: "EIO",
      });
    });
    const first = await createClassRuntime(options());
    await first!.initialize();
    await first!.check();
    await first!.download();
    expect(first!.snapshot()).toMatchObject({
      phase: "failed",
      recoveryRequired: true,
    });
    await fs.access(ready);
    expect(JSON.parse(await fs.readFile(pending, "utf8")).download.phase).toBe(
      "verifying",
    );
    vi.mocked(fs.unlink).mockImplementation(unlink);
    first!.close();
    const recovered = await createClassRuntime(options());
    await recovered!.initialize();
    expect(recovered!.snapshot()).toMatchObject({
      phase: "ready",
      deferred: true,
    });
    await expect(fs.lstat(pending)).rejects.toMatchObject({ code: "ENOENT" });
    expect(mocks.download).toHaveBeenCalledTimes(1);
    expect(mocks.verify).toHaveBeenCalledTimes(1);
    expect(mocks.helper).not.toHaveBeenCalled();
    expect(quit).not.toHaveBeenCalled();
  });
  it.each(["buildId", "archiveSha256"])(
    "does not reconcile a different pending %s",
    async (field) => {
      const first = await prepared();
      first.close();
      await fs.writeFile(
        path.join(userData, "installed-updates/download-pending.json"),
        JSON.stringify({
          schema: "farol.update-download-intent/1",
          buildId: manifest.buildId,
          archiveSha256: manifest.archiveSha256,
          [field]: "0".repeat(64),
        }),
        { mode: 0o600 },
      );
      const recovered = await createClassRuntime(options());
      await recovered!.initialize();
      expect(recovered!.snapshot()).toMatchObject({
        phase: "failed",
        recoveryRequired: true,
        code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
      });
      expect(mocks.verify).not.toHaveBeenCalled();
      expect(mocks.download).toHaveBeenCalledTimes(1);
    },
  );
  it("releases successful extraction stages on ready, restore and after copying", async () => {
    const first = await prepared();
    const handle = path.join(root, "archive.zip");
    expect(mocks.discardPackage).toHaveBeenCalledExactlyOnceWith(handle);
    first.close();
    const second = await createClassRuntime(options());
    await second!.initialize();
    expect(mocks.discardPackage).toHaveBeenCalledTimes(2);
    mocks.copyApp.mockImplementationOnce(async (from: string, to: string) => {
      expect(mocks.discardPackage).toHaveBeenCalledTimes(2);
      await fs.rename(from, to);
    });
    mocks.helper.mockImplementationOnce(async () => {
      expect(mocks.discardPackage).toHaveBeenCalledTimes(3);
      return {
        status: "ready",
        operation: { pid: 123, completion: new Promise(() => undefined) },
      };
    });
    await second!.restart();
    expect(mocks.verify).toHaveBeenCalledTimes(2);
    expect(mocks.discardPackage).toHaveBeenCalledTimes(3);
    expect(quit).toHaveBeenCalledTimes(1);
  });
  it("preserves intent when successful extraction cleanup is uncertain", async () => {
    mocks.discardPackage.mockRejectedValue(
      new Error("fixture cleanup uncertainty"),
    );
    const first = await createClassRuntime(options());
    await first!.initialize();
    await first!.check();
    await first!.download();
    expect(first!.snapshot()).toMatchObject({
      phase: "failed",
      recoveryRequired: true,
    });
    await fs.access(
      path.join(userData, "installed-updates/download-pending.json"),
    );
    await fs.access(ready);
    first!.close();
    const recovered = await createClassRuntime(options());
    await recovered!.initialize();
    await recovered!.check(true);
    expect(mocks.download).toHaveBeenCalledTimes(1);
    expect(mocks.verify).not.toHaveBeenCalled();
    expect(mocks.helper).not.toHaveBeenCalled();
  });
  it("does not dispatch or retry after uncertain cleanup of a copied stage", async () => {
    const controller = await prepared();
    mocks.discardPackage.mockRejectedValueOnce(
      new Error("fixture cleanup uncertainty"),
    );
    await controller.restart();
    expect(controller.snapshot()).toMatchObject({
      phase: "failed",
      recoveryRequired: true,
      code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
    });
    await controller.restart();
    const recovered = await createClassRuntime(options());
    await recovered!.initialize();
    await recovered!.restart();
    expect(recovered!.snapshot()).toMatchObject({
      phase: "failed",
      recoveryRequired: true,
      code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
    });
    expect(mocks.helper).not.toHaveBeenCalled();
    expect(quit).not.toHaveBeenCalled();
  });
  it("restores an intact retained update when physical reads return short chunks", async () => {
    const first = await prepared();
    first.close();
    const open = fs.open.bind(fs);
    let reads = 0;
    vi.spyOn(fs, "open").mockImplementation(async (...args) => {
      const handle = await open(...args);
      if (args[0] !== ready) return handle;
      return new Proxy(handle, {
        get(target, property) {
          if (property === "read")
            return (
              buffer: Buffer,
              offset: number,
              length: number,
              position: number,
            ) => {
              reads++;
              return target.read(buffer, offset, Math.min(length, 7), position);
            };
          const value = Reflect.get(target, property, target) as unknown;
          return typeof value === "function" ? value.bind(target) : value;
        },
      });
    });
    const second = await createClassRuntime(options());
    await second!.initialize();
    expect(second!.snapshot()).toMatchObject({
      phase: "ready",
      deferred: true,
    });
    expect(reads).toBeGreaterThan(1);
    expect(mocks.download).toHaveBeenCalledTimes(1);
    expect(mocks.helper).not.toHaveBeenCalled();
  });
  it("retains an uncertain download across restart and never compensates with another download", async () => {
    mocks.download.mockRejectedValue(new Error("lost stage cleanup receipt"));
    mocks.reconcile.mockResolvedValue("UPDATE_DOWNLOAD_PRODUCER_UNCONFIRMED");
    const first = await createClassRuntime(options());
    await first!.initialize();
    await first!.check();
    await first!.download();
    expect(first!.snapshot()).toMatchObject({
      phase: "failed",
      recoveryRequired: true,
    });
    first!.close();
    const second = await createClassRuntime(options());
    await second!.initialize();
    await second!.check(true);
    expect(second!.snapshot()).toMatchObject({
      phase: "failed",
      recoveryRequired: true,
    });
    expect(mocks.download).toHaveBeenCalledTimes(1);
    expect(mocks.helper).not.toHaveBeenCalled();
  });

  it("does not launch the helper when existing work is not drained and releases admission", async () => {
    const controller = await prepared();
    mocks.exec.mockResolvedValue({
      stdout: JSON.stringify({
        drained: false,
        obligationCount: 1,
        unreadableCount: 0,
        changedCount: 0,
      }),
    });
    await controller.restart();
    expect(controller.snapshot()).toMatchObject({
      phase: "ready",
      blockedBy: "UPDATE_WORK_PENDING",
    });
    expect(release).toHaveBeenCalledTimes(1);
    expect(mocks.helper).not.toHaveBeenCalled();
    expect(quit).not.toHaveBeenCalled();
  });
  it("reports a fenced release failure without inventing a helper handoff or retrying release", async () => {
    const controller = await prepared();
    mocks.exec.mockResolvedValue({
      stdout: JSON.stringify({
        drained: false,
        obligationCount: 1,
        unreadableCount: 0,
        changedCount: 0,
      }),
    });
    release.mockRejectedValue(new Error("fixture browser resume unconfirmed"));
    await controller.restart();
    expect(controller.snapshot()).toMatchObject({
      phase: "ready",
      blockedBy: "UPDATE_BROWSER_RELEASE_UNCONFIRMED",
    });
    expect(JSON.parse(await fs.readFile(ready, "utf8")).operation).toBeNull();
    await controller.restart();
    expect(controller.snapshot()).toMatchObject({
      phase: "ready",
      blockedBy: "UPDATE_BROWSER_RELEASE_UNCONFIRMED",
    });
    expect(release).toHaveBeenCalledOnce();
    expect(mocks.helper).not.toHaveBeenCalled();
    expect(quit).not.toHaveBeenCalled();
  });
  it.each(["ENOSPC", "EIO"])(
    "keeps admission after an unanswered stage with %s and leaves recovery to startup",
    async (errno) => {
      const controller = await prepared();
      mocks.copyApp.mockRejectedValueOnce(
        Object.assign(new Error("fixture stage interrupted"), { code: errno }),
      );
      await controller.restart();
      expect(controller.snapshot()).toMatchObject({
        phase: "failed",
        code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
        recoveryRequired: true,
      });
      const bytes = await fs.readFile(ready, "utf8");
      const record = JSON.parse(bytes);
      expect(record.operation).toBeNull();
      expect(record.preparation.operationId).toMatch(/^[a-f0-9]{32}$/u);
      expect(record.stagedIdentity).toBeDefined();
      await controller.restart();
      expect(await fs.readFile(ready, "utf8")).toEqual(bytes);
      expect(release).not.toHaveBeenCalled();
      expect(mocks.copyApp).toHaveBeenCalledOnce();
      expect(mocks.helper).not.toHaveBeenCalled();
      expect(quit).not.toHaveBeenCalled();
      await controller.close();
    },
  );
  it("keeps unknown local preparation effects unknown when browser release also fails", async () => {
    const controller = (await createClassRuntime(localOptions()))!;
    await controller.initialize();
    await controller.prepareLocal();
    expect(controller.snapshot().phase).toBe("ready");
    mocks.copyApp.mockRejectedValue(new Error("fixture copy interrupted"));
    vi.spyOn(fs, "rm").mockRejectedValue(
      new Error("fixture cleanup unconfirmed"),
    );
    release.mockRejectedValue(new Error("fixture browser resume unconfirmed"));
    await controller.restart();
    expect(controller.snapshot()).toMatchObject({
      phase: "failed",
      code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
      recoveryRequired: true,
    });
    expect(mocks.helper).not.toHaveBeenCalled();
    expect(release).not.toHaveBeenCalled();
    expect(quit).not.toHaveBeenCalled();
  });
  it.each(["ENOSPC", "EIO"])(
    "keeps a local staging copy failure with %s unknown for recovery",
    async (errno) => {
      const controller = (await createClassRuntime(localOptions()))!;
      await controller.initialize();
      await controller.prepareLocal();
      mocks.copyApp.mockRejectedValueOnce(
        Object.assign(new Error(`fixture staging ${errno}`), { code: errno }),
      );
      await controller.restart();
      expect(controller.snapshot()).toMatchObject({
        phase: "failed",
        code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
        recoveryRequired: true,
      });
      const bytes = await fs.readFile(ready, "utf8");
      const record = JSON.parse(bytes);
      expect(record.operation).toBeNull();
      expect(record.preparation.operationId).toMatch(/^[a-f0-9]{32}$/u);
      expect(record.stagedIdentity).toBeDefined();
      await controller.restart();
      expect(await fs.readFile(ready, "utf8")).toBe(bytes);
      expect(mocks.copyApp).toHaveBeenCalledOnce();
      expect(mocks.helper).not.toHaveBeenCalled();
      expect(release).not.toHaveBeenCalled();
      expect(quit).not.toHaveBeenCalled();
      await controller.close();
    },
  );
  it.each(["copy failure", "final denial", "confirmed refusal"] as const)(
    "preserves a foreign staged directory after local %s and no-engine startup",
    async (boundary) => {
      let staged = "";
      const replaceStage = async () => {
        const record = JSON.parse(await fs.readFile(ready, "utf8"));
        const operation = record.preparation ?? record.operation;
        expect(record.stagedIdentity).toBeDefined();
        staged = path.join(
          path.dirname(ready),
          operation.operationId,
          "staged.app",
        );
        if (boundary !== "copy failure")
          await fs.rename(staged, `${staged}.original`);
        await fs.mkdir(staged, { mode: 0o700 });
        await fs.writeFile(path.join(staged, "sentinel"), "foreign");
      };
      const recheck = vi.fn().mockResolvedValue({ ok: true });
      if (boundary === "copy failure") {
        mocks.copyApp.mockImplementationOnce(async () => {
          await replaceStage();
          await fs.rename(staging, staged);
        });
      } else if (boundary === "final denial") {
        recheck
          .mockImplementationOnce(async () => ({ ok: true }))
          .mockImplementationOnce(async () => {
            await replaceStage();
            return { ok: false, code: "UPDATE_BROWSER_DRAFT" };
          });
      } else {
        mocks.helper.mockImplementationOnce(
          async (_path, _request, options) => {
            const operation = {
              pid: 123,
              completion: Promise.resolve({
                code: 70,
                signal: null,
                protocolError: null,
                terminal: {
                  phase: "refused" as const,
                  error: "process_identity",
                },
              }),
            };
            await options?.recordSpawn?.(operation);
            await replaceStage();
            return { status: "refused", reason: "process_identity", operation };
          },
        );
      }
      const first = (await createClassRuntime({
        ...localOptions(),
        acquireAdmission: async () => ({ ok: true, release, recheck }),
      }))!;
      await first.initialize();
      await first.prepareLocal();
      await first.restart();
      expect(first.snapshot()).toMatchObject({
        phase: "failed",
        recoveryRequired: true,
      });
      expect(staged).not.toBe("");
      expect(await fs.readdir(staged)).toEqual(["sentinel"]);
      const bytes = await fs.readFile(ready, "utf8");
      expect(JSON.parse(bytes).stagedIdentity).toBeDefined();
      await first.restart();
      expect(await fs.readFile(ready, "utf8")).toBe(bytes);
      expect(await fs.readFile(path.join(staged, "sentinel"), "utf8")).toBe(
        "foreign",
      );
      expect(mocks.copyApp).toHaveBeenCalledOnce();
      expect(mocks.helper).toHaveBeenCalledTimes(
        boundary === "confirmed refusal" ? 1 : 0,
      );
      expect(release).not.toHaveBeenCalled();
      expect(quit).not.toHaveBeenCalled();
      await first.close();
      const next = (await createClassRuntime(localOptions()))!;
      await next.initialize();
      expect(next.snapshot()).toMatchObject({
        phase: "failed",
        recoveryRequired: true,
      });
      await next.restart();
      expect(await fs.readFile(ready, "utf8")).toBe(bytes);
      expect(await fs.readFile(path.join(staged, "sentinel"), "utf8")).toBe(
        "foreign",
      );
      expect(mocks.copyApp).toHaveBeenCalledOnce();
      expect(mocks.helper).toHaveBeenCalledTimes(
        boundary === "confirmed refusal" ? 1 : 0,
      );
      expect(release).not.toHaveBeenCalled();
      await next.close();
    },
  );
  it("leaves a dispatch whose helper never started as a preparation the next start can end", async () => {
    mocks.helper.mockImplementationOnce(async () => ({
      status: "not_started",
      reason: "helper_spawn_failed",
      operation: {
        pid: null,
        completion: Promise.resolve({
          code: -35,
          signal: null,
          protocolError: "helper_spawn_failed",
          terminal: null,
        }),
      },
    }));
    const controller = (await createClassRuntime(localOptions()))!;
    await controller.initialize();
    await controller.prepareLocal();
    await controller.restart();
    // The copy is still there, so this lifetime neither claims a clean result
    // nor tries again.
    expect(controller.snapshot()).toMatchObject({
      phase: "failed",
      code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
      recoveryRequired: true,
    });
    const bytes = await fs.readFile(ready, "utf8");
    const record = JSON.parse(bytes);
    // An operation naming no process holds the app closed until the Mac restarts.
    expect(record.operation).toBeNull();
    expect(record.helper ?? null).toBeNull();
    expect(record.preparation.operationId).toMatch(/^[a-f0-9]{32}$/u);
    expect(record.stagedIdentity).toBeDefined();
    const root = path.dirname(ready);
    const id = record.preparation.operationId;
    expect(
      JSON.parse(
        await fs.readFile(path.join(root, `${id}-refusal.json`), "utf8"),
      ),
    ).toMatchObject({ code: "helper_spawn_failed" });
    await fs.access(path.join(root, id, "staged.app"));
    await controller.restart();
    expect(await fs.readFile(ready, "utf8")).toBe(bytes);
    expect(mocks.helper).toHaveBeenCalledOnce();
    expect(release).not.toHaveBeenCalled();
    expect(quit).not.toHaveBeenCalled();
    await controller.close();
  });
  it("classifies an admission exception before helper dispatch and retains the refusal", async () => {
    const acquireAdmission = vi.fn(async () => {
      throw new Error("fixture admission release unconfirmed");
    });
    const controller = await createClassRuntime({
      ...options(),
      acquireAdmission,
    });
    await controller!.initialize();
    await controller!.check();
    await controller!.download();
    await controller!.restart();
    expect(controller!.snapshot()).toMatchObject({
      phase: "ready",
      blockedBy: "UPDATE_BROWSER_RELEASE_UNCONFIRMED",
    });
    await controller!.restart();
    expect(acquireAdmission).toHaveBeenCalledOnce();
    expect(mocks.helper).not.toHaveBeenCalled();
  });
  it("settles admission when native cleanup and its durable failure record both reject", async () => {
    const controller = await prepared();
    mocks.discardPackage.mockClear();
    mocks.captureExecution.mockRejectedValueOnce(
      new Error("fixture private image failed before preparation"),
    );
    mocks.discardPackage.mockRejectedValue(
      new Error("fixture native cleanup failed"),
    );
    const rename = fs.rename.bind(fs);
    vi.spyOn(fs, "rename").mockImplementation(async (from, to) => {
      if (String(to).endsWith("package-cleanup-pending.json"))
        throw new Error("fixture cleanup record failed");
      return rename(from, to);
    });
    await controller.restart();
    expect(controller.snapshot()).toMatchObject({
      phase: "failed",
      code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
      recoveryRequired: true,
    });
    expect(mocks.discardPackage).toHaveBeenCalledOnce();
    expect(release).toHaveBeenCalledOnce();
    expect(mocks.helper).not.toHaveBeenCalled();
    expect(quit).not.toHaveBeenCalled();
  });
  it("reads and stages physical app bytes through raw filesystem boundaries", async () => {
    const controller = await prepared();
    await controller.restart();
    const record = JSON.parse(await fs.readFile(ready, "utf8"));
    const staged = path.join(
      userData,
      "installed-updates",
      record.operation.operationId,
      "staged.app",
    );
    expect(mocks.helper.mock.calls[0]![1]).toMatchObject({
      stagedIdentity: {
        device: record.stagedIdentity.dev,
        inode: record.stagedIdentity.ino,
        birthtimeNs: record.stagedIdentity.birthtimeNs,
      },
    });
    expect(record.stagedIdentity.ino).toBe(
      String((await fs.lstat(staged, { bigint: true })).ino),
    );
    expect(mocks.copyApp).toHaveBeenCalledExactlyOnceWith(
      expect.stringContaining(staging + ".verified-"),
      staged,
    );
    expect(
      await fs.readFile(path.join(staged, "verified-payload"), "utf8"),
    ).toBe("fixture");
    for (const call of mocks.exec.mock.calls.filter(
      (call) => call[0] !== "/bin/ps",
    )) {
      expect(call[2].env).toMatchObject({
        ELECTRON_RUN_AS_NODE: "1",
        ELECTRON_NO_ASAR: "1",
      });
    }
  });
  it("retains admission when the dispatch record commits but its acknowledgment is lost", async () => {
    const first = await prepared();
    const write = fs.writeFile.bind(fs);
    vi.spyOn(fs, "writeFile").mockImplementation(async (...args) => {
      await write(...args);
      const to = args[0];
      if (
        to === ready &&
        JSON.parse(await fs.readFile(ready, "utf8")).operation
      )
        throw new Error("fixture lost dispatch commit acknowledgment");
    });
    await first.restart();
    expect(first.snapshot()).toMatchObject({
      phase: "failed",
      recoveryRequired: true,
      code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
    });
    const disputed = await fs.readFile(ready, "utf8");
    expect(JSON.parse(disputed).operation.operationId).toMatch(
      /^[a-f0-9]{32}$/u,
    );
    expect(release).not.toHaveBeenCalled();
    expect(mocks.helper).not.toHaveBeenCalled();
    await first.restart();
    expect(mocks.copyApp).toHaveBeenCalledTimes(1);
    expect(await fs.readFile(ready, "utf8")).toEqual(disputed);
    first.close();
    const second = await createClassRuntime(options());
    await second!.initialize();
    await second!.restart();
    expect(second!.snapshot()).toMatchObject({
      phase: "failed",
      recoveryRequired: true,
    });
    expect(mocks.helper).not.toHaveBeenCalled();
    expect(mocks.copyApp).toHaveBeenCalledTimes(1);
    second!.close();
  });
  it("durably records intent before helper dispatch and quits only after exact readiness", async () => {
    const controller = await prepared();
    mocks.helper.mockImplementation(async () => {
      const retained = JSON.parse(await fs.readFile(ready, "utf8"));
      expect(retained.operation.source).toEqual(source);
      expect(retained.operation.target).toEqual(target);
      expect(quit).not.toHaveBeenCalled();
      return {
        status: "ready",
        operation: { pid: 123, completion: new Promise(() => undefined) },
      };
    });
    await controller.restart();
    expect(quit).toHaveBeenCalledTimes(1);
    expect(release).not.toHaveBeenCalled();
    expect(controller.snapshot().phase).toBe("applying");
  });
  it.each([false, true])(
    "preserves a confirmed no-spawn result through cleanup interruption=%s",
    async (interrupted) => {
      const first = await prepared();
      mocks.helper.mockResolvedValueOnce({
        status: "not_started",
        reason: "helper_spawn_failed",
        operation: {
          pid: null,
          completion: Promise.resolve({
            code: -2,
            signal: null,
            terminal: null,
            protocolError: "helper_spawn_failed",
          }),
        },
      });
      const remove = fs.rm.bind(fs);
      if (interrupted)
        vi.spyOn(fs, "rm").mockRejectedValueOnce(
          new Error("fixture cleanup interruption"),
        );
      await first.restart();
      expect(quit).not.toHaveBeenCalled();
      expect(mocks.helper).toHaveBeenCalledTimes(1);
      expect(JSON.parse(await fs.readFile(ready, "utf8")).operation).toBeNull();
      if (interrupted) {
        expect(first.snapshot()).toMatchObject({
          phase: "failed",
          recoveryRequired: true,
        });
        expect(
          JSON.parse(await fs.readFile(ready, "utf8")).preparation,
        ).toMatchObject({ source, target });
        vi.mocked(fs.rm).mockImplementation(remove);
      } else {
        expect(first.snapshot()).toMatchObject({
          phase: "ready",
          blockedBy: "UPDATE_HELPER_NOT_STARTED",
        });
        expect(release).toHaveBeenCalledTimes(1);
      }
      first.close();
      const next = await createClassRuntime(options());
      await next!.initialize();
      expect(next!.snapshot()).toMatchObject({
        phase: "ready",
        deferred: true,
      });
      expect(mocks.helper).toHaveBeenCalledTimes(1);
      expect(mocks.download).toHaveBeenCalledTimes(1);
      next!.close();
    },
  );

  it("does not turn a no-PID unknown outcome into a known non-launch", async () => {
    const controller = await prepared();
    mocks.helper.mockResolvedValueOnce({
      status: "outcome_unknown",
      reason: "helper_process_error",
      operation: {
        pid: null,
        completion: Promise.resolve({
          code: -2,
          signal: null,
          terminal: null,
          protocolError: "helper_process_error",
        }),
      },
    });
    await controller.restart();
    expect(controller.snapshot()).toMatchObject({
      phase: "failed",
      recoveryRequired: true,
    });
    controller.close();
    const next = await createClassRuntime(options());
    await next!.initialize();
    expect(next!.snapshot()).toMatchObject({
      phase: "failed",
      recoveryRequired: true,
    });
    expect(mocks.helper).toHaveBeenCalledTimes(1);
    expect(quit).not.toHaveBeenCalled();
    expect(release).not.toHaveBeenCalled();
    next!.close();
  });

  it("keeps a confirmed pre-readiness refusal retryable across app lifetimes", async () => {
    const controller = await prepared();
    mocks.helper.mockImplementationOnce(async (_path, _request, options) => {
      const operation = {
        pid: 123,
        completion: Promise.resolve({
          code: 70,
          signal: null,
          protocolError: null,
          terminal: { phase: "refused" as const, error: "process_identity" },
        }),
      };
      await options?.recordSpawn?.(operation);
      return { status: "refused", reason: "process_identity", operation };
    });
    await controller.restart();
    expect(controller.snapshot()).toMatchObject({
      phase: "ready",
      blockedBy: "UPDATE_HELPER_REFUSED",
    });
    expect(release).toHaveBeenCalledTimes(1);
    expect(quit).not.toHaveBeenCalled();
    const refusedId = mocks.helper.mock.calls[0]![1].operationId;
    await expect(
      fs.lstat(
        path.join(userData, "installed-updates", refusedId, "staged.app"),
      ),
    ).rejects.toMatchObject({ code: "ENOENT" });
    expect(JSON.parse(await fs.readFile(ready, "utf8")).operation).toBeNull();
    expect(
      JSON.parse(
        await fs.readFile(
          path.join(userData, "installed-updates", `${refusedId}-refusal.json`),
          "utf8",
        ),
      ),
    ).toMatchObject({
      action: "apply",
      operation: { operationId: refusedId },
      code: "process_identity",
    });
    controller.close();
    const next = await createClassRuntime(options());
    await next!.initialize();
    expect(next!.snapshot()).toMatchObject({ phase: "ready" });
    expect(mocks.helper).toHaveBeenCalledTimes(1);
    await next!.restart();
    expect(mocks.helper).toHaveBeenCalledTimes(2);
    expect(mocks.helper.mock.calls[1]![1].operationId).not.toBe(refusedId);
    expect(quit).toHaveBeenCalledTimes(1);
    expect(mocks.download).toHaveBeenCalledTimes(1);
  });
  it("recovers confirmed refusal after the staged copy was removed but the final ready write failed", async () => {
    const first = await prepared();
    mocks.helper.mockImplementationOnce(async (_path, _request, options) => {
      const operation = {
        pid: 123,
        completion: Promise.resolve({
          code: 70,
          signal: null,
          protocolError: null,
          terminal: { phase: "refused" as const, error: "process_identity" },
        }),
      };
      await options?.recordSpawn?.(operation);
      return { status: "refused", reason: "process_identity", operation };
    });
    const write = fs.writeFile.bind(fs);
    vi.spyOn(fs, "writeFile").mockImplementation(
      async (file, data, options) => {
        if (file === ready && mocks.helper.mock.calls.length === 1) {
          const next = JSON.parse(String(data));
          if (next.operation === null && next.preparation === undefined)
            throw new Error(
              "fixture crash after reclamation before final ready commit",
            );
        }
        return write(file, data, options);
      },
    );
    await first.restart();
    expect(first.snapshot()).toMatchObject({
      phase: "failed",
      recoveryRequired: true,
    });
    const op = mocks.helper.mock.calls[0]![1];
    await expect(
      fs.stat(
        path.join(userData, "installed-updates", op.operationId, "staged.app"),
      ),
    ).rejects.toMatchObject({ code: "ENOENT" });
    first.close();
    vi.mocked(fs.writeFile).mockRestore();
    const next = await createClassRuntime(options());
    await next!.initialize();
    expect(next!.snapshot()).toMatchObject({ phase: "ready", deferred: true });
    expect(mocks.helper).toHaveBeenCalledTimes(1);
    expect(quit).not.toHaveBeenCalled();
    expect(mocks.download).toHaveBeenCalledTimes(1);
    next!.close();
  });

  it.each(["helper", "home"])(
    "keeps a real %s preflight failure known and recoverable without spawning",
    async (failure) => {
      const first = await prepared();
      const actual = await vi.importActual<
        typeof import("../../src/modules/release/infra/native/helper")
      >("../../src/modules/release/infra/native/helper");
      mocks.helper.mockImplementationOnce(async (_path, request) => {
        if (failure === "home")
          vi.mocked(os.userInfo).mockReturnValueOnce({
            ...os.userInfo(),
            uid: -1,
          });
        return actual.startInstalledUpdateHelper(
          {
            kind: "go",
            helper: {
              buildId: build.buildId,
              qualify: async () => {
                if (failure === "helper")
                  throw new Error("UPDATE_EXECUTION_RESOURCES_UNCONFIRMED");
                return path.join(root, "never-spawned-farol-backend");
              },
              remeasure: async () =>
                path.join(root, "never-spawned-farol-backend"),
            },
          },
          request,
        );
      });
      await first.restart();
      expect(first.snapshot()).toMatchObject({
        phase: "ready",
        blockedBy: "UPDATE_HELPER_NOT_STARTED",
      });
      expect(release).toHaveBeenCalledTimes(1);
      expect(quit).not.toHaveBeenCalled();
      expect(JSON.parse(await fs.readFile(ready, "utf8")).operation).toBeNull();
      first.close();
      const next = await createClassRuntime(options());
      await next!.initialize();
      expect(next!.snapshot()).toMatchObject({
        phase: "ready",
        deferred: true,
      });
      expect(mocks.helper).toHaveBeenCalledTimes(1);
      next!.close();
    },
  );

  it("reconciles an interrupted confirmed-refusal cleanup before a later explicit attempt", async () => {
    const controller = await prepared();
    mocks.helper.mockImplementationOnce(async (_path, _request, options) => {
      const operation = {
        pid: 123,
        completion: Promise.resolve({
          code: 70,
          signal: null,
          protocolError: null,
          terminal: { phase: "refused" as const, error: "process_identity" },
        }),
      };
      await options?.recordSpawn?.(operation);
      return { status: "refused", reason: "process_identity", operation };
    });
    const remove = fs.rm.bind(fs);
    const removal = vi
      .spyOn(fs, "rm")
      .mockImplementation(async (file, options) => {
        if (String(file).endsWith("/staged.app"))
          throw Object.assign(new Error("fixture cleanup denied"), {
            code: "EPERM",
          });
        return remove(file, options);
      });
    await controller.restart();
    expect(controller.snapshot()).toMatchObject({
      phase: "failed",
      recoveryRequired: true,
    });
    expect(
      JSON.parse(await fs.readFile(ready, "utf8")).preparation,
    ).toMatchObject({ source, target });
    expect(release).not.toHaveBeenCalled();
    expect(quit).not.toHaveBeenCalled();
    controller.close();
    removal.mockRestore();
    const next = await createClassRuntime(options());
    await next!.initialize();
    expect(next!.snapshot()).toMatchObject({
      phase: "ready",
      deferred: true,
    });
    expect(mocks.helper).toHaveBeenCalledTimes(1);
    expect(mocks.download).toHaveBeenCalledTimes(1);
    next!.close();
  });
  it("does not turn a refusal without terminal exit into a retry after the bounded wait", async () => {
    const controller = await prepared();
    mocks.helper.mockResolvedValue({
      status: "refused",
      reason: "process_identity",
      operation: { pid: 123, completion: new Promise(() => undefined) },
    });
    await controller.restart();
    expect(controller.snapshot()).toMatchObject({
      phase: "failed",
      recoveryRequired: true,
    });
    expect(release).not.toHaveBeenCalled();
    expect(quit).not.toHaveBeenCalled();
    expect(mocks.helper).toHaveBeenCalledTimes(1);
  }, 6000);

  for (const completion of [
    {
      code: 70,
      signal: null,
      protocolError: "terminal_output_invalid",
      terminal: null,
    },
    {
      code: null,
      signal: "SIGTERM",
      protocolError: null,
      terminal: { phase: "refused", error: "process_identity" },
    },
    {
      code: 70,
      signal: null,
      protocolError: null,
      terminal: { phase: "prepared", error: "process_identity" },
    },
  ]) {
    it(`retains refusal intent without an exact pre-mutation terminal result ${JSON.stringify(completion)}`, async () => {
      const controller = await prepared();
      mocks.helper.mockResolvedValue({
        status: "refused",
        reason: "process_identity",
        operation: { pid: 123, completion: Promise.resolve(completion) },
      });
      await controller.restart();
      await controller.restart();
      expect(controller.snapshot()).toMatchObject({
        phase: "failed",
        recoveryRequired: true,
      });
      expect(release).not.toHaveBeenCalled();
      expect(quit).not.toHaveBeenCalled();
      expect(mocks.helper).toHaveBeenCalledTimes(1);
      expect(
        JSON.parse(await fs.readFile(ready, "utf8")).operation,
      ).not.toBeNull();
    });
  }
  // Versions up to 0.5.34 could go back to the earlier version, and could ask
  // their helper to finish an update. Nothing starts either any more, but the
  // record of one that was cut short may still be here. The helper it names,
  // the journal and the installed content settle it; nothing is launched.
  for (const action of ["recover", "rollback"] as const) {
    it.each([
      ["ended", "settled"],
      ["ended-start-unread", "settled"],
      ["ended-journal-moved", "settled"],
      ["never-started", "settled"],
      ["running", "fenced"],
      ["running-start-unread", "fenced"],
      ["unreadable", "fenced"],
      ["installed-changed", "fenced"],
      ["helper-unnamed", "fenced"],
      ["never-started-journal-moved", "fenced"],
      ["never-started-journal-null", "fenced"],
      ["never-started-journal-bom", "fenced"],
      ["never-started-journal-repeat", "fenced"],
      ["cleanup-interrupted", "fenced"],
    ] as const)(
      `reads an old ${action} record: %s is %s`,
      async (scenario, result) => {
        const first = await prepared();
        await first.restart();
        await first.close();
        const { operation: op } = JSON.parse(await fs.readFile(ready, "utf8"));
        const updateRoot = path.join(userData, "installed-updates");
        const opRoot = path.join(updateRoot, op.operationId);
        const journalFile = path.join(opRoot, "journal.json");
        const intentFile = path.join(updateRoot, "restore-pending.json");
        // A recovery was asked over an unfinished update, a rollback over a
        // settled one.
        const current = action === "rollback" ? target : source;
        const journal = {
          schema: "farol.installed-update-journal/1",
          ...op,
          phase: action === "rollback" ? "completed" : "prepared",
        };
        await fs.writeFile(journalFile, JSON.stringify(journal), {
          mode: 0o600,
        });
        const helperStart = "Wed Sep 30 04:00:00 2026";
        let installed = current;
        mocks.exec.mockImplementation(async (file: string, args: string[]) => {
          if (file !== "/bin/ps") return { stdout: JSON.stringify(installed) };
          if (args[1] === "234" && scenario.startsWith("running"))
            return { stdout: helperStart, stderr: "" };
          if (args[1] === "234" && scenario === "unreadable")
            throw { code: "EPERM", stdout: "", stderr: "" };
          throw { code: 1, stdout: "", stderr: "" };
        });
        const currentOptions = {
          ...options(),
          build: {
            ...build,
            version: current.version,
            buildId: current.buildId,
          },
        };
        if (action === "rollback") {
          const settled = await createClassRuntime(currentOptions);
          await settled!.initialize();
          expect(settled!.snapshot()).toMatchObject({ phase: "idle" });
          await settled!.close();
        }
        await fs.writeFile(
          intentFile,
          JSON.stringify({
            schema: "farol.update-restore-intent/1",
            action,
            operation: op,
            priorPhase: journal.phase,
            ...(scenario.startsWith("never-started")
              ? { notStartedAt: current, helper: null }
              : scenario === "helper-unnamed"
                ? { helper: null }
                : {
                    installedBefore: current,
                    helper: {
                      pid: 234,
                      processStart: scenario.endsWith("start-unread")
                        ? null
                        : helperStart,
                    },
                  }),
          }),
          { mode: 0o600 },
        );
        if (scenario.endsWith("journal-moved"))
          await fs.writeFile(
            journalFile,
            JSON.stringify({ ...journal, phase: "rollback_started" }),
          );
        if (scenario.endsWith("journal-null"))
          await fs.writeFile(journalFile, "null\n");
        if (scenario.endsWith("journal-bom"))
          await fs.writeFile(journalFile, `\ufeff${JSON.stringify(journal)}\n`);
        if (scenario.endsWith("journal-repeat"))
          await fs.writeFile(
            journalFile,
            JSON.stringify(journal).replace("{", '{"schema":"x",'),
          );
        if (scenario === "installed-changed")
          installed = { ...current, digest: "0".repeat(64) };
        const intent = await fs.readFile(intentFile);
        const journalBytes = await fs.readFile(journalFile);
        const unlink = fs.unlink.bind(fs);
        if (scenario === "cleanup-interrupted")
          vi.spyOn(fs, "unlink").mockImplementation(async (file) => {
            if (file === intentFile)
              throw new Error("fixture interrupted cleanup");
            return unlink(file);
          });
        quit.mockClear();
        const next = await createClassRuntime(currentOptions);
        await next!.initialize();
        const exitFile = path.join(opRoot, "restore-exit.json");
        if (result === "settled") {
          // Without a helper of its own, a recovery leaves the update it was
          // asked for, which this start settles like any other.
          expect(next!.snapshot()).toMatchObject(
            scenario === "never-started" && action === "recover"
              ? {
                  phase: "failed",
                  code: "UPDATE_ROLLED_BACK",
                  recoveryRequired: false,
                }
              : { phase: "idle" },
          );
          await expect(fs.stat(intentFile)).rejects.toMatchObject({
            code: "ENOENT",
          });
          await expect(fs.stat(ready)).rejects.toMatchObject({
            code: "ENOENT",
          });
          expect(JSON.parse(await fs.readFile(journalFile, "utf8")).phase).toBe(
            action === "rollback" ? "completed" : "rolled_back",
          );
          if (scenario === "ended" || scenario === "ended-start-unread")
            expect(
              JSON.parse(await fs.readFile(exitFile, "utf8")),
            ).toMatchObject({
              action,
              operation: op,
              code: "helper_exited_without_journal_change",
              helper: {
                pid: 234,
                processStart: scenario === "ended" ? helperStart : null,
              },
            });
          else
            await expect(fs.stat(exitFile)).rejects.toMatchObject({
              code: "ENOENT",
            });
        } else {
          expect(next!.snapshot()).toMatchObject({
            phase: "failed",
            recoveryRequired: true,
            ...(scenario === "never-started-journal-moved"
              ? { code: "UPDATE_RECOVERY_IDENTITY_MISMATCH" }
              : scenario.startsWith("never-started")
                ? { code: "UPDATE_OPERATION_JOURNAL_INVALID" }
                : {}),
          });
          expect(await fs.readFile(intentFile)).toEqual(intent);
          if (scenario !== "cleanup-interrupted")
            expect(await fs.readFile(journalFile)).toEqual(journalBytes);
          await next!.restart();
        }
        await next!.close();
        if (scenario === "cleanup-interrupted") {
          vi.mocked(fs.unlink).mockImplementation(unlink);
          const retry = await createClassRuntime(currentOptions);
          await retry!.initialize();
          expect(retry!.snapshot()).toMatchObject({ phase: "idle" });
          await expect(fs.stat(intentFile)).rejects.toMatchObject({
            code: "ENOENT",
          });
          await retry!.close();
        }
        expect(mocks.helper).toHaveBeenCalledTimes(1);
        expect(mocks.download).toHaveBeenCalledTimes(1);
        expect(quit).not.toHaveBeenCalled();
      },
    );
  }

  it.each(["absent", "unreadable", "present"])(
    "keeps the original helper PID when start-time capture fails, then reconciles only %s",
    async (observation) => {
      const first = await prepared();
      mocks.captureStart
        .mockResolvedValueOnce("fixture-start")
        .mockRejectedValueOnce(new Error("fixture process readback failed"));
      await first.restart();
      expect(first.snapshot()).toMatchObject({
        phase: "failed",
        recoveryRequired: true,
      });
      expect(quit).not.toHaveBeenCalled();
      const record = JSON.parse(await fs.readFile(ready, "utf8"));
      expect(record.helper).toEqual({ pid: 123, processStart: null });
      await fs.writeFile(
        path.join(
          userData,
          "installed-updates",
          record.operation.operationId,
          "helper.log.jsonl",
        ),
        '{"phase":"waiting_for_exit"}\n',
        { mode: 0o600 },
      );
      expect(mocks.helper).toHaveBeenCalledTimes(1);
      first.close();
      mocks.exec.mockImplementation(async (file: string, args: string[]) => {
        if (file === "/bin/ps") {
          if (observation === "absent")
            throw { code: 1, stdout: "", stderr: "" };
          if (observation === "unreadable")
            throw { code: "EPERM", stdout: "", stderr: "" };
          return { stdout: "Wed Sep 30 04:00:00 2026", stderr: "" };
        }
        return {
          stdout: JSON.stringify(
            args[1]!.endsWith("staged.app") ? target : source,
          ),
        };
      });
      const second = await createClassRuntime(options());
      await second!.initialize();
      if (observation === "absent") {
        expect(second!.snapshot()).toMatchObject({
          phase: "failed",
          recoveryRequired: false,
          code: "UPDATE_ROLLED_BACK",
        });
        await expect(fs.stat(ready)).rejects.toMatchObject({ code: "ENOENT" });
        // The unexchanged staged target stays evidence; the operation is settled.
        await fs.access(
          path.join(
            userData,
            "installed-updates",
            record.operation.operationId,
            "staged.app",
          ),
        );
      } else {
        expect(second!.snapshot()).toMatchObject({
          phase: "failed",
          recoveryRequired: true,
          code: "UPDATE_HELPER_EXIT_UNCONFIRMED",
        });
        await second!.restart();
        expect(JSON.parse(await fs.readFile(ready, "utf8")).operation).toEqual(
          record.operation,
        );
      }
      expect(mocks.helper).toHaveBeenCalledTimes(1);
      expect(mocks.download).toHaveBeenCalledTimes(1);
      second!.close();
    },
  );
  it("keeps a reconciled pre-mutation exit recoverable if its cleanup is interrupted", async () => {
    const first = await prepared();
    mocks.captureStart
      .mockResolvedValueOnce("fixture-start")
      .mockRejectedValueOnce(new Error("fixture readback failed"));
    await first.restart();
    first.close();
    mocks.exec.mockImplementation(async (file: string, args: string[]) => {
      if (file === "/bin/ps") throw { code: 1, stdout: "", stderr: "" };
      return {
        stdout: JSON.stringify(
          args[1]!.endsWith("staged.app") ? target : source,
        ),
      };
    });
    mocks.reclaimArchive.mockResolvedValueOnce({
      ok: false,
      certainty: "unknown",
      kind: "interrupted",
      reason: "stage_cleanup",
    });
    const second = await createClassRuntime(options());
    await second!.initialize();
    expect(second!.snapshot()).toMatchObject({
      phase: "failed",
      recoveryRequired: true,
    });
    expect(
      JSON.parse(await fs.readFile(ready, "utf8")).operation,
    ).toMatchObject({ source, target });
    second!.close();
    const third = await createClassRuntime(options());
    await third!.initialize();
    expect(third!.snapshot()).toMatchObject({
      phase: "failed",
      recoveryRequired: false,
      code: "UPDATE_ROLLED_BACK",
    });
    expect(mocks.copyApp).toHaveBeenCalledTimes(1);
    expect(mocks.helper).toHaveBeenCalledTimes(1);
    expect(mocks.download).toHaveBeenCalledTimes(1);
    third!.close();
  });
  it("does not Quit or dispatch twice after unknown handoff, including the next app lifetime", async () => {
    const controller = await prepared();
    mocks.helper.mockResolvedValue({
      status: "outcome_unknown",
      operation: { pid: 123, completion: new Promise(() => undefined) },
    });
    await controller.restart();
    await controller.restart();
    expect(controller.snapshot()).toMatchObject({
      phase: "failed",
      recoveryRequired: true,
    });
    expect(quit).not.toHaveBeenCalled();
    const second = await createClassRuntime(options());
    await second!.initialize();
    await second!.check(true);
    await second!.restart();
    expect(second!.snapshot()).toMatchObject({
      phase: "failed",
      recoveryRequired: true,
    });
    expect(mocks.helper).toHaveBeenCalledTimes(1);
  });
  it.each([
    "corrupt",
    "replaced",
    "alive",
    "missing-witness",
    "interrupted",
    "mismatched-witness",
    "unexpected-predecessor",
  ] as const)(
    "settles known source content while retaining rejected evidence (%s)",
    async (scenario) => {
      const first = await prepared();
      await first.restart();
      await first.close();
      const { operation: op } = JSON.parse(await fs.readFile(ready, "utf8"));
      const opRoot = path.join(userData, "installed-updates", op.operationId);
      const rejected = path.join(opRoot, "failed.app");
      await fs.rename(path.join(opRoot, "staged.app"), rejected);
      await fs.writeFile(path.join(rejected, "verified-payload"), "corrupt");
      const metadata = await fs.lstat(rejected, { bigint: true });
      await fs.writeFile(
        path.join(opRoot, "journal.json"),
        JSON.stringify({
          schema: "farol.installed-update-journal/1",
          ...op,
          phase:
            scenario === "interrupted" ? "rollback_started" : "rolled_back",
        }),
        { mode: 0o600 },
      );
      if (scenario !== "missing-witness")
        await fs.writeFile(
          path.join(opRoot, "rejected-target.json"),
          JSON.stringify({
            schema: "farol.rejected-update-target/1",
            ...op,
            ...(scenario === "mismatched-witness"
              ? { operationId: "b".repeat(32) }
              : {}),
            directoryIdentity: {
              device: String(metadata.dev),
              inode: String(metadata.ino),
            },
          }),
          { mode: 0o600 },
        );
      if (scenario === "unexpected-predecessor")
        await fs.mkdir(path.join(opRoot, "previous.app"));
      if (scenario === "replaced") {
        await fs.rename(rejected, rejected + ".original");
        await fs.mkdir(rejected);
        await fs.writeFile(
          path.join(rejected, "verified-payload"),
          "replacement",
        );
      }
      const measured = mocks.exec.getMockImplementation()!;
      mocks.exec.mockImplementation((file: string, args: string[]) => {
        if (file === "/bin/ps") {
          if (scenario === "alive")
            return Promise.resolve({ stdout: "fixture-start", stderr: "" });
          return Promise.reject({ code: 1, stdout: "", stderr: "" });
        }
        if (args[1] === rejected)
          throw new Error("Rejected target is not an accepted build");
        return measured(file, args);
      });
      const next = await createClassRuntime(options());
      await next!.initialize();
      if (scenario !== "alive") {
        expect(next!.snapshot()).toMatchObject({
          phase: "failed",
          recoveryRequired: false,
          code: "UPDATE_ROLLED_BACK",
        });
        expect(
          mocks.exec.mock.calls.some((call) => call[1]?.[1] === rejected),
        ).toBe(false);
      } else {
        expect(next!.snapshot()).toMatchObject({
          phase: "failed",
          recoveryRequired: true,
        });
        await fs.access(ready);
        expect(mocks.reclaimArchive).not.toHaveBeenCalled();
      }
      await next!.check(true);
      expect(mocks.download).toHaveBeenCalledTimes(1);
      expect(mocks.helper).toHaveBeenCalledTimes(1);
      expect(
        await fs.readFile(path.join(rejected, "verified-payload"), "utf8"),
      ).toBe(scenario === "replaced" ? "replacement" : "corrupt");
      await next!.close();
    },
  );

  for (const phase of [
    null,
    "prepared",
    "predecessor_saved",
    "new_installed",
    "verified",
    "launch_requested",
    "completed",
    "rollback_started",
    "rolled_back",
    "cancelled",
    "cancel_launch_requested",
    "cancel_completed",
    "rollback_launch_requested",
    "rollback_completed",
  ] as const) {
    for (const installed of ["source", "target", "neither"] as const) {
      it(`self-heals ${phase} from installed content: ${installed}`, async () => {
        const first = await prepared();
        await first.restart();
        const op = JSON.parse(await fs.readFile(ready, "utf8")).operation;
        const journal = path.join(
          userData,
          "installed-updates",
          op.operationId,
          "journal.json",
        );
        if (phase !== null)
          await fs.writeFile(
            journal,
            JSON.stringify({
              schema: "farol.installed-update-journal/1",
              ...op,
              phase,
            }),
            { mode: 0o600 },
          );
        await first.close();
        const current =
          installed === "target"
            ? target
            : installed === "source"
              ? source
              : { ...source, digest: "0".repeat(64) };
        mocks.exec.mockImplementation(async (file: string, args: string[]) => {
          if (file === "/bin/ps") throw { code: 1, stdout: "", stderr: "" };
          return {
            stdout: JSON.stringify(
              args[1]!.endsWith("staged.app")
                ? installed === "target"
                  ? source
                  : target
                : current,
            ),
          };
        });
        const next = await createClassRuntime({
          ...options(),
          build: {
            ...build,
            version: current.version,
            buildId: current.buildId,
          },
        });
        await next!.initialize();
        if (installed === "neither") {
          expect(next!.snapshot()).toMatchObject({
            phase: "failed",
            recoveryRequired: true,
            code: "UPDATE_RECOVERY_IDENTITY_MISMATCH",
          });
          if (phase !== null)
            expect(JSON.parse(await fs.readFile(journal, "utf8")).phase).toBe(
              phase,
            );
          else
            await expect(fs.stat(journal)).rejects.toMatchObject({
              code: "ENOENT",
            });
        } else {
          expect(next!.snapshot()).toMatchObject(
            installed === "target"
              ? { phase: "idle" }
              : {
                  phase: "failed",
                  recoveryRequired: false,
                  code: "UPDATE_ROLLED_BACK",
                },
          );
          expect(JSON.parse(await fs.readFile(journal, "utf8")).phase).toBe(
            installed === "target" ? "completed" : "rolled_back",
          );
          await expect(fs.stat(ready)).rejects.toMatchObject({
            code: "ENOENT",
          });
          expect(mocks.helper).toHaveBeenCalledTimes(1);
        }
        await next!.close();
        if (installed !== "neither") {
          for (let restart = 0; restart < 2; restart++) {
            const reopened = await createClassRuntime({
              ...options(),
              build: {
                ...build,
                version: current.version,
                buildId: current.buildId,
              },
            });
            await reopened!.initialize();
            expect(reopened!.snapshot()).toMatchObject({ phase: "idle" });
            expect(JSON.parse(await fs.readFile(journal, "utf8")).phase).toBe(
              installed === "target" ? "completed" : "rolled_back",
            );
            await reopened!.close();
          }
          expect(mocks.helper).toHaveBeenCalledTimes(1);
        }
      });
    }
  }

  it.each([
    ["JSON-null", "source"],
    ["JSON-null", "target"],
    ["drain-note", "source"],
    ["drain-note", "target"],
  ] as const)(
    "preserves present %s journal and archive for installed %s",
    async (kind, installed) => {
      const first = await prepared();
      await first.restart();
      await first.close();
      const record = JSON.parse(await fs.readFile(ready, "utf8"));
      const journal = path.join(
        userData,
        "installed-updates",
        record.operation.operationId,
        "journal.json",
      );
      const raw = `${JSON.stringify(
        kind === "JSON-null"
          ? null
          : {
              ...record.operation,
              schema: "farol.installed-update-journal/1",
              phase: "prepared",
              note: "predecessor_drain_unconfirmed",
            },
      )}\n`;
      await fs.writeFile(journal, raw, { mode: 0o600 });
      const current = installed === "target" ? target : source;
      mocks.exec.mockImplementation(async (file: string) => {
        if (file === "/bin/ps") throw { code: 1, stdout: "", stderr: "" };
        return { stdout: JSON.stringify(current) };
      });
      const next = await createClassRuntime({
        ...options(),
        build: { ...build, version: current.version, buildId: current.buildId },
      });
      await next!.initialize();
      expect(next!.snapshot()).toMatchObject({
        phase: "failed",
        recoveryRequired: true,
      });
      expect(await fs.readFile(journal, "utf8")).toBe(raw);
      expect(JSON.parse(await fs.readFile(ready, "utf8"))).toEqual(record);
      expect(mocks.reclaimArchive).not.toHaveBeenCalled();
      expect(mocks.helper).toHaveBeenCalledTimes(1);
      await next!.close();
    },
  );

  it.each([
    "rollback_started",
    "rollback_launch_requested",
    "rolled_back",
    "rollback_completed",
  ])(
    "P1 reconciles restored source with pending restore and stale target receipt at %s",
    async (phase) => {
      const first = await prepared();
      await first.restart();
      await first.close();
      const record = JSON.parse(await fs.readFile(ready, "utf8"));
      const op = record.operation;
      const updateRoot = path.join(userData, "installed-updates");
      const journalFile = path.join(updateRoot, op.operationId, "journal.json");
      await fs.writeFile(
        journalFile,
        JSON.stringify({
          schema: "farol.installed-update-journal/1",
          ...op,
          phase,
        }),
        { mode: 0o600 },
      );
      // A settled receipt never owns the staged directory.
      const { stagedIdentity, ...receipt } = record;
      expect(stagedIdentity).toBeDefined();
      await fs.writeFile(
        path.join(updateRoot, "last-update.json"),
        JSON.stringify({
          ...receipt,
          observedAt: "2026-10-22T00:00:00.000Z",
          phase: "completed",
          runningBuildId: target.buildId,
        }),
        { mode: 0o600 },
      );
      await fs.unlink(ready);
      await fs.writeFile(
        path.join(updateRoot, "restore-pending.json"),
        JSON.stringify({
          schema: "farol.update-restore-intent/1",
          action: "rollback",
          operation: op,
          priorPhase: "completed",
          installedBefore: target,
          helper: { pid: 234, processStart: "Thu Oct 22 00:00:00 2026" },
        }),
        { mode: 0o600 },
      );
      mocks.exec.mockImplementation(async (file: string) => {
        if (file === "/bin/ps") throw { code: 1, stdout: "", stderr: "" };
        return { stdout: JSON.stringify(source) };
      });
      for (let restart = 0; restart < 3; restart++) {
        const next = await createClassRuntime(options());
        await next!.initialize();
        expect(next!.snapshot()).toMatchObject({ phase: "idle" });
        expect(JSON.parse(await fs.readFile(journalFile, "utf8")).phase).toBe(
          "rolled_back",
        );
        expect(
          JSON.parse(
            await fs.readFile(
              path.join(updateRoot, "last-update.json"),
              "utf8",
            ),
          ).runningBuildId,
        ).toBe(source.buildId);
        await expect(
          fs.stat(path.join(updateRoot, "restore-pending.json")),
        ).rejects.toMatchObject({ code: "ENOENT" });
        await next!.close();
      }
      expect(mocks.helper).toHaveBeenCalledTimes(1);
    },
  );

  describe("a restore intent holding JSON null", () => {
    // `restore-pending.json` present with `null` is a present, invalid record,
    // never the absence of a restore. Only ENOENT means no restore is pending.
    it.each([
      ["JSON null", "null\n"],
      ["a malformed object", "{}\n"],
      ["a valid intent", validRestoreIntentText],
    ])(
      "refuses an apply before any dispatch record or helper while %s is present",
      async (_name, text) => {
        const acquireAdmission = vi.fn(async () => ({
          ok: true as const,
          release,
        }));
        const controller = (await createClassRuntime({
          ...options(),
          acquireAdmission,
        }))!;
        await controller.initialize();
        await controller.check();
        await controller.download();
        expect(controller.snapshot().phase).toBe("ready");
        const intentPath = path.join(
          userData,
          "installed-updates/restore-pending.json",
        );
        await fs.writeFile(intentPath, text, { mode: 0o600 });
        const readyBefore = await fs.readFile(ready);
        await controller.restart();
        // The destructive admission (window and connector release) never runs.
        expect(acquireAdmission).not.toHaveBeenCalled();
        expect(mocks.helper).not.toHaveBeenCalled();
        expect(quit).not.toHaveBeenCalled();
        expect(controller.snapshot()).toMatchObject({
          phase: "ready",
          blockedBy: "UPDATE_RESTORE_NOT_READY",
        });
        expect(await fs.readFile(ready)).toEqual(readyBefore);
        expect(await fs.readFile(intentPath, "utf8")).toBe(text);
        await controller.close();
      },
    );

    it("uses a restore intent that the record schema accepts", () => {
      expect(
        RestoreIntent.safeParse(JSON.parse(validRestoreIntentText)).success,
      ).toBe(true);
    });

    it("reruns the apply fence after a transient filesystem error instead of staying blocked", async () => {
      const acquireAdmission = vi.fn(async () => ({
        ok: true as const,
        release,
      }));
      const controller = (await createClassRuntime({
        ...options(),
        acquireAdmission,
      }))!;
      await controller.initialize();
      await controller.check();
      await controller.download();
      expect(controller.snapshot().phase).toBe("ready");
      const lstat = fs.lstat.bind(fs);
      let failing = true;
      vi.spyOn(fs, "lstat").mockImplementation(async (file, ...args) => {
        if (failing && String(file).endsWith("restore-pending.json"))
          throw Object.assign(new Error("fixture transient read error"), {
            code: "EIO",
          });
        return lstat(file, ...args);
      });
      await controller.restart();
      expect(controller.snapshot()).toMatchObject({
        phase: "ready",
        blockedBy: "UPDATE_RESTORE_NOT_READY",
      });
      expect(acquireAdmission).not.toHaveBeenCalled();
      expect(mocks.helper).not.toHaveBeenCalled();
      failing = false;
      // An explicit check restores the action; the next restart reads the fence
      // again, finds no record and dispatches.
      await controller.check(true);
      expect(controller.snapshot()).toMatchObject({
        phase: "ready",
        blockedBy: null,
      });
      await controller.restart();
      expect(acquireAdmission).toHaveBeenCalledOnce();
      expect(mocks.helper).toHaveBeenCalledOnce();
      await controller.close();
    });

    it("keeps refusing while a restore record is present, and proceeds once it is gone", async () => {
      const acquireAdmission = vi.fn(async () => ({
        ok: true as const,
        release,
      }));
      const controller = (await createClassRuntime({
        ...options(),
        acquireAdmission,
      }))!;
      await controller.initialize();
      await controller.check();
      await controller.download();
      const intentPath = path.join(
        userData,
        "installed-updates/restore-pending.json",
      );
      await fs.writeFile(intentPath, validRestoreIntentText, { mode: 0o600 });
      for (let attempt = 0; attempt < 2; attempt++) {
        await controller.check(true);
        await controller.restart();
        expect(controller.snapshot()).toMatchObject({
          phase: "ready",
          blockedBy: "UPDATE_RESTORE_NOT_READY",
        });
      }
      expect(acquireAdmission).not.toHaveBeenCalled();
      expect(mocks.helper).not.toHaveBeenCalled();
      expect(await fs.readFile(intentPath, "utf8")).toBe(
        validRestoreIntentText,
      );
      await fs.unlink(intentPath);
      await controller.check(true);
      await controller.restart();
      expect(acquireAdmission).toHaveBeenCalledOnce();
      expect(mocks.helper).toHaveBeenCalledOnce();
      await controller.close();
    });

    it("does not let updater recovery treat it as absent", async () => {
      const first = await prepared();
      await first.restart();
      await first.close();
      const record = JSON.parse(await fs.readFile(ready, "utf8"));
      const op = record.operation;
      const updateRoot = path.join(userData, "installed-updates");
      // A settled receipt never owns the staged directory.
      const { stagedIdentity, ...receipt } = record;
      expect(stagedIdentity).toBeDefined();
      await fs.writeFile(
        path.join(updateRoot, "last-update.json"),
        JSON.stringify({
          ...receipt,
          observedAt: "2026-10-22T00:00:00.000Z",
          phase: "completed",
          runningBuildId: target.buildId,
        }),
        { mode: 0o600 },
      );
      await fs.unlink(ready);
      const intentPath = path.join(updateRoot, "restore-pending.json");
      await fs.writeFile(intentPath, "null\n", { mode: 0o600 });
      mocks.exec.mockImplementation(async (file: string) => {
        if (file === "/bin/ps") throw { code: 1, stdout: "", stderr: "" };
        return { stdout: JSON.stringify(source) };
      });
      const next = await createClassRuntime(options());
      await next!.initialize();
      expect(op).toBeDefined();
      expect(next!.snapshot()).toMatchObject({
        phase: "failed",
        code: "UPDATE_RECORD_INVALID",
        recoveryRequired: true,
      });
      expect(await fs.readFile(intentPath, "utf8")).toBe("null\n");
      await next!.close();
    });
  });

  it.each(["new_installed", "completed"] as const)(
    "P2 keeps %s target settlement stable with damaged readable predecessor and interrupted cleanup",
    async (phase) => {
      const first = await prepared();
      await first.restart();
      await first.close();
      const record = JSON.parse(await fs.readFile(ready, "utf8"));
      const op = record.operation;
      const opRoot = path.join(userData, "installed-updates", op.operationId);
      const journalFile = path.join(opRoot, "journal.json");
      const previous = path.join(opRoot, "previous.app");
      await fs.mkdir(previous);
      await fs.writeFile(
        path.join(previous, "damaged-payload"),
        "preserve this evidence",
      );
      await fs.writeFile(
        journalFile,
        JSON.stringify({
          schema: "farol.installed-update-journal/1",
          ...op,
          phase,
        }),
        { mode: 0o600 },
      );
      mocks.exec.mockImplementation(async (file: string, args: string[]) => {
        if (file === "/bin/ps") throw { code: 1, stdout: "", stderr: "" };
        // Identity is readable, but measured predecessor content is damaged.
        return {
          stdout: JSON.stringify(
            args[1] === previous
              ? { ...source, digest: "0".repeat(64) }
              : target,
          ),
        };
      });
      const currentOptions = {
        ...options(),
        build: { ...build, version: target.version, buildId: target.buildId },
      };
      mocks.reclaimArchive.mockResolvedValueOnce({
        ok: false,
        certainty: "unknown",
        kind: "interrupted",
        reason: "stage_cleanup",
      });
      const interrupted = await createClassRuntime(currentOptions);
      await interrupted!.initialize();
      expect(interrupted!.snapshot()).toMatchObject({
        phase: "failed",
        code: "UPDATE_ARCHIVE_CLEANUP_UNCONFIRMED",
      });
      expect(JSON.parse(await fs.readFile(journalFile, "utf8")).phase).toBe(
        "completed",
      );
      await interrupted!.close();
      for (let restart = 0; restart < 3; restart++) {
        const next = await createClassRuntime(currentOptions);
        await next!.initialize();
        expect(next!.snapshot()).toMatchObject({ phase: "idle" });
        expect(JSON.parse(await fs.readFile(journalFile, "utf8")).phase).toBe(
          "completed",
        );
        expect(
          await fs.readFile(path.join(previous, "damaged-payload"), "utf8"),
        ).toBe("preserve this evidence");
        await next!.close();
      }
      expect(mocks.helper).toHaveBeenCalledTimes(1);
    },
  );

  it.each(["new_installed", "rollback_completed"])(
    "defers automatic retry after %s while allowing deliberate retry across restarts",
    async (phase) => {
      const first = await prepared();
      await first.restart();
      const op = JSON.parse(await fs.readFile(ready, "utf8")).operation;
      await first.close();
      const updateRoot = path.join(userData, "installed-updates");
      await fs.writeFile(
        path.join(updateRoot, op.operationId, "journal.json"),
        JSON.stringify({
          schema: "farol.installed-update-journal/1",
          ...op,
          phase,
        }),
        { mode: 0o600 },
      );
      await fs.writeFile(
        path.join(updateRoot, "automatic-update-preference.json"),
        JSON.stringify({
          schema: "farol.installed-automatic-update-preference/2",
          scope: "download-and-install",
          enabled: true,
        }),
        { mode: 0o600 },
      );
      mocks.exec.mockImplementation(async (file: string, args: string[]) => {
        if (file === "/bin/ps") throw { code: 1, stdout: "", stderr: "" };
        return {
          stdout: JSON.stringify(
            args[0]!.endsWith("update-obligations.mjs")
              ? {
                  drained: true,
                  obligationCount: 0,
                  unreadableCount: 0,
                  changedCount: 0,
                }
              : args[1]!.endsWith("staged.app")
                ? target
                : source,
          ),
        };
      });
      for (const lifetime of [0, 1]) {
        const next = (await createClassRuntime(options()))!;
        await next.initialize();
        expect(next.automaticUpdatePreference()).toMatchObject({
          status: "confirmed",
          enabled: true,
          scope: "download-and-install",
        });
        await next.scheduledCheck();
        await next.scheduledCheck();
        expect(next.snapshot()).toMatchObject({
          phase: "available",
          version: manifest.version,
          deferred: true,
        });
        expect(mocks.download).toHaveBeenCalledTimes(1);
        expect(mocks.helper).toHaveBeenCalledTimes(1);
        if (lifetime === 1) {
          // An explicit Download and Restart is a new deliberate attempt.
          await next.check(true);
          await next.download();
          expect(next.snapshot()).toMatchObject({ phase: "ready" });
          await next.restart();
          expect(next.snapshot()).toMatchObject({ phase: "applying" });
          expect(mocks.download).toHaveBeenCalledTimes(2);
          expect(mocks.helper).toHaveBeenCalledTimes(2);
        }
        await next.close();
      }
    },
  );

  it.each(repos)("recovers %s retained records", async (repository) => {
    const controller = await prepared();
    await controller.restart();
    const retained = JSON.parse(await fs.readFile(ready, "utf8"));
    const retainedManifest = { ...manifest, repository };
    retained.manifest = retainedManifest;
    await fs.writeFile(ready, JSON.stringify(retained), { mode: 0o600 });
    const op = retained.operation;
    await fs.writeFile(
      path.join(userData, "installed-updates", op.operationId, "journal.json"),
      JSON.stringify({
        schema: "farol.installed-update-journal/1",
        ...op,
        phase: "completed",
      }),
      { mode: 0o600 },
    );
    await fs.mkdir(
      path.join(userData, "installed-updates", op.operationId, "previous.app"),
    );
    mocks.exec.mockImplementation(async (_file: unknown, args: string[]) => {
      if (_file === "/bin/ps") throw { code: 1, stdout: "", stderr: "" };
      return {
        stdout: JSON.stringify(
          args[1]!.endsWith("previous.app") ? source : target,
        ),
      };
    });
    const updatedBuild = {
      ...build,
      version: manifest.version,
      buildVersion: manifest.buildVersion,
      buildId: manifest.buildId,
    };
    const updatedOptions = {
      ...options(),
      build: updatedBuild,
      // The running target's own declaration selects its Go helper.
      goCoreArtifact: compiledFor(updatedBuild),
    };
    mocks.reclaimArchive.mockResolvedValueOnce({
      ok: false,
      certainty: "unknown",
      kind: "interrupted",
      reason: "stage_cleanup",
    });
    const uncertain = await createClassRuntime(updatedOptions);
    await uncertain!.initialize();
    expect(uncertain!.snapshot()).toMatchObject({
      phase: "failed",
      recoveryRequired: true,
      code: "UPDATE_ARCHIVE_CLEANUP_UNCONFIRMED",
    });
    await fs.access(ready);
    expect(mocks.helper).toHaveBeenCalledTimes(1);
    const next = await createClassRuntime(updatedOptions);
    await next!.initialize();
    expect(next!.snapshot()).toMatchObject({
      phase: "idle",
    });
    await expect(fs.stat(ready)).rejects.toMatchObject({ code: "ENOENT" });
    const receipt = JSON.parse(
      await fs.readFile(
        path.join(userData, "installed-updates/last-update.json"),
        "utf8",
      ),
    );
    expect(receipt.runningBuildId).toBe(manifest.buildId);
    expect(receipt.archiveReleased).toBe(true);
    expect(receipt.manifest).toEqual(retainedManifest);
    expect(mocks.reclaimArchive).toHaveBeenCalledTimes(2);
    expect(mocks.reclaimArchive).toHaveBeenLastCalledWith(
      path.join(root, "archive.zip"),
      retainedManifest,
    );
    expect(receipt.operation.source).toEqual(source);
    expect(mocks.helper).toHaveBeenCalledTimes(1);
    // N+1 uses the settled update receipt, not N's original promotion digest.
    mocks.discover.mockResolvedValueOnce({ ok: true, value: null });
    await next!.check(true);
    expect(next!.snapshot()).toMatchObject({ phase: "idle" });
    expect(mocks.discover).toHaveBeenCalledTimes(2);
    expect(mocks.download).toHaveBeenCalledTimes(1);
    expect(mocks.helper).toHaveBeenCalledTimes(1);
  });
});

describe("selected local update composition (disposable state, native ports doubled)", () => {
  it("uses the existing durable download intent, package verifier and Ready record", async () => {
    const selected = localOptions();
    const pending = path.join(
      userData,
      "installed-updates/download-pending.json",
    );
    mocks.importLocal.mockImplementation(async () => {
      const intent = JSON.parse(await fs.readFile(pending, "utf8"));
      expect(intent).toMatchObject({
        schema: "farol.update-download-intent/1",
        buildId: manifest.buildId,
        archiveSha256: manifest.archiveSha256,
        download: {
          phase: "downloading",
          producer: { pid: process.pid, processStart: "fixture-start" },
        },
      });
      expect(intent.download.identity).toBeDefined();
      return {
        ok: true,
        value: {
          handle: path.join(root, "local-archive.zip"),
          size: manifest.archiveSize,
          sha256: manifest.archiveSha256,
        },
      };
    });
    const verify = mocks.verify.getMockImplementation()!;
    mocks.verify.mockImplementation(async (...args) => {
      expect(
        JSON.parse(await fs.readFile(pending, "utf8")).download.phase,
      ).toBe("verifying");
      return verify(...args);
    });
    const controller = await createClassRuntime(selected);
    await controller!.initialize();
    await controller!.prepareLocal();
    expect(controller!.snapshot()).toMatchObject({
      phase: "ready",
      version: manifest.version,
    });
    expect(mocks.importLocal).toHaveBeenCalledExactlyOnceWith(
      selected.localArchive.path,
      manifest,
    );
    expect(mocks.verify).toHaveBeenCalledExactlyOnceWith(
      path.join(root, "local-archive.zip"),
      manifest,
    );
    expect(mocks.discover).not.toHaveBeenCalled();
    expect(mocks.download).not.toHaveBeenCalled();
    const record = JSON.parse(await fs.readFile(ready, "utf8"));
    expect(record).toMatchObject({
      schema: "farol.ready-update/1",
      manifest,
      operation: null,
      handle: path.join(root, "local-archive.zip"),
    });
    expect(record.downloadId).toMatch(/^[a-f0-9]{32}$/u);
    await expect(fs.lstat(pending)).rejects.toMatchObject({ code: "ENOENT" });
    expect(mocks.helper).not.toHaveBeenCalled();
    expect(quit).not.toHaveBeenCalled();
    await controller!.close();
  });

  it.each([
    { repository: "legrch/farol-releases" },
    {
      version: build.version,
      archiveName: `Farol-${build.version}-darwin-arm64.zip`,
    },
    { buildVersion: build.buildVersion },
  ])(
    "refuses an ineligible local selection before archive effects: %j",
    async (change) => {
      const controller = await createClassRuntime(
        localOptions({ ...manifest, ...change } as ReleaseManifest),
      );
      await controller!.initialize();
      await controller!.prepareLocal();
      expect(controller!.snapshot()).toMatchObject({
        phase: "failed",
        recoveryRequired: false,
      });
      expect(mocks.importLocal).not.toHaveBeenCalled();
      expect(mocks.verify).not.toHaveBeenCalled();
      expect(mocks.discover).not.toHaveBeenCalled();
      await expect(fs.lstat(ready)).rejects.toMatchObject({ code: "ENOENT" });
      await controller!.close();
    },
  );

  it("captures the selected path and manifest before its first await", async () => {
    const original = { ...manifest };
    const selected = localOptions(original);
    const constructing = createClassRuntime(selected);
    original.archiveSha256 = "0".repeat(64);
    selected.localArchive.path = path.join(root, "replacement.zip");
    const controller = await constructing;
    await controller!.initialize();
    await controller!.prepareLocal();
    expect(mocks.importLocal).toHaveBeenCalledExactlyOnceWith(
      path.join(root, "selected.zip"),
      manifest,
    );
    expect(controller!.snapshot().phase).toBe("ready");
    await controller!.close();
  });

  it("does not erase a local import with unknown completion or start network discovery", async () => {
    mocks.importLocal.mockResolvedValue({
      ok: false,
      kind: "interrupted",
      reason: "stage_cleanup",
      certainty: "unknown",
    });
    const controller = await createClassRuntime(localOptions());
    await controller!.initialize();
    await controller!.prepareLocal();
    expect(controller!.snapshot()).toMatchObject({
      phase: "failed",
      code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
      recoveryRequired: true,
    });
    expect(
      await fs.readFile(
        path.join(userData, "installed-updates/download-pending.json"),
        "utf8",
      ),
    ).toContain(manifest.buildId);
    await controller!.prepareLocal();
    await controller!.check(true);
    expect(mocks.importLocal).toHaveBeenCalledTimes(1);
    expect(mocks.discover).not.toHaveBeenCalled();
    expect(mocks.discardArchive).not.toHaveBeenCalled();
    expect(mocks.helper).not.toHaveBeenCalled();
    await controller!.close();
  });

  it.each([
    ["a full disk", "before the import", 1, "ENOSPC", "UPDATE_DISK_FULL"],
    ["a full disk", "before the verification", 3, "ENOSPC", "UPDATE_DISK_FULL"],
    [
      "a refused write",
      "before the import",
      1,
      "EIO",
      "UPDATE_STAGE_UNAVAILABLE",
    ],
    [
      "a refused write",
      "before the verification",
      3,
      "EIO",
      "UPDATE_STAGE_UNAVAILABLE",
    ],
  ])(
    "keeps %s %s a known failure that leaves nothing",
    async (_name, _when, refused, errno, code) => {
      const open = fs.open.bind(fs);
      let writes = 0;
      vi.spyOn(fs, "open").mockImplementation(async (...args) => {
        if (
          String(args[0]).includes("/download-pending.json.") &&
          ++writes === refused
        )
          throw Object.assign(new Error(errno), { code: errno });
        return open(...args);
      });
      const controller = (await createClassRuntime(localOptions()))!;
      await controller.initialize();
      await controller.prepareLocal();
      expect(controller.snapshot()).toMatchObject({
        phase: "failed",
        code,
        recoveryRequired: false,
      });
      expect(mocks.importLocal).toHaveBeenCalledTimes(refused === 3 ? 1 : 0);
      expect(mocks.verify).not.toHaveBeenCalled();
      const left = await fs.readdir(path.join(userData, "installed-updates"));
      expect(left.filter((name) => name.startsWith("download-"))).toEqual([]);
      await controller.close();
    },
  );

  it("preserves the unwitnessed allocation on a full disk while its folder is recorded", async () => {
    const open = fs.open.bind(fs);
    let writes = 0;
    vi.spyOn(fs, "open").mockImplementation(async (...args) => {
      if (String(args[0]).includes("/download-pending.json.") && ++writes === 2)
        throw Object.assign(new Error("ENOSPC"), { code: "ENOSPC" });
      return open(...args);
    });
    const controller = (await createClassRuntime(localOptions()))!;
    await controller.initialize();
    await controller.prepareLocal();
    expect(controller.snapshot()).toMatchObject({
      phase: "failed",
      code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
      recoveryRequired: true,
    });
    await controller.prepareLocal();
    await controller.close();
    expect(writes).toBe(2);
    expect(mocks.importLocal).not.toHaveBeenCalled();
    expect(mocks.verify).not.toHaveBeenCalled();
    expect(mocks.helper).not.toHaveBeenCalled();
    const dir = path.join(userData, "installed-updates");
    const pending = JSON.parse(
      await fs.readFile(path.join(dir, "download-pending.json"), "utf8"),
    );
    expect(pending.download.identity).toBeUndefined();
    expect(
      await fs.readdir(path.join(dir, "download-" + pending.download.id)),
    ).toEqual([]);
  });

  it("imports nothing when a close races the durable allocation", async () => {
    const controller = (await createClassRuntime(localOptions()))!;
    await controller.initialize();
    const pending = path.join(
      userData,
      "installed-updates/download-pending.json",
    );
    const rename = fs.rename.bind(fs);
    let closing: Promise<void> | null = null;
    vi.spyOn(fs, "rename").mockImplementation(async (from, to) => {
      await rename(from, to);
      if (to === pending) closing ??= controller.close();
    });
    await controller.prepareLocal();
    expect(closing).not.toBeNull();
    await closing;
    expect(mocks.importLocal).not.toHaveBeenCalled();
    const left = await fs.readdir(path.join(userData, "installed-updates"));
    expect(left.filter((name) => name.startsWith("download-"))).toEqual([]);
  });

  it("cleans only this known failed staging attempt after a checksum mismatch", async () => {
    mocks.importLocal.mockResolvedValue({
      ok: true,
      value: {
        handle: path.join(root, "local-archive.zip"),
        size: manifest.archiveSize,
        sha256: "0".repeat(64),
      },
    });
    const controller = await createClassRuntime(localOptions());
    await controller!.initialize();
    await controller!.prepareLocal();
    expect(controller!.snapshot()).toMatchObject({
      phase: "failed",
      code: "UPDATE_CHECKSUM_MISMATCH",
      recoveryRequired: false,
    });
    expect(mocks.verify).not.toHaveBeenCalled();
    expect(mocks.discardArchive).toHaveBeenCalledExactlyOnceWith(
      path.join(root, "local-archive.zip"),
    );
    await expect(
      fs.lstat(path.join(userData, "installed-updates/download-pending.json")),
    ).rejects.toMatchObject({ code: "ENOENT" });
    await expect(fs.lstat(ready)).rejects.toMatchObject({ code: "ENOENT" });
    expect(mocks.helper).not.toHaveBeenCalled();
    await controller!.close();
  });
});

describe("automatic update preference (disposable files; native/provider ports doubled)", () => {
  const preferenceFile = () =>
    path.join(userData, "installed-updates/automatic-update-preference.json");
  const record = (enabled: boolean) => ({
    schema: "farol.installed-automatic-update-preference/1",
    enabled,
  });
  const confirmed = (enabled: boolean) => ({ status: "confirmed", enabled });

  it("scheduled default OFF discovers without allocating a download or preference record", async () => {
    const controller = (await createClassRuntime(options()))!;
    await controller.initialize();
    await Promise.all([
      controller.scheduledCheck(),
      controller.scheduledCheck(),
    ]);
    expect(controller.snapshot()).toMatchObject({
      phase: "available",
      automaticUpdatePreference: confirmed(false),
    });
    expect(mocks.discover).toHaveBeenCalledTimes(1);
    expect(mocks.download).not.toHaveBeenCalled();
    for (const file of [
      preferenceFile(),
      ready,
      path.join(userData, "installed-updates/download-pending.json"),
    ])
      await expect(fs.lstat(file)).rejects.toMatchObject({ code: "ENOENT" });
    expect(mocks.helper).not.toHaveBeenCalled();
    expect(quit).not.toHaveBeenCalled();
    await controller.close();
  });

  it("scheduled persisted ON retains the verified archive once and restores Ready on reopen", async () => {
    const selected = options();
    const controller = (await createClassRuntime(selected))!;
    await controller.initialize();
    await controller.setAutomaticUpdatePreference(true);
    await controller.close();
    const reopened = (await createClassRuntime(selected))!;
    await reopened.initialize();
    await Promise.all([reopened.scheduledCheck(), reopened.scheduledCheck()]);
    expect(reopened.snapshot()).toMatchObject({
      phase: "ready",
      version: manifest.version,
      automaticUpdatePreference: confirmed(true),
    });
    expect(JSON.parse(await fs.readFile(ready, "utf8"))).toMatchObject({
      schema: "farol.ready-update/1",
      handle: path.join(root, "archive.zip"),
      manifest,
      operation: null,
    });
    await expect(
      fs.lstat(path.join(userData, "installed-updates/download-pending.json")),
    ).rejects.toMatchObject({ code: "ENOENT" });
    await reopened.scheduledCheck();
    await reopened.close();
    const restored = (await createClassRuntime(selected))!;
    await restored.initialize();
    await restored.scheduledCheck();
    expect(restored.snapshot()).toMatchObject({
      phase: "ready",
      deferred: true,
    });
    expect(mocks.discover).toHaveBeenCalledTimes(1);
    expect(mocks.download).toHaveBeenCalledTimes(1);
    expect(mocks.helper).not.toHaveBeenCalled();
    expect(quit).not.toHaveBeenCalled();
    await restored.close();
  });

  it.each(["skip", "later"] as const)(
    "scheduled ON respects persisted %s and downloads a newer candidate",
    async (choice) => {
      const controller = (await createClassRuntime(options()))!;
      await controller.initialize();
      await controller.setAutomaticUpdatePreference(true);
      await controller.check(true);
      await controller[choice]();
      const legacy = path.join(userData, "installed-updates/preferences.json");
      const preferenceBytes = await fs.readFile(legacy, "utf8");
      await controller.close();
      const reopened = (await createClassRuntime(options()))!;
      await reopened.initialize();
      await reopened.scheduledCheck();
      expect(reopened.snapshot()).toMatchObject(
        choice === "skip"
          ? { phase: "idle" }
          : { phase: "available", deferred: true },
      );
      expect(mocks.download).not.toHaveBeenCalled();
      expect(await fs.readFile(legacy, "utf8")).toBe(preferenceBytes);
      await reopened.close();

      const newer = {
        ...manifest,
        version: "0.1.2-owner.beta.1",
        buildId: "8".repeat(64),
      };
      mocks.discover.mockResolvedValue({
        ok: true,
        value: { manifest: newer },
      });
      mocks.download.mockResolvedValue({
        ok: true,
        value: {
          handle: path.join(root, "archive.zip"),
          manifest: newer,
          identity: { ...newer, updateChannel: "github-owner-beta" },
          stagedAppPath: staging,
          stagingRoot: path.dirname(staging),
        },
      });
      const next = (await createClassRuntime(options()))!;
      await next.initialize();
      await next.scheduledCheck();
      expect(next.snapshot()).toMatchObject({
        phase: "ready",
        version: newer.version,
      });
      expect(JSON.parse(await fs.readFile(ready, "utf8"))).toMatchObject({
        manifest: newer,
      });
      expect(await fs.readFile(legacy, "utf8")).toBe(preferenceBytes);
      expect(mocks.download).toHaveBeenCalledTimes(1);
      expect(mocks.helper).not.toHaveBeenCalled();
      expect(quit).not.toHaveBeenCalled();
      await next.close();
    },
  );

  it.each(["offline", "known", "unknown"])(
    "scheduled ON preserves %s failures and durable uncertainty",
    async (fault) => {
      const controller = (await createClassRuntime(options()))!;
      await controller.initialize();
      await controller.setAutomaticUpdatePreference(true);
      if (fault === "offline")
        mocks.discover.mockResolvedValue({ ok: false, code: "offline" });
      if (fault === "known")
        mocks.download.mockResolvedValue({
          ok: false,
          code: "checksum_mismatch",
        });
      if (fault === "unknown") {
        mocks.download.mockRejectedValue(new Error("lost staging ACK"));
        mocks.reconcile.mockResolvedValue(
          "UPDATE_DOWNLOAD_PRODUCER_UNCONFIRMED",
        );
      }
      await controller.scheduledCheck();
      const code =
        fault === "offline"
          ? "UPDATE_OFFLINE"
          : fault === "known"
            ? "UPDATE_CHECKSUM_MISMATCH"
            : "UPDATE_STAGING_OUTCOME_UNKNOWN";
      expect(controller.snapshot()).toMatchObject({
        phase: "failed",
        code,
        recoveryRequired: fault === "unknown",
      });
      await controller.scheduledCheck();
      const pending = path.join(
        userData,
        "installed-updates/download-pending.json",
      );
      if (fault === "unknown") await fs.access(pending);
      else
        await expect(fs.lstat(pending)).rejects.toMatchObject({
          code: "ENOENT",
        });
      await controller.close();
      if (fault === "unknown") {
        const reopened = (await createClassRuntime(options()))!;
        await reopened.initialize();
        await reopened.scheduledCheck();
        expect(reopened.snapshot()).toMatchObject({
          phase: "failed",
          recoveryRequired: true,
        });
        await reopened.close();
      }
      expect(mocks.discover).toHaveBeenCalledTimes(1);
      expect(mocks.download).toHaveBeenCalledTimes(fault === "offline" ? 0 : 1);
      expect(mocks.helper).not.toHaveBeenCalled();
      expect(quit).not.toHaveBeenCalled();
    },
  );

  it("defaults OFF without creating a record, persists both choices and reopens", async () => {
    const controller = (await createClassRuntime(options()))!;
    await controller.initialize();
    expect(controller.automaticUpdatePreference()).toEqual(confirmed(false));
    await expect(fs.lstat(preferenceFile())).rejects.toMatchObject({
      code: "ENOENT",
    });
    expect(mocks.discover).not.toHaveBeenCalled();
    expect(mocks.download).not.toHaveBeenCalled();
    expect(await controller.setAutomaticUpdatePreference(true)).toEqual(
      confirmed(true),
    );
    expect(JSON.parse(await fs.readFile(preferenceFile(), "utf8"))).toEqual(
      record(true),
    );
    expect((await fs.stat(preferenceFile())).mode & 0o777).toBe(0o600);
    expect(controller.snapshot()).toMatchObject({
      automaticUpdatePreference: confirmed(true),
    });
    await controller.close();
    const reopened = (await createClassRuntime(options()))!;
    await reopened.initialize();
    expect(reopened.automaticUpdatePreference()).toEqual(confirmed(true));
    expect(await reopened.setAutomaticUpdatePreference(false)).toEqual(
      confirmed(false),
    );
    await reopened.close();
    const off = (await createClassRuntime(options()))!;
    await off.initialize();
    expect(off.automaticUpdatePreference()).toEqual(confirmed(false));
    expect(mocks.discover).not.toHaveBeenCalled();
    expect(mocks.download).not.toHaveBeenCalled();
    expect(mocks.helper).not.toHaveBeenCalled();
    expect(quit).not.toHaveBeenCalled();
    await off.close();
  });

  it("isolates both legacy schemas and keeps the choice across Skip/Later/notices and a newer release", async () => {
    const controller = (await createClassRuntime(options()))!;
    await controller.initialize();
    await controller.check(true);
    await controller.later();
    const view = controller.snapshot();
    if (view.phase !== "available")
      throw new Error("fixture must offer release");
    await controller.acknowledgeNotice(view.notice!.key);
    const legacyFile = path.join(
      userData,
      "installed-updates/preferences.json",
    );
    const noticeFile = path.join(
      userData,
      "installed-updates/notice-preferences.json",
    );
    const legacy = await fs.readFile(legacyFile);
    const notice = await fs.readFile(noticeFile);
    await controller.setAutomaticUpdatePreference(true);
    expect(await fs.readFile(legacyFile)).toEqual(legacy);
    expect(await fs.readFile(noticeFile)).toEqual(notice);
    const preference = await fs.readFile(preferenceFile());
    await controller.skip();
    expect(await fs.readFile(preferenceFile())).toEqual(preference);
    await controller.close();
    const reopened = (await createClassRuntime(options()))!;
    await reopened.initialize();
    await reopened.check(true);
    expect(reopened.snapshot()).toMatchObject({
      phase: "idle",
      automaticUpdatePreference: confirmed(true),
    });
    const newer = {
      ...manifest,
      version: "0.1.2-owner.beta.1",
      buildId: "8".repeat(64),
      buildVersion: "4",
      archiveName: "Farol-0.1.2-owner.beta.1-darwin-arm64.zip",
    };
    mocks.discover.mockResolvedValue({ ok: true, value: { manifest: newer } });
    await reopened.check(true);
    expect(reopened.snapshot()).toMatchObject({
      phase: "available",
      version: newer.version,
      deferred: false,
      notice: { seen: false },
      automaticUpdatePreference: confirmed(true),
    });
    await reopened.later();
    const latest = reopened.snapshot();
    if (latest.phase !== "available")
      throw new Error("fixture must offer newer release");
    await reopened.acknowledgeNotice(latest.notice!.key);
    expect(await fs.readFile(preferenceFile())).toEqual(preference);
    expect(mocks.download).not.toHaveBeenCalled();
    expect(mocks.helper).not.toHaveBeenCalled();
    expect(quit).not.toHaveBeenCalled();
    await reopened.close();
  });

  it.each([
    "null",
    "{}",
    JSON.stringify({
      schema: "farol.installed-automatic-update-preference/1",
      enabled: "true",
    }),
    JSON.stringify({
      schema: "farol.installed-automatic-update-preference/2",
      enabled: true,
    }),
    JSON.stringify({
      schema: "farol.installed-automatic-update-preference/1",
      enabled: true,
      skipped: null,
    }),
  ])(
    "refuses a malformed record without replacing it or affecting discovery: %s",
    async (invalid) => {
      const controller = (await createClassRuntime(options()))!;
      await fs.writeFile(preferenceFile(), invalid, { mode: 0o600 });
      await controller.initialize();
      expect(controller.automaticUpdatePreference()).toEqual({
        status: "blocked",
        enabled: false,
        code: "UPDATE_AUTOMATIC_PREFERENCE_UNREADABLE",
      });
      expect(await controller.setAutomaticUpdatePreference(true)).toEqual({
        status: "refused",
        code: "UPDATE_AUTOMATIC_PREFERENCE_UNREADABLE",
      });
      expect(await fs.readFile(preferenceFile(), "utf8")).toBe(invalid);
      await controller.check(true);
      expect(controller.snapshot()).toMatchObject({ phase: "available" });
      expect(mocks.download).not.toHaveBeenCalled();
      await controller.close();
    },
  );

  it.each(["symlink", "mode", "hardlink"])(
    "refuses unsafe preference metadata: %s",
    async (fault) => {
      const controller = (await createClassRuntime(options()))!;
      const other = path.join(root, "foreign-preference.json");
      await fs.writeFile(other, JSON.stringify(record(true)), { mode: 0o600 });
      if (fault === "symlink") await fs.symlink(other, preferenceFile());
      else if (fault === "hardlink") await fs.link(other, preferenceFile());
      else
        await fs.writeFile(preferenceFile(), JSON.stringify(record(true)), {
          mode: 0o644,
        });
      await controller.initialize();
      expect(
        await controller.setAutomaticUpdatePreference(false),
      ).toMatchObject({ status: "refused" });
      expect(controller.automaticUpdatePreference()).toMatchObject({
        status: "blocked",
        enabled: false,
      });
      expect(JSON.parse(await fs.readFile(other, "utf8"))).toEqual(
        record(true),
      );
      await controller.close();
    },
  );

  it("refuses a changed unreadable record before attempting write", async () => {
    const controller = (await createClassRuntime(options()))!;
    await controller.initialize();
    await fs.writeFile(preferenceFile(), "unreadable", { mode: 0o600 });
    const rename = vi.spyOn(fs, "rename");
    expect(await controller.setAutomaticUpdatePreference(true)).toEqual({
      status: "refused",
      code: "UPDATE_AUTOMATIC_PREFERENCE_UNREADABLE",
    });
    expect(rename).not.toHaveBeenCalled();
    expect(await fs.readFile(preferenceFile(), "utf8")).toBe("unreadable");
    await controller.close();
  });

  it.each(["before-rename", "after-rename", "parent-sync", "readback"])(
    "keeps %s uncertainty sticky and permits only fresh-lifetime observation",
    async (fault) => {
      const controller = (await createClassRuntime(options()))!;
      await controller.initialize();
      const rename = fs.rename.bind(fs);
      const open = fs.open.bind(fs);
      const renames = vi
        .spyOn(fs, "rename")
        .mockImplementation(async (from, to) => {
          if (String(to) !== preferenceFile()) return rename(from, to);
          if (fault === "before-rename")
            throw new Error("fixture pre-rename ACK loss");
          await rename(from, to);
          if (fault === "after-rename")
            throw new Error("fixture post-rename ACK loss");
          if (fault === "readback")
            await fs.writeFile(
              preferenceFile(),
              JSON.stringify(record(false)),
              { mode: 0o600 },
            );
        });
      if (fault === "parent-sync")
        vi.spyOn(fs, "open").mockImplementation(async (...args) => {
          const fd = await open(...args);
          if (String(args[0]) === path.dirname(preferenceFile()))
            vi.spyOn(fd, "sync").mockRejectedValue(
              new Error("fixture uncertain directory durability"),
            );
          return fd;
        });
      const result = await controller.setAutomaticUpdatePreference(true);
      expect(result).toEqual({
        status: "unknown",
        code: "UPDATE_AUTOMATIC_PREFERENCE_OUTCOME_UNKNOWN",
      });
      expect(controller.automaticUpdatePreference()).toEqual({
        status: "unknown",
        enabled: false,
        code: result.status === "unknown" ? result.code : "INVALID",
      });
      const calls = renames.mock.calls.length;
      expect(await controller.setAutomaticUpdatePreference(false)).toEqual(
        result,
      );
      await controller.check(true);
      await controller.initialize();
      expect(renames).toHaveBeenCalledTimes(calls);
      expect(controller.snapshot()).toMatchObject({
        automaticUpdatePreference: { status: "unknown", enabled: false },
      });
      await controller.close();
      renames.mockRestore();
      vi.mocked(fs.open).mockRestore?.();
      const reopened = (await createClassRuntime(options()))!;
      await reopened.initialize();
      expect(reopened.automaticUpdatePreference()).toEqual(
        confirmed(fault === "after-rename" || fault === "parent-sync"),
      );
      expect(mocks.download).not.toHaveBeenCalled();
      expect(mocks.helper).not.toHaveBeenCalled();
      expect(quit).not.toHaveBeenCalled();
      await reopened.close();
    },
  );

  it("returns no ACK until parent sync finishes, and preserves it when publication fails", async () => {
    const selected = options();
    const controller = (await createClassRuntime(selected))!;
    await controller.initialize();
    const open = fs.open.bind(fs);
    let syncReached!: () => void;
    const reached = new Promise<void>((resolve) => {
      syncReached = resolve;
    });
    let releaseSync!: () => void;
    const gate = new Promise<void>((resolve) => {
      releaseSync = resolve;
    });
    vi.spyOn(fs, "open").mockImplementation(async (...args) => {
      const fd = await open(...args);
      if (String(args[0]) === path.dirname(preferenceFile())) {
        const sync = fd.sync.bind(fd);
        vi.spyOn(fd, "sync").mockImplementation(async () => {
          syncReached();
          await gate;
          await sync();
        });
      }
      return fd;
    });
    const ack = vi.fn();
    const saving = controller
      .setAutomaticUpdatePreference(true)
      .then((result) => {
        ack(result);
        return result;
      });
    await reached;
    expect(ack).not.toHaveBeenCalled();
    expect(controller.automaticUpdatePreference()).toMatchObject({
      status: "blocked",
      enabled: false,
    });
    selected.publish.mockImplementation(() => {
      throw new Error("fixture renderer closed");
    });
    releaseSync();
    expect(await saving).toEqual(confirmed(true));
    expect(controller.automaticUpdatePreference()).toEqual(confirmed(true));
    await controller.close();
  });
});

describe("normal Quit runtime (disposable files; helper and native ports doubled)", () => {
  const preferenceFile = () =>
    path.join(userData, "installed-updates/install-on-quit-preference.json");
  const unconfirmedFile = () =>
    path.join(userData, "installed-updates/install-on-quit-unconfirmed.json");
  const record = (enabled: boolean) => ({
    schema: "farol.installed-install-on-quit-preference/1",
    scope: "install-on-normal-quit",
    enabled,
  });
  const request = (deadlineAt = Date.now() + 10_000) => ({
    kind: "ordinary-quit" as const,
    deadlineAt,
  });
  const unknown = {
    status: "unknown",
    code: "UPDATE_QUIT_PREFERENCE_OUTCOME_UNKNOWN",
  };
  const deferred = () => {
    let resolve!: () => void;
    const promise = new Promise<void>((done) => {
      resolve = done;
    });
    return { promise, resolve };
  };
  const optedIn = async (
    selected: InstalledUpdateRuntimeOptions = options(),
  ) => {
    const controller = (await createClassRuntime(selected))!;
    await controller.initialize();
    await controller.check();
    await controller.download();
    expect(controller.snapshot().phase).toBe("ready");
    expect(await controller.setInstallOnQuitPreference(true)).toEqual({
      status: "confirmed",
      scope: "install-on-normal-quit",
      enabled: true,
    });
    return controller;
  };

  it("defaults OFF with absent or legacy download consent, without allocating quit consent", async () => {
    const first = await prepared();
    await first.setAutomaticUpdatePreference(true);
    expect(first.installOnQuitPreference()).toEqual({
      status: "confirmed",
      scope: "install-on-normal-quit",
      enabled: false,
    });
    expect(await first.applyOnNormalQuit(request())).toEqual({
      status: "skipped",
      code: "UPDATE_QUIT_NOT_OPTED_IN",
    });
    await first.close();
    const fresh = (await createClassRuntime(options()))!;
    await fresh.initialize();
    expect(fresh.installOnQuitPreference()).toEqual({
      status: "confirmed",
      scope: "install-on-normal-quit",
      enabled: false,
    });
    expect(await fresh.applyOnNormalQuit(request())).toMatchObject({
      status: "skipped",
    });
    await expect(fs.lstat(preferenceFile())).rejects.toMatchObject({
      code: "ENOENT",
    });
    expect(mocks.helper).not.toHaveBeenCalled();
    await fresh.close();
  });

  it.each([
    "null",
    "unreadable",
    JSON.stringify({
      ...record(true),
      schema: "farol.installed-automatic-update-preference/1",
    }),
    JSON.stringify({ ...record(true), extra: true }),
    JSON.stringify({ ...record(true), enabled: "true" }),
  ])(
    "refuses malformed separately scoped consent without replacing bytes: %s",
    async (invalid) => {
      const controller = (await createClassRuntime(options()))!;
      await fs.writeFile(preferenceFile(), invalid, { mode: 0o600 });
      await controller.initialize();
      expect(controller.installOnQuitPreference()).toMatchObject({
        status: "blocked",
        enabled: false,
      });
      expect(await controller.setInstallOnQuitPreference(true)).toMatchObject({
        status: "refused",
      });
      expect(await fs.readFile(preferenceFile(), "utf8")).toBe(invalid);
      expect(mocks.helper).not.toHaveBeenCalled();
      await controller.close();
    },
  );

  it.each(["symlink", "hardlink", "mode"])(
    "refuses unsafe quit consent metadata: %s",
    async (fault) => {
      const controller = (await createClassRuntime(options()))!;
      const other = path.join(root, "quit-consent.json");
      await fs.writeFile(other, JSON.stringify(record(true)), { mode: 0o600 });
      if (fault === "symlink") await fs.symlink(other, preferenceFile());
      else if (fault === "hardlink") await fs.link(other, preferenceFile());
      else
        await fs.writeFile(preferenceFile(), JSON.stringify(record(true)), {
          mode: 0o644,
        });
      await controller.initialize();
      expect(controller.installOnQuitPreference()).toMatchObject({
        status: "blocked",
        enabled: false,
      });
      expect(await controller.setInstallOnQuitPreference(false)).toMatchObject({
        status: "refused",
      });
      expect(JSON.parse(await fs.readFile(other, "utf8"))).toEqual(
        record(true),
      );
      await controller.close();
    },
  );

  it.each([true, false])(
    "durably acknowledges explicit %s independently of auto-download",
    async (enabled) => {
      const first = await prepared();
      expect(await first.setInstallOnQuitPreference(enabled)).toEqual({
        status: "confirmed",
        scope: "install-on-normal-quit",
        enabled,
      });
      await first.close();
      const fresh = (await createClassRuntime(options()))!;
      await fresh.initialize();
      expect(fresh.installOnQuitPreference()).toEqual({
        status: "confirmed",
        scope: "install-on-normal-quit",
        enabled,
      });
      expect(fresh.automaticUpdatePreference()).toEqual({
        status: "confirmed",
        enabled: false,
      });
      await expect(fs.lstat(unconfirmedFile())).rejects.toMatchObject({
        code: "ENOENT",
      });
      expect(mocks.helper).not.toHaveBeenCalled();
      expect(quit).not.toHaveBeenCalled();
      await fresh.close();
    },
  );

  it.each(["before-rename", "after-rename", "parent-sync", "readback"])(
    "keeps %s UNKNOWN across fresh owners even with valid-looking consent",
    async (fault) => {
      const first = await prepared();
      const rename = fs.rename.bind(fs);
      const open = fs.open.bind(fs);
      let preferenceRenamed = false;
      const renameSpy = vi
        .spyOn(fs, "rename")
        .mockImplementation(async (from, to) => {
          if (String(to) !== preferenceFile()) return rename(from, to);
          if (fault === "before-rename")
            throw new Error("fixture lost rename ACK");
          await rename(from, to);
          preferenceRenamed = true;
          if (fault === "after-rename")
            throw new Error("fixture lost postwrite ACK");
          if (fault === "readback")
            await fs.writeFile(
              preferenceFile(),
              JSON.stringify(record(false)),
              { mode: 0o600 },
            );
        });
      const openSpy = vi
        .spyOn(fs, "open")
        .mockImplementation(async (...args) => {
          const fd = await open(...args);
          if (
            fault === "parent-sync" &&
            preferenceRenamed &&
            String(args[0]) === path.dirname(preferenceFile())
          )
            vi.spyOn(fd, "sync").mockRejectedValue(
              new Error("fixture parent durability unknown"),
            );
          return fd;
        });
      expect(await first.setInstallOnQuitPreference(true)).toEqual(unknown);
      const calls = renameSpy.mock.calls.length;
      expect(await first.setInstallOnQuitPreference(false)).toEqual(unknown);
      expect(renameSpy).toHaveBeenCalledTimes(calls);
      await first.close();
      renameSpy.mockRestore();
      openSpy.mockRestore();
      // Even external observation of a valid ON record cannot erase the original
      // unacknowledged operation; the durable witness belongs to the Release owner.
      await fs.writeFile(preferenceFile(), JSON.stringify(record(true)), {
        mode: 0o600,
      });
      for (let lifetime = 0; lifetime < 2; lifetime++) {
        const fresh = (await createClassRuntime(options()))!;
        await fresh.initialize();
        expect(fresh.installOnQuitPreference()).toEqual({
          ...unknown,
          enabled: false,
        });
        expect(await fresh.setInstallOnQuitPreference(true)).toEqual(unknown);
        expect(await fresh.applyOnNormalQuit(request())).toEqual(unknown);
        await fresh.close();
      }
      expect(mocks.helper).not.toHaveBeenCalled();
      expect(quit).not.toHaveBeenCalled();
    },
  );

  it.each([
    ["JSON null", "null\n"],
    ["a malformed object", "{}\n"],
    ["truncated JSON", '{"schema":"farol.update-restore-'],
    ["a valid intent", validRestoreIntentText],
  ])(
    "refuses a normal-Quit apply before admission while %s is present",
    async (_name, text) => {
      const acquireAdmission = vi.fn(async () => ({
        ok: true as const,
        release,
      }));
      const controller = await optedIn({ ...options(), acquireAdmission });
      const intentPath = path.join(
        userData,
        "installed-updates/restore-pending.json",
      );
      await fs.writeFile(intentPath, text, { mode: 0o600 });
      const readyBefore = await fs.readFile(ready);
      const receipt = await controller.applyOnNormalQuit(request());
      expect(receipt.status).not.toBe("accepted");
      expect(acquireAdmission).not.toHaveBeenCalled();
      expect(mocks.helper).not.toHaveBeenCalled();
      expect(quit).not.toHaveBeenCalled();
      expect(await fs.readFile(ready)).toEqual(readyBefore);
      expect(await fs.readFile(intentPath, "utf8")).toBe(text);
      await controller.close();
    },
  );

  it("applies once with relaunch false and no recursive Quit, retaining admission", async () => {
    const acquireAdmission = vi.fn(async () => ({
      ok: true as const,
      release,
    }));
    const controller = await optedIn({ ...options(), acquireAdmission });
    const original = request();
    // The runtime computes the readiness budget after this instant, so the
    // remaining deadline at this instant is an exact upper bound under load.
    const before = Date.now();
    const first = controller.applyOnNormalQuit(original);
    const second = controller.applyOnNormalQuit(
      request(original.deadlineAt + 100_000),
    );
    expect(second).toBe(first);
    // The restore fence reads the filesystem before admission, so admission is
    // acquired after the call returns rather than synchronously inside it.
    expect(await first).toEqual({ status: "accepted", relaunch: false });
    expect(acquireAdmission).toHaveBeenCalledWith(expect.any(Function), {
      ...original,
      relaunch: false,
      requestQuit: false,
    });
    expect(mocks.helper).toHaveBeenCalledOnce();
    expect(mocks.helper.mock.calls[0]![1]).toMatchObject({
      action: "apply",
      relaunch: false,
      source,
      target,
    });
    const launch = mocks.helper.mock.calls[0]![2];
    expect(launch.deadlineAt).toBe(original.deadlineAt);
    expect(launch.canStartEffect()).toBe(true);
    expect(launch.readinessTimeoutMs).toBeGreaterThan(0);
    expect(launch.readinessTimeoutMs).toBeLessThanOrEqual(
      original.deadlineAt - before,
    );
    const saved = JSON.parse(await fs.readFile(ready, "utf8"));
    expect(saved.operation.operationId).toBe(
      mocks.helper.mock.calls[0]![1].operationId,
    );
    expect(saved.helper).toEqual({ pid: 123, processStart: "fixture-start" });
    expect(controller.normalQuitUpdateState()).toMatchObject({
      status: "settled",
      deadlineAt: original.deadlineAt,
    });
    expect(quit).not.toHaveBeenCalled();
    await controller.close();
    expect(release).not.toHaveBeenCalled();
  });

  it("preserves explicit restart's relaunch true and Quit", async () => {
    const acquireAdmission = vi.fn(async () => ({
      ok: true as const,
      release,
    }));
    const controller = await optedIn({ ...options(), acquireAdmission });
    await controller.restart();
    expect(acquireAdmission).toHaveBeenCalledWith(expect.any(Function));
    expect(mocks.helper.mock.calls[0]![1]).toMatchObject({ relaunch: true });
    expect(quit).toHaveBeenCalledOnce();
    await controller.close();
  });

  it.each(["removed", "lost reply"])(
    "serializes another Restart behind a pending discard of the same archive: %s",
    async (result) => {
      const entered = deferred();
      const finish = deferred();
      let refuse = true;
      const controller = await optedIn({
        ...options(),
        acquireAdmission: async () => ({
          ok: true as const,
          release,
          recheck: async () => {
            if (!refuse) return { ok: true as const };
            refuse = false;
            return { ok: false as const, code: "UPDATE_BROWSER_BUSY" };
          },
        }),
      });
      mocks.verify.mockClear();
      mocks.discardPackage.mockClear();
      mocks.discardPackage.mockImplementationOnce(async () => {
        entered.resolve();
        await finish.promise;
        if (result === "lost reply")
          throw new Error("fixture discard reply lost");
      });
      const first = controller.restart();
      await entered.promise;
      try {
        await controller.restartConfirmed(manifest.version);
        expect(mocks.verify).toHaveBeenCalledOnce();
        expect(mocks.discardPackage).toHaveBeenCalledOnce();
        expect(mocks.helper).not.toHaveBeenCalled();
      } finally {
        finish.resolve();
        await first;
      }
      await controller.restartConfirmed(manifest.version);
      if (result === "lost reply") {
        expect(mocks.verify).toHaveBeenCalledOnce();
        expect(mocks.discardPackage).toHaveBeenCalledOnce();
        expect(mocks.helper).not.toHaveBeenCalled();
      } else {
        expect(mocks.verify).toHaveBeenCalledTimes(2);
        expect(mocks.helper).toHaveBeenCalledOnce();
      }
      await controller.close();
    },
  );

  it("does not acquire admission or copy when already expired", async () => {
    const acquireAdmission = vi.fn(options().acquireAdmission);
    const controller = await optedIn({ ...options(), acquireAdmission });
    expect(
      await controller.applyOnNormalQuit(request(Date.now() - 1)),
    ).toMatchObject({
      status: "skipped",
      code: "UPDATE_QUIT_DEADLINE_EXPIRED",
    });
    expect(acquireAdmission).not.toHaveBeenCalled();
    expect(mocks.copyApp).not.toHaveBeenCalled();
    expect(mocks.helper).not.toHaveBeenCalled();
    await controller.close();
  });

  it.each([
    "acquire",
    "source-read",
    "verify",
    "before-copy",
    "copy",
    "after-copy",
    "dispatch-record",
    "helper-ack",
  ])(
    "rechecks the original absolute deadline after late %s",
    async (boundary) => {
      let clock = Date.now();
      const deadlineAt = clock + 10_000;
      vi.spyOn(Date, "now").mockImplementation(() => clock);
      const recheck = vi.fn(async () => {
        if (
          (boundary === "before-copy" && recheck.mock.calls.length === 1) ||
          (boundary === "after-copy" && recheck.mock.calls.length === 2)
        )
          clock = deadlineAt;
        return { ok: true as const };
      });
      const controller = await optedIn({
        ...options(),
        acquireAdmission: async () => {
          if (boundary === "acquire") clock = deadlineAt;
          return { ok: true as const, release, recheck };
        },
      });
      if (boundary === "source-read") {
        const exec = mocks.exec.getMockImplementation()!;
        mocks.exec.mockImplementation(async (...args) => {
          const value = await exec(...args);
          if (args[1][0].endsWith("update-slot.mjs")) clock = deadlineAt;
          return value;
        });
      }
      if (boundary === "verify") {
        const verify = mocks.verify.getMockImplementation();
        const value = await mocks.verify();
        mocks.verify.mockImplementation(async (...args) => {
          clock = deadlineAt;
          return verify ? verify(...args) : value;
        });
      }
      if (boundary === "copy") {
        const copy = mocks.copyApp.getMockImplementation()!;
        mocks.copyApp.mockImplementation(async (...args) => {
          await copy(...args);
          clock = deadlineAt;
        });
      }
      if (boundary === "dispatch-record") {
        const write = fs.writeFile.bind(fs);
        vi.spyOn(fs, "writeFile").mockImplementation(async (...args) => {
          await write(...args);
          const to = args[0];
          if (
            String(to) === ready &&
            JSON.parse(await fs.readFile(ready, "utf8")).operation
          )
            clock = deadlineAt;
        });
      }
      if (boundary === "helper-ack") {
        const helper = mocks.helper.getMockImplementation()!;
        mocks.helper.mockImplementation(async (...args) => {
          const value = await helper(...args);
          clock = deadlineAt;
          return value;
        });
      }
      const receipt = await controller.applyOnNormalQuit(request(deadlineAt));
      expect(receipt.status).toBe(
        [
          "acquire",
          "verify",
          "copy",
          "after-copy",
          "dispatch-record",
          "helper-ack",
        ].includes(boundary)
          ? "unknown"
          : "blocked",
      );
      expect(quit).not.toHaveBeenCalled();
      expect(mocks.helper).toHaveBeenCalledTimes(
        boundary === "helper-ack" ? 1 : 0,
      );
      if (
        [
          "acquire",
          "verify",
          "copy",
          "after-copy",
          "dispatch-record",
          "helper-ack",
        ].includes(boundary)
      )
        expect(release).not.toHaveBeenCalled();
      else expect(release).toHaveBeenCalledOnce();
      await controller.close();
    },
  );

  it("keeps a successor core and a new desktop out while a late copy finishes after Quit", async () => {
    const copying = deferred();
    const finish = deferred();
    const copied = deferred();
    const copy = mocks.copyApp.getMockImplementation()!;
    const releaseAdmission = vi.fn();
    mocks.copyApp.mockImplementationOnce(async (...args) => {
      copying.resolve();
      await finish.promise;
      try {
        await copy(...args);
      } finally {
        copied.resolve();
      }
    });
    let witness: WeakRef<PromotionLeaseHandle> | undefined;
    const controller = await optedIn({
      ...options(),
      acquireAdmission: async () => {
        const lease = await acquirePromotionLease(
          userData,
          build.buildId,
          "promotion",
        );
        if (!lease) return { ok: false, code: "UPDATE_WORK_PENDING" };
        witness = new WeakRef(lease);
        return {
          ok: true,
          release: async () => {
            releaseAdmission();
            await releasePromotionLease(lease);
          },
        };
      },
    });
    // Assume the old core is gone and the new one knows nothing in memory.
    // The test uses the real restart decision and kernel lock, with no Go spawn.
    const policy = createRestartPolicy({
      now: Date.now,
      quitting: () => false,
      updating: () => false,
      leaseHeld: () => isPromotionLeaseHeldSync(userData),
    });
    policy.startupFinished();
    const recover = vi.fn(async () => {});
    const nextStart = () =>
      withStartupPromotionLease(userData, "successor", recover);
    const later = { kind: "after", ms: 1_000 };
    try {
      vi.useFakeTimers({ toFake: ["Date", "setTimeout", "clearTimeout"] });
      const original = request(Date.now() + 250);
      const receipt = controller.applyOnNormalQuit(original);
      await Promise.race([
        copying.promise,
        receipt.then(() => {
          throw new Error("copy did not begin");
        }),
      ]);
      expect(policy.lost(true)).toEqual(later);
      await vi.advanceTimersByTimeAsync(251);
      expect(await receipt).toMatchObject({
        status: "unknown",
        code: "UPDATE_QUIT_OUTCOME_UNKNOWN",
      });
      vi.useRealTimers();
      await controller.close();
      const allocated = await fs.readFile(ready, "utf8");
      const { preparation } = JSON.parse(allocated);
      expect(preparation).toMatchObject({ source, target });
      const marker = path.join(
        path.dirname(ready),
        "package-cleanup-pending.json",
      );
      const markerBytes = await fs.readFile(marker, "utf8");
      expect(JSON.parse(markerBytes).operationRoot).toBe(
        path.join(path.dirname(ready), preparation.operationId),
      );
      const discardCount = mocks.discardPackage.mock.calls.length;
      const staged = path.join(
        path.dirname(ready),
        preparation.operationId,
        "staged.app",
      );
      const payload = path.join(staged, "verified-payload");
      for (const complete of [false, true]) {
        if (complete) {
          finish.resolve();
          await copied.promise;
          await nextTurn();
          expect(await fs.readFile(payload, "utf8")).toBe("fixture");
        } else {
          await expect(fs.stat(staged)).rejects.toMatchObject({
            code: "ENOENT",
          });
        }
        expect(releaseAdmission).not.toHaveBeenCalled();
        expect(policy.look()).toEqual(later);
        await expect(nextStart()).rejects.toThrow("STARTUP_PROMOTION_BUSY");
        expect(recover).not.toHaveBeenCalled();
        expect(await fs.readFile(ready, "utf8")).toBe(allocated);
        expect(await fs.readFile(marker, "utf8")).toBe(markerBytes);
        // The engine can finish releasing its own extraction after the
        // deadline. Desktop may neither discard it again nor remove the bundle.
        expect(mocks.discardPackage).toHaveBeenCalledTimes(
          discardCount + (complete ? 1 : 0),
        );
        expect(mocks.copyApp).toHaveBeenCalledOnce();
        expect(mocks.helper).not.toHaveBeenCalled();
      }
    } finally {
      vi.useRealTimers();
      finish.resolve();
      if (mocks.copyApp.mock.calls.length) await copied.promise;
      await controller.close();
      // Stand in for the termination of the desktop that owned the copy.
      const held = witness?.deref();
      if (held) await releasePromotionLease(held);
    }
    expect(policy.look()).toEqual({ kind: "start" });
    await nextStart();
    expect(recover).toHaveBeenCalledOnce();
  });

  it.each([
    ["copy", "reaches"],
    ["admission", "reaches"],
    ["helper-ack", "reaches"],
    // A timer can end a millisecond before Date.now reaches the deadline.
    ["copy", "is a millisecond short of"],
  ])(
    "keeps a timed-out original %s pending without cleanup, retry or later dispatch when the clock %s the deadline",
    async (boundary, clock) => {
      const reached = deferred();
      const gate = deferred();
      const finished = deferred();
      const selected = {
        ...options(),
        acquireAdmission: async () => {
          if (boundary === "admission") {
            reached.resolve();
            await gate.promise;
          }
          return { ok: true as const, release };
        },
      };
      const controller = await optedIn(selected);
      if (boundary === "copy") {
        const copy = mocks.copyApp.getMockImplementation()!;
        mocks.copyApp.mockImplementation(async (...args) => {
          reached.resolve();
          await gate.promise;
          await copy(...args);
          finished.resolve();
        });
      }
      if (boundary === "helper-ack") {
        const helper = mocks.helper.getMockImplementation()!;
        mocks.helper.mockImplementation(async (...args) => {
          const value = await helper(...args);
          reached.resolve();
          await gate.promise;
          return value;
        });
      }
      // Reach the intended boundary before advancing its deadline. Real file
      // IO on a loaded host must not consume this synthetic timeout budget.
      vi.useFakeTimers({ toFake: ["Date", "setTimeout", "clearTimeout"] });
      const original = request(Date.now() + 250);
      const pending = controller.applyOnNormalQuit(original);
      try {
        await Promise.race([
          reached.promise,
          pending.then(() => {
            throw new Error("FIXTURE_ENDED_BEFORE_SELECTED_BOUNDARY");
          }),
        ]);
        expect(release).not.toHaveBeenCalled();
        if (clock !== "reaches")
          vi.spyOn(Date, "now").mockReturnValue(original.deadlineAt - 1);
        await vi.advanceTimersByTimeAsync(251);
        const receipt = await pending;
        // The code of an expired quit, not the one an ordinary failure of the
        // step would give.
        expect(receipt).toMatchObject({
          status: "unknown",
          code:
            boundary === "admission"
              ? "UPDATE_QUIT_ADMISSION_UNKNOWN"
              : "UPDATE_QUIT_OUTCOME_UNKNOWN",
        });
        expect(
          controller.applyOnNormalQuit(request(Date.now() + 100_000)),
        ).toBe(pending);
      } finally {
        vi.useRealTimers();
      }
      gate.resolve();
      if (boundary === "copy") await finished.promise;
      for (let turn = 0; turn < 8; turn++) await nextTurn();
      expect(mocks.helper).toHaveBeenCalledTimes(
        boundary === "helper-ack" ? 1 : 0,
      );
      expect(release).not.toHaveBeenCalled();
      expect(quit).not.toHaveBeenCalled();
      if (boundary === "copy") {
        const saved = JSON.parse(await fs.readFile(ready, "utf8"));
        expect(saved.preparation).toMatchObject({ source, target });
        expect(saved.operation).toBeNull();
        await expect(
          fs.lstat(
            path.join(path.dirname(ready), saved.preparation.operationId),
          ),
        ).resolves.toBeDefined();
      }
      await controller.close();
      if (boundary === "copy") {
        const originalBytes = await fs.readFile(ready, "utf8");
        const fresh = (await createClassRuntime(options()))!;
        await fresh.initialize();
        expect(fresh.snapshot()).toMatchObject({
          phase: "failed",
          code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
        });
        // The fence stands (this fixture's archive lies outside the update
        // root, so the marker cannot be trusted), but the unfinished copy it
        // guards is reconciled first and nothing else in the record changes.
        const { preparation, stagedIdentity, ...rest } =
          JSON.parse(originalBytes);
        expect(stagedIdentity).toBeDefined();
        expect(await fs.readFile(ready, "utf8")).not.toBe(originalBytes);
        expect(JSON.parse(await fs.readFile(ready, "utf8"))).toEqual(rest);
        await expect(
          fs.lstat(
            path.join(
              path.dirname(ready),
              preparation.operationId,
              "staged.app",
            ),
          ),
        ).rejects.toMatchObject({ code: "ENOENT" });
        expect(mocks.helper).not.toHaveBeenCalled();
        await fresh.close();
      }
    },
  );

  it("checks the host closure before effects even while time remains", async () => {
    let allowed = true;
    const controller = await optedIn({
      ...options(),
      canStartNormalQuitEffect: () => allowed,
      acquireAdmission: async () => ({
        ok: true as const,
        release,
        recheck: async () => {
          allowed = false;
          return { ok: true as const };
        },
      }),
    });
    expect(await controller.applyOnNormalQuit(request())).toMatchObject({
      status: "blocked",
      code: "UPDATE_QUIT_DEADLINE_EXPIRED",
    });
    expect(mocks.copyApp).not.toHaveBeenCalled();
    expect(mocks.helper).not.toHaveBeenCalled();
    expect(release).toHaveBeenCalledOnce();
    await controller.close();
  });
  it.each(["unlink-ack", "fence-parent-sync"])(
    "preserves the original consent outcome after %s during confirmation",
    async (fault) => {
      const first = await prepared();
      const unlink = fs.unlink.bind(fs);
      const open = fs.open.bind(fs);
      let removed = false;
      const unlinkSpy = vi
        .spyOn(fs, "unlink")
        .mockImplementation(async (file) => {
          await unlink(file);
          if (String(file) === unconfirmedFile()) {
            removed = true;
            if (fault === "unlink-ack")
              throw new Error("fixture lost unlink ACK");
          }
        });
      const openSpy = vi
        .spyOn(fs, "open")
        .mockImplementation(async (...args) => {
          const fd = await open(...args);
          if (
            removed &&
            fault === "fence-parent-sync" &&
            String(args[0]) === path.dirname(preferenceFile())
          ) {
            removed = false;
            vi.spyOn(fd, "sync").mockRejectedValue(
              new Error("fixture finalization durability unknown"),
            );
          }
          return fd;
        });
      expect(await first.setInstallOnQuitPreference(true)).toEqual({
        status: "confirmed",
        scope: "install-on-normal-quit",
        enabled: true,
      });
      await first.close();
      unlinkSpy.mockRestore();
      openSpy.mockRestore();
      const fresh = (await createClassRuntime(options()))!;
      await fresh.initialize();
      expect(fresh.installOnQuitPreference()).toEqual({
        status: "confirmed",
        scope: "install-on-normal-quit",
        enabled: true,
      });
      await fresh.close();
    },
  );

  it("publishes the original attempt before synchronous helper reentry", async () => {
    const controller = await optedIn();
    const helper = mocks.helper.getMockImplementation()!;
    let reentered: ReturnType<typeof controller.applyOnNormalQuit> | undefined;
    mocks.helper.mockImplementation(async (...args) => {
      reentered = controller.applyOnNormalQuit(request(Date.now() + 100_000));
      return helper(...args);
    });
    const original = controller.applyOnNormalQuit(request());
    expect(await original).toEqual({ status: "accepted", relaunch: false });
    expect(reentered).toBe(original);
    expect(mocks.helper).toHaveBeenCalledOnce();
    expect(release).not.toHaveBeenCalled();
    expect(quit).not.toHaveBeenCalled();
    await controller.close();
  });
  it("keeps confirmed consent conservative on reload if fence removal was refused", async () => {
    const first = await prepared();
    const unlink = fs.unlink.bind(fs);
    const unlinkSpy = vi
      .spyOn(fs, "unlink")
      .mockImplementation(async (file) => {
        if (String(file) === unconfirmedFile())
          throw new Error("fixture fence removal refused");
        return unlink(file);
      });
    expect(await first.setInstallOnQuitPreference(true)).toEqual({
      status: "confirmed",
      scope: "install-on-normal-quit",
      enabled: true,
    });
    expect(unlinkSpy).toHaveBeenCalledTimes(1);
    await first.close();
    unlinkSpy.mockRestore();
    const fresh = (await createClassRuntime(options()))!;
    await fresh.initialize();
    expect(fresh.installOnQuitPreference()).toEqual({
      ...unknown,
      enabled: false,
    });
    expect(await fresh.setInstallOnQuitPreference(true)).toEqual(unknown);
    await fresh.close();
  });

  it("binds the native launch fence to both original expiry and current hook closure", async () => {
    let allowed = true;
    const controller = await optedIn({
      ...options(),
      canStartNormalQuitEffect: () => allowed,
    });
    const original = request();
    expect(await controller.applyOnNormalQuit(original)).toEqual({
      status: "accepted",
      relaunch: false,
    });
    const launch = mocks.helper.mock.calls[0]![2];
    expect(launch.deadlineAt).toBe(original.deadlineAt);
    expect(launch.canStartEffect()).toBe(true);
    allowed = false;
    expect(launch.canStartEffect()).toBe(false);
    allowed = true;
    vi.spyOn(Date, "now").mockReturnValue(original.deadlineAt);
    expect(launch.canStartEffect()).toBe(false);
    expect(mocks.helper).toHaveBeenCalledOnce();
    await controller.close();
  });
  it.each(["before-rename", "after-rename"])(
    "does not dispatch a consent write when its fence ACK is lost %s",
    async (fault) => {
      const first = await prepared();
      const rename = fs.rename.bind(fs);
      const renameSpy = vi
        .spyOn(fs, "rename")
        .mockImplementation(async (from, to) => {
          if (String(to) !== unconfirmedFile()) return rename(from, to);
          if (fault === "before-rename")
            throw new Error("fixture fence not acknowledged");
          await rename(from, to);
          throw new Error("fixture fence commit ACK lost");
        });
      expect(await first.setInstallOnQuitPreference(true)).toEqual({
        status: "refused",
        code: "UPDATE_QUIT_PREFERENCE_FENCE_UNCONFIRMED",
      });
      expect(
        renameSpy.mock.calls.some(
          (call) => String(call[1]) === preferenceFile(),
        ),
      ).toBe(false);
      await first.close();
      renameSpy.mockRestore();
      const fresh = (await createClassRuntime(options()))!;
      await fresh.initialize();
      expect(fresh.installOnQuitPreference()).toEqual(
        fault === "after-rename"
          ? { ...unknown, enabled: false }
          : {
              status: "confirmed",
              scope: "install-on-normal-quit",
              enabled: false,
            },
      );
      await fresh.close();
    },
  );
});

describe("confirmed updates and unified preference (disposable state, native ports doubled)", () => {
  it("forwards confirmation once and relaunches through the existing installer", async () => {
    const acquireAdmission = vi.fn(async () => ({
      ok: true as const,
      release,
    }));
    const controller = (await createClassRuntime({
      ...options(),
      acquireAdmission,
    }))!;
    await controller.initialize();
    await controller.check(true);
    await controller.download();
    await controller.restartConfirmed("0.0.0");
    expect(acquireAdmission).not.toHaveBeenCalled();
    await controller.restartConfirmed(manifest.version);
    expect(acquireAdmission).toHaveBeenCalledExactlyOnceWith(
      expect.any(Function),
      undefined,
      { kind: "interrupt-browser", version: manifest.version },
    );
    expect(mocks.helper).toHaveBeenCalledOnce();
    expect(mocks.helper.mock.calls[0]![1]).toMatchObject({ relaunch: true });
    expect(quit).toHaveBeenCalledOnce();
    await controller.restartConfirmed(manifest.version);
    expect(mocks.helper).toHaveBeenCalledOnce();
    await controller.close();
  });
  it("persists unified consent and OFF supersedes old install-on-quit", async () => {
    const controller = (await createClassRuntime(options()))!;
    await controller.initialize();
    await controller.setInstallOnQuitPreference(true);
    expect(
      await controller.setAutomaticUpdatePreference(
        false,
        "download-and-install",
      ),
    ).toEqual({
      status: "confirmed",
      enabled: false,
      scope: "download-and-install",
    });
    await controller.close();
    const reopened = (await createClassRuntime(options()))!;
    await reopened.initialize();
    expect(reopened.automaticUpdatePreference()).toEqual({
      status: "confirmed",
      enabled: false,
      scope: "download-and-install",
    });
    await reopened.check(true);
    await reopened.download();
    expect(
      await reopened.applyOnNormalQuit({
        kind: "ordinary-quit",
        deadlineAt: Date.now() + 10000,
      }),
    ).toMatchObject({ status: "skipped", code: "UPDATE_QUIT_NOT_OPTED_IN" });
    expect(mocks.helper).not.toHaveBeenCalled();
    await reopened.close();
  });
  it("preserves lost unified consent ACK across a new lifetime without enabling install", async () => {
    const controller = (await createClassRuntime(options()))!;
    await controller.initialize();
    const preference = path.join(
      userData,
      "installed-updates/automatic-update-preference.json",
    );
    const rename = fs.rename.bind(fs);
    const fault = vi.spyOn(fs, "rename").mockImplementation(async (...args) => {
      await rename(...args);
      if (String(args[1]) === preference)
        throw new Error("lost durable write ACK");
    });
    expect(
      await controller.setAutomaticUpdatePreference(
        true,
        "download-and-install",
      ),
    ).toMatchObject({ status: "unknown" });
    fault.mockRestore();
    await controller.close();
    const reopened = (await createClassRuntime(options()))!;
    await reopened.initialize();
    expect(reopened.automaticUpdatePreference()).toMatchObject({
      status: "unknown",
      enabled: false,
    });
    await reopened.scheduledCheck();
    expect(mocks.download).not.toHaveBeenCalled();
    expect(mocks.helper).not.toHaveBeenCalled();
    await reopened.close();
  });
});

it("projects legacy choices OFF for the unified stable UI without rewriting them", async () => {
  const old = (await createClassRuntime(options()))!;
  await old.initialize();
  await old.setAutomaticUpdatePreference(true);
  await old.setInstallOnQuitPreference(true);
  await old.close();
  const file = path.join(
    userData,
    "installed-updates/automatic-update-preference.json",
  );
  const before = await fs.readFile(file, "utf8");
  const selected = options();
  const controller = (await createClassRuntime({
    ...selected,
    build: {
      ...selected.build,
      version: "0.2.1",
      updateChannel: "github-stable",
      buildVersion: "30",
    },
  }))!;
  await controller.initialize();
  expect(controller.automaticUpdatePreference()).toEqual({
    status: "confirmed",
    enabled: false,
    scope: "download-and-install",
  });
  expect(await fs.readFile(file, "utf8")).toBe(before);
  expect(
    await controller.applyOnNormalQuit({
      kind: "ordinary-quit",
      deadlineAt: Date.now() + 10000,
    }),
  ).toMatchObject({ status: "skipped", code: "UPDATE_QUIT_NOT_OPTED_IN" });
  expect(mocks.helper).not.toHaveBeenCalled();
  await controller.close();
});

// The slot in /Applications, redirected to the disposable one.
async function shared() {
  const physical = slot;
  const globalSlot = "/Applications/Farol.app";
  const receipt = JSON.parse(
    await fs.readFile(physical + ".receipt.json", "utf8"),
  );
  receipt.destination = globalSlot;
  receipt.receipt = globalSlot + ".receipt.json";
  await fs.writeFile(physical + ".receipt.json", JSON.stringify(receipt), {
    mode: 0o600,
  });
  const lstat = fs.lstat.bind(fs);
  const realpath = fs.realpath.bind(fs);
  const open = fs.open.bind(fs);
  const map = (file: unknown) =>
    typeof file === "string" && file.startsWith("/Applications/")
      ? file.replace("/Applications/Farol.app", physical)
      : file;
  const stat = vi
    .spyOn(fs, "lstat")
    .mockImplementation(async (file, ...args) => {
      if (file === "/Applications") {
        const original = await lstat(path.dirname(physical));
        return Object.assign(original, { uid: 0, gid: 80, mode: 0o40775 });
      }
      return lstat(map(file) as string, ...args);
    });
  vi.spyOn(fs, "realpath").mockImplementation(async (file, ...args) =>
    typeof file === "string" &&
    (file === "/Applications" || file.startsWith("/Applications/"))
      ? file
      : realpath(file, ...args),
  );
  vi.spyOn(fs, "open").mockImplementation((file, ...args) =>
    open(map(file) as string, ...args),
  );
  slot = globalSlot;
  return { stat, physical };
}

describe("selected shared slot (redirected disposable filesystem, mocked helper)", () => {
  it("quietly retires a retained 0.5.8 download after adopting 0.5.9", async () => {
    const fixture = await shared();
    const first = await prepared();
    await first.close();
    const record = JSON.parse(await fs.readFile(ready, "utf8"));
    record.manifest = {
      ...record.manifest,
      channel: "stable",
      version: "0.5.8",
      buildVersion: "64",
      archiveName: "Farol-0.5.8-darwin-arm64.zip",
    };
    await fs.writeFile(ready, JSON.stringify(record), { mode: 0o600 });
    await fs.unlink(fixture.physical + ".receipt.json");
    const current = {
      ...build,
      version: "0.5.9",
      updateChannel: "github-stable" as const,
      buildVersion: "65",
      buildId: "0".repeat(64),
    };
    current.buildId = createHash("sha256")
      .update(canonicalBuildIdentityPayload(current))
      .digest("hex");
    const expected = {
      digest: "7".repeat(64),
      version: current.version,
      buildId: current.buildId,
    };
    const adopted = {
      ...manifest,
      channel: "stable",
      version: current.version,
      buildVersion: current.buildVersion,
      sourceCommit: current.sourceCommit,
      sourceTreeDigest: current.sourceTreeDigest,
      buildId: current.buildId,
      artifactSha256: expected.digest,
      archiveName: "Farol-0.5.9-darwin-arm64.zip",
    };
    await fs.writeFile(
      path.join(userData, "installed-updates/adopted-baseline.json"),
      JSON.stringify({
        schema: "farol.adopted-baseline/1",
        slot: "/Applications/Farol.app",
        userData,
        manifest: adopted,
        adoptedAt: "2026-10-21T00:00:00.000Z",
      }),
      { mode: 0o600 },
    );
    mocks.exec.mockResolvedValue({ stdout: JSON.stringify(expected) });
    const controller = (await createClassRuntime({
      ...options(),
      build: current,
      goCoreArtifact: compiledFor(current),
    }))!;
    await controller.initialize();
    expect(controller.snapshot().phase).toBe("idle");
    expect(mocks.reclaimArchive).toHaveBeenCalledOnce();
    await expect(fs.lstat(ready)).rejects.toMatchObject({ code: "ENOENT" });
    expect(mocks.helper).not.toHaveBeenCalled();
    await controller.close();
  });

  it.each(["deadline", "host-withdrawal"] as const)(
    "does not launch an observer after %s during private resource validation",
    async (mode) => {
      await shared();
      let allowed = true;
      const controller = (await createClassRuntime({
        ...options(),
        canStartNormalQuitEffect: () => allowed,
      }))!;
      await controller.initialize();
      await controller.check();
      await controller.download();
      expect(await controller.setInstallOnQuitPreference(true)).toEqual({
        status: "confirmed",
        enabled: true,
        scope: "install-on-normal-quit",
      });
      let reached!: () => void;
      let resume!: () => void;
      const entered = new Promise<void>((resolve) => {
        reached = resolve;
      });
      const gate = new Promise<void>((resolve) => {
        resume = resolve;
      });
      mocks.recheckExecution.mockImplementationOnce(async () => {
        reached();
        await gate;
      });
      const before = mocks.exec.mock.calls.length;
      vi.useFakeTimers({ toFake: ["Date", "setTimeout", "clearTimeout"] });
      const pending = controller.applyOnNormalQuit({
        kind: "ordinary-quit",
        deadlineAt: Date.now() + 250,
      });
      try {
        await Promise.race([
          entered,
          pending.then(() => {
            throw new Error("FIXTURE_ENDED_BEFORE_RECHECK");
          }),
        ]);
        if (mode === "deadline") {
          await vi.advanceTimersByTimeAsync(251);
          expect((await pending).status).toBe("blocked");
        } else {
          allowed = false;
        }
        resume();
        expect((await pending).status).toBe("blocked");
        await nextTurn();
        expect(mocks.exec).toHaveBeenCalledTimes(before);
        expect(mocks.helper).not.toHaveBeenCalled();
        expect(mocks.copyApp).not.toHaveBeenCalled();
        expect(quit).not.toHaveBeenCalled();
        await controller.close();
      } finally {
        resume();
        vi.useRealTimers();
      }
    },
  );

  it("hands off the selected shared slot and never observes the legacy app instead", async () => {
    const fixture = await shared();
    const controller = await prepared();
    await controller.restart();
    expect(mocks.helper).toHaveBeenCalledTimes(1);
    expect(mocks.helper.mock.calls[0]![1]).toMatchObject({
      action: "apply",
      installLocation: "shared",
    });
    expect(
      fixture.stat.mock.calls.some(([file]) => file === fixture.physical),
    ).toBe(false);
    await controller.close();
  });
  it("refuses a changed mutable public source before helper or Quit while preserving private runtime resources", async () => {
    await shared();
    const execution = await mocks.captureExecution({
      expectedDigest: source.digest,
    });
    mocks.captureExecution.mockClear();
    let changed = false;
    const runtimeRecheck = vi.fn(async () => undefined);
    const updateRecheck = vi.fn(async () => {
      if (changed) throw new Error("UPDATE_ACCEPTED_SOURCE_CHANGED");
    });
    const controller = await createClassRuntime({
      ...options(),
      resourcesOrigin: {
        kind: "shared-slot",
        slot: "/Applications/Farol.app",
        app: "/Applications/Farol.app",
        execution,
        recheck: runtimeRecheck,
        recheckUpdateSource: updateRecheck,
      },
    });
    expect(controller).not.toBeNull();
    await controller!.initialize();
    await controller!.check();
    await controller!.download();
    expect(controller!.snapshot().phase).toBe("ready");
    changed = true;
    await runtimeRecheck();
    await controller!.restart();
    expect(updateRecheck).toHaveBeenCalled();
    expect(mocks.captureExecution).not.toHaveBeenCalled();
    expect(mocks.helper).not.toHaveBeenCalled();
    expect(quit).not.toHaveBeenCalled();
    await controller!.close();
  });

  it("executes shared-slot observations only from the independently anchored private image", async () => {
    await shared();
    const controller = await prepared();
    await controller.restart();
    expect(mocks.captureExecution).toHaveBeenCalledTimes(1);
    expect(mocks.captureExecution.mock.calls[0]![0]).toMatchObject({
      sourceApp: "/Applications/Farol.app",
      expectedDigest: source.digest,
      privateParent: path.join(userData, "installed-updates"),
    });
    const invocations = mocks.exec.mock.calls.filter(
      ([, args]) =>
        args[0]?.endsWith("update-slot.mjs") ||
        args[0]?.endsWith("update-obligations.mjs"),
    );
    expect(invocations.length).toBeGreaterThan(0);
    for (const [executable, args] of invocations) {
      expect(executable).toContain("/private-execution/Farol.app/");
      expect(args[0]).toContain("/private-execution/Farol.app/");
      expect(executable).not.toContain("/Applications/");
    }
    expect(mocks.recheckExecution).toHaveBeenCalled();
  });
  it("refuses an unauthenticated shared image without running a slot helper or recapturing", async () => {
    await shared();
    mocks.captureExecution.mockRejectedValue(
      new Error("UPDATE_EXECUTION_RESOURCES_UNCONFIRMED"),
    );
    const controller = await createClassRuntime(options());
    await controller!.initialize();
    await controller!.check();
    await controller!.download();
    await controller!.restart();
    expect(mocks.captureExecution).toHaveBeenCalledTimes(1);
    expect(mocks.exec).not.toHaveBeenCalled();
    expect(mocks.helper).not.toHaveBeenCalled();
  });
  it("does not consume a shared operation after reopening the legacy copy with identical builds", async () => {
    const fixture = await shared();
    const first = await prepared();
    await first.restart();
    await first.close();
    const bytes = await fs.readFile(ready);
    const op = JSON.parse(bytes.toString()).operation;
    const opRoot = path.join(userData, "installed-updates", op.operationId);
    await fs.writeFile(
      path.join(opRoot, "journal.json"),
      JSON.stringify({
        schema: "farol.installed-update-journal/1",
        ...op,
        phase: "prepared",
      }),
      { mode: 0o600 },
    );
    slot = fixture.physical;
    const legacy = await createClassRuntime(options());
    await legacy!.initialize();
    expect(legacy!.snapshot()).toMatchObject({
      phase: "failed",
      code: "UPDATE_SLOT_BINDING_UNCONFIRMED",
      recoveryRequired: true,
    });
    expect(mocks.helper).toHaveBeenCalledTimes(1);
    expect(mocks.reclaimArchive).not.toHaveBeenCalled();
    expect(await fs.readFile(ready)).toEqual(bytes);
    await legacy!.close();
  });
  it("does not fall back to a valid legacy copy after selected resources displacement", async () => {
    await shared();
    vi.mocked(fs.realpath).mockResolvedValueOnce("/displaced/Farol.app");
    expect(await createClassRuntime(options())).toBeNull();
    expect(mocks.helper).not.toHaveBeenCalled();
    expect(mocks.download).not.toHaveBeenCalled();
  });
  it.each([
    [0o40777, 80],
    [0o40775, 20],
  ])(
    "blocks a shared parent with mode %s and group %s without fallback",
    async (mode, gid) => {
      const fixture = await shared();
      const original = fixture.stat.getMockImplementation()!;
      fixture.stat.mockImplementation(async (file, ...args) => {
        const value = await original(file, ...args);
        if (file === "/Applications") Object.assign(value, { mode, gid });
        return value;
      });
      const controller = await createClassRuntime(options());
      await controller!.initialize();
      await controller!.check();
      await controller!.download();
      await controller!.restart();
      expect(mocks.helper).not.toHaveBeenCalled();
      expect(
        fixture.stat.mock.calls.some(([file]) => file === fixture.physical),
      ).toBe(false);
      await controller!.close();
    },
  );

  describe("first-launch adoption record for the shared slot (startup adopts; the runtime only reads)", () => {
    const sharedSlot = "/Applications/Farol.app";
    const adoptedFile = () =>
      path.join(userData, "installed-updates/adopted-baseline.json");
    const published = () => ({
      ...manifest,
      version: build.version,
      buildVersion: build.buildVersion!,
      buildId: build.buildId,
      sourceCommit: build.sourceCommit,
      sourceTreeDigest: build.sourceTreeDigest,
      artifactSha256: source.digest,
      archiveName: `Farol-${build.version}-darwin-arm64.zip`,
    });
    const recordFor = (overrides: Record<string, unknown> = {}) => ({
      schema: "farol.adopted-baseline/1",
      slot: sharedSlot,
      userData,
      manifest: published(),
      adoptedAt: "2026-10-21T00:00:00.000Z",
      ...overrides,
    });
    async function writeAdopted(value: unknown) {
      await fs.mkdir(path.dirname(adoptedFile()), {
        recursive: true,
        mode: 0o700,
      });
      await fs.writeFile(adoptedFile(), `${JSON.stringify(value)}\n`, {
        mode: 0o600,
      });
    }
    async function dragged() {
      const fixture = await shared();
      await fs.rm(fixture.physical + ".receipt.json");
      mocks.find.mockResolvedValue({ ok: true, value: published() });
      return fixture;
    }
    async function checked() {
      const controller = (await createClassRuntime(options()))!;
      await controller.initialize();
      await controller.check();
      return controller;
    }

    it("recovers a same-build download after shared-slot adoption", async () => {
      const first = await prepared();
      await first.close();
      const retained = JSON.parse(await fs.readFile(ready, "utf8"));
      retained.manifest = published();
      await fs.writeFile(ready, JSON.stringify(retained), { mode: 0o600 });
      await dragged();
      await writeAdopted(recordFor());
      const baseline = await fs.readFile(adoptedFile());
      const controller = (await createClassRuntime(options()))!;
      await controller.initialize();
      expect(controller.snapshot()).toMatchObject({ phase: "idle" });
      expect(mocks.reclaimArchive).toHaveBeenCalledExactlyOnceWith(
        retained.handle,
        expect.objectContaining({ buildId: build.buildId }),
      );
      expect(await fs.readFile(adoptedFile())).toEqual(baseline);
      await expect(fs.lstat(ready)).rejects.toMatchObject({ code: "ENOENT" });
      expect(mocks.helper).not.toHaveBeenCalled();
      await controller.close();
    });

    it("never adopts by itself: without a record the shared runtime reports an unconfirmed source", async () => {
      await dragged();
      const controller = await checked();
      expect(controller.snapshot()).toMatchObject({
        phase: "failed",
        code: "UPDATE_SOURCE_IDENTITY_UNCONFIRMED",
      });
      expect(mocks.find).not.toHaveBeenCalled();
      expect(mocks.discover).not.toHaveBeenCalled();
      await expect(fs.lstat(adoptedFile())).rejects.toMatchObject({
        code: "ENOENT",
      });
      await controller.close();
    });

    it("accepts a valid shared-slot record written at startup, without a lookup or a rewrite", async () => {
      await dragged();
      await writeAdopted(recordFor());
      const bytes = await fs.readFile(adoptedFile());
      const inode = (await fs.lstat(adoptedFile())).ino;
      const controller = await checked();
      expect(controller.snapshot()).toMatchObject({ phase: "available" });
      expect(mocks.find).not.toHaveBeenCalled();
      expect(await fs.readFile(adoptedFile())).toEqual(bytes);
      expect((await fs.lstat(adoptedFile())).ino).toBe(inode);
      await controller.close();
    });

    it("does not adopt over a superseded shared record from discovery", async () => {
      await dragged();
      await writeAdopted(
        recordFor({
          manifest: { ...published(), buildId: "7".repeat(64) },
        }),
      );
      const bytes = await fs.readFile(adoptedFile());
      const controller = await checked();
      expect(controller.snapshot()).toMatchObject({
        phase: "failed",
        code: "UPDATE_SOURCE_IDENTITY_UNCONFIRMED",
      });
      expect(mocks.find).not.toHaveBeenCalled();
      expect(mocks.discover).not.toHaveBeenCalled();
      expect(await fs.readFile(adoptedFile())).toEqual(bytes);
      await controller.close();
    });

    it("refuses a record that names the user slot", async () => {
      const fixture = await dragged();
      await writeAdopted(recordFor({ slot: fixture.physical }));
      const bytes = await fs.readFile(adoptedFile());
      const controller = await checked();
      expect(controller.snapshot()).toMatchObject({
        phase: "failed",
        code: "UPDATE_SOURCE_IDENTITY_UNCONFIRMED",
      });
      expect(mocks.find).not.toHaveBeenCalled();
      expect(await fs.readFile(adoptedFile())).toEqual(bytes);
      await controller.close();
    });

    it.each([
      ["a JSON null file", null],
      ["another profile", recordFor({ userData: "/elsewhere/profile" })],
      [
        "an invalid manifest",
        recordFor({ manifest: { ...published(), artifactSha256: "x" } }),
      ],
    ])("refuses a record that is %s", async (_name, value) => {
      await dragged();
      await writeAdopted(value);
      const bytes = await fs.readFile(adoptedFile());
      const controller = await checked();
      expect(controller.snapshot()).toMatchObject({
        phase: "failed",
        code: "UPDATE_SOURCE_IDENTITY_UNCONFIRMED",
      });
      expect(mocks.find).not.toHaveBeenCalled();
      expect(await fs.readFile(adoptedFile())).toEqual(bytes);
      await controller.close();
    });

    it.each([
      ["malformed JSON", "{not json"],
      ["a JSON string", '"x"'],
      ["an empty file", ""],
      ["an array", "[]"],
    ])(
      "reports an unconfirmed source for %s bytes in the shared record",
      async (_name, raw) => {
        await dragged();
        await fs.mkdir(path.dirname(adoptedFile()), {
          recursive: true,
          mode: 0o700,
        });
        await fs.writeFile(adoptedFile(), raw, { mode: 0o600 });
        const controller = await checked();
        expect(controller.snapshot()).toMatchObject({
          phase: "failed",
          code: "UPDATE_SOURCE_IDENTITY_UNCONFIRMED",
        });
        expect(mocks.find).not.toHaveBeenCalled();
        expect(await fs.readFile(adoptedFile(), "utf8")).toBe(raw);
        await controller.close();
      },
    );

    it("lets an owner-tool receipt win and ignores a stray shared record", async () => {
      await shared();
      await writeAdopted(recordFor());
      const bytes = await fs.readFile(adoptedFile());
      const controller = await checked();
      expect(controller.snapshot()).toMatchObject({ phase: "available" });
      expect(mocks.find).not.toHaveBeenCalled();
      expect(await fs.readFile(adoptedFile())).toEqual(bytes);
      await controller.close();
    });
  });
});

describe("first-launch adoption in the user slot (disposable files; GitHub and native ports doubled)", () => {
  const adoptedFile = () =>
    path.join(userData, "installed-updates/adopted-baseline.json");
  // The release manifest published for exactly the running build.
  const published = () => ({
    ...manifest,
    version: build.version,
    buildVersion: build.buildVersion!,
    buildId: build.buildId,
    sourceCommit: build.sourceCommit,
    sourceTreeDigest: build.sourceTreeDigest,
    artifactSha256: source.digest,
    archiveName: `Farol-${build.version}-darwin-arm64.zip`,
  });
  // A recipient drags the app in: there is no owner-tool receipt.
  async function dragged(value: unknown = { ok: true, value: published() }) {
    await fs.rm(slot + ".receipt.json");
    mocks.find.mockResolvedValue(value);
  }
  async function checked(manual = false) {
    const controller = (await createClassRuntime(options()))!;
    await controller.initialize();
    await controller.check(manual);
    return controller;
  }
  async function noRecord() {
    await expect(fs.lstat(adoptedFile())).rejects.toMatchObject({
      code: "ENOENT",
    });
  }

  it("records one private baseline from the published manifest and proceeds to availability", async () => {
    await dragged();
    const controller = await checked();
    expect(controller.snapshot()).toMatchObject({ phase: "available" });
    expect(mocks.find).toHaveBeenCalledExactlyOnceWith(
      { version: build.version, buildVersion: build.buildVersion },
      "owner-beta",
      expect.anything(),
    );
    const stat = await fs.lstat(adoptedFile());
    expect(stat.mode & 0o777).toBe(0o600);
    expect(stat.nlink).toBe(1);
    expect(JSON.parse(await fs.readFile(adoptedFile(), "utf8"))).toEqual({
      schema: "farol.adopted-baseline/1",
      slot,
      userData,
      manifest: published(),
      adoptedAt: expect.stringMatching(/^\d{4}-\d{2}-\d{2}T/u),
    });
    expect(
      (await fs.readdir(path.dirname(adoptedFile()))).filter((name) =>
        name.startsWith("adopted-baseline.json."),
      ),
    ).toEqual([]);
    await controller.close();
  });

  it.each([
    ["digest", { digest: "0".repeat(64) }],
    ["build identity", { buildId: "0".repeat(64) }],
  ])(
    "refuses a copy whose measured %s differs, writing nothing",
    async (_name, measured) => {
      await dragged();
      mocks.exec.mockImplementation(async () => ({
        stdout: JSON.stringify({ ...source, ...measured }),
      }));
      const controller = await checked();
      expect(controller.snapshot()).toMatchObject({
        phase: "failed",
        code: "UPDATE_ADOPTION_TREE_MISMATCH",
      });
      expect(mocks.discover).not.toHaveBeenCalled();
      await noRecord();
      await controller.close();
    },
  );

  it("refuses a version that is not published, writing nothing", async () => {
    await dragged({ ok: false, code: "release_not_found" });
    const controller = await checked();
    expect(controller.snapshot()).toMatchObject({
      phase: "failed",
      code: "UPDATE_ADOPTION_RELEASE_NOT_FOUND",
    });
    expect(mocks.discover).not.toHaveBeenCalled();
    await noRecord();
    await controller.close();
  });

  it.each([
    ["buildId", { buildId: "7".repeat(64) }],
    ["sourceCommit", { sourceCommit: "7".repeat(40) }],
    ["sourceTreeDigest", { sourceTreeDigest: "7".repeat(64) }],
    ["channel", { channel: "stable" }],
    ["version", { version: "0.1.0-owner.beta.2" }],
    ["buildVersion", { buildVersion: "9" }],
  ])(
    "refuses a manifest whose %s is not the running build",
    async (_name, drift) => {
      await dragged({ ok: true, value: { ...published(), ...drift } });
      const before = mocks.exec.mock.calls.length;
      const controller = await checked();
      expect(controller.snapshot()).toMatchObject({
        phase: "failed",
        code: "UPDATE_ADOPTION_RELEASE_MISMATCH",
      });
      // Nothing was measured: the published statement is refused first.
      expect(mocks.exec).toHaveBeenCalledTimes(before);
      expect(mocks.discover).not.toHaveBeenCalled();
      await noRecord();
      await controller.close();
    },
  );

  it("leaves an owner-tool receipt untouched and never calls adoption", async () => {
    mocks.find.mockResolvedValue({ ok: true, value: published() });
    const receipt = await fs.readFile(slot + ".receipt.json");
    const controller = await checked();
    expect(controller.snapshot()).toMatchObject({ phase: "available" });
    expect(mocks.find).not.toHaveBeenCalled();
    await noRecord();
    expect(await fs.readFile(slot + ".receipt.json")).toEqual(receipt);
    await controller.close();
  });

  it("reuses the record in a later lifetime without adopting again", async () => {
    await dragged();
    const first = await checked();
    await first.close();
    const bytes = await fs.readFile(adoptedFile());
    const inode = (await fs.lstat(adoptedFile())).ino;
    const second = await checked(true);
    expect(second.snapshot()).toMatchObject({ phase: "available" });
    expect(mocks.find).toHaveBeenCalledTimes(1);
    expect(await fs.readFile(adoptedFile())).toEqual(bytes);
    expect((await fs.lstat(adoptedFile())).ino).toBe(inode);
    await second.close();
  });

  it.each([
    [
      "manifest",
      (record: Record<string, any>) => {
        record.manifest.artifactSha256 = "not-a-digest";
      },
    ],
    [
      "slot",
      (record: Record<string, any>) => {
        record.slot = "/elsewhere/Farol.app";
      },
    ],
    [
      "profile",
      (record: Record<string, any>) => {
        record.userData = "/elsewhere/profile";
      },
    ],
    [
      "unknown field",
      (record: Record<string, any>) => {
        record.extra = true;
      },
    ],
  ])("fences a tampered %s without adopting over it", async (_name, tamper) => {
    await dragged();
    const first = await checked();
    await first.close();
    const record = JSON.parse(await fs.readFile(adoptedFile(), "utf8"));
    tamper(record);
    await fs.writeFile(adoptedFile(), JSON.stringify(record));
    const tampered = await fs.readFile(adoptedFile());
    const second = await checked(true);
    expect(second.snapshot()).toMatchObject({
      phase: "failed",
      code: "UPDATE_SOURCE_IDENTITY_UNCONFIRMED",
    });
    expect(mocks.find).toHaveBeenCalledTimes(1);
    expect(await fs.readFile(adoptedFile())).toEqual(tampered);
    await second.close();
  });

  it.each([
    ["malformed JSON", "{not json"],
    ["JSON null", "null"],
    ["a JSON string", '"x"'],
    ["an empty file", ""],
  ])(
    "fences %s bytes in the record without adopting over them",
    async (_name, raw) => {
      await dragged();
      await fs.mkdir(path.dirname(adoptedFile()), { mode: 0o700 });
      await fs.writeFile(adoptedFile(), raw, { mode: 0o600 });
      const controller = await checked();
      expect(controller.snapshot()).toMatchObject({
        phase: "failed",
        code: "UPDATE_SOURCE_IDENTITY_UNCONFIRMED",
      });
      expect(mocks.find).not.toHaveBeenCalled();
      expect(await fs.readFile(adoptedFile(), "utf8")).toBe(raw);
      await controller.close();
    },
  );

  it("accepts a record another writer already published for this build and does not rewrite it", async () => {
    await dragged();
    const other = {
      schema: "farol.adopted-baseline/1",
      slot,
      userData,
      manifest: published(),
      adoptedAt: "2026-10-21T00:00:00.000Z",
    };
    await fs.mkdir(path.dirname(adoptedFile()), { mode: 0o700 });
    await fs.writeFile(adoptedFile(), `${JSON.stringify(other)}\n`, {
      mode: 0o600,
    });
    const bytes = await fs.readFile(adoptedFile());
    const inode = (await fs.lstat(adoptedFile())).ino;
    const first = await checked();
    expect(first.snapshot()).toMatchObject({ phase: "available" });
    await first.close();
    const second = await checked(true);
    expect(second.snapshot()).toMatchObject({ phase: "available" });
    expect(mocks.find).not.toHaveBeenCalled();
    expect(await fs.readFile(adoptedFile())).toEqual(bytes);
    expect((await fs.lstat(adoptedFile())).ino).toBe(inode);
    await second.close();
  });

  // An unsigned build is running. Neither its own published release nor a valid
  // unsigned baseline lets it go on where a signed copy was.
  it.each(["both records", "the signed baseline alone", "the publisher alone"])(
    "stays closed in the profile of a signed copy (%s) and changes nothing",
    async (name) => {
      await dragged();
      const row = signedCases.records.find((entry) => entry.name === name)!;
      const directory = path.dirname(adoptedFile());
      await fs.mkdir(directory, { mode: 0o700 });
      const files = {
        "adopted-baseline.json":
          row.baseline ??
          `${JSON.stringify({
            schema: "farol.adopted-baseline/1",
            slot,
            userData,
            manifest: published(),
            adoptedAt: "2026-10-21T00:00:00.000Z",
          })}\n`,
        ...(row.publisher ? { "publisher.json": row.publisher } : {}),
      };
      const text = (raw: string) =>
        raw.replace("<slot>", slot).replace("<profile>", userData);
      for (const [file, raw] of Object.entries(files))
        await fs.writeFile(path.join(directory, file), text(raw), {
          mode: 0o600,
        });
      const controller = await checked();
      expect(controller.snapshot()).toMatchObject({
        phase: "failed",
        code: "UPDATE_SOURCE_IDENTITY_UNCONFIRMED",
      });
      expect(mocks.find).not.toHaveBeenCalled();
      expect(mocks.discover).not.toHaveBeenCalled();
      for (const [file, raw] of Object.entries(files))
        expect(await fs.readFile(path.join(directory, file), "utf8")).toBe(
          text(raw),
        );
      await controller.close();
    },
  );

  it("refuses a record that names the shared slot, never using it for the user slot", async () => {
    await dragged();
    await fs.mkdir(path.dirname(adoptedFile()), { mode: 0o700 });
    await fs.writeFile(
      adoptedFile(),
      `${JSON.stringify({
        schema: "farol.adopted-baseline/1",
        slot: "/Applications/Farol.app",
        userData,
        manifest: published(),
        adoptedAt: "2026-10-21T00:00:00.000Z",
      })}\n`,
      { mode: 0o600 },
    );
    const bytes = await fs.readFile(adoptedFile());
    const controller = await checked();
    expect(controller.snapshot()).toMatchObject({
      phase: "failed",
      code: "UPDATE_SOURCE_IDENTITY_UNCONFIRMED",
    });
    expect(mocks.find).not.toHaveBeenCalled();
    expect(await fs.readFile(adoptedFile())).toEqual(bytes);
    await controller.close();
  });

  it("publishes nothing when a crash left only a temporary file, and adopts normally afterwards", async () => {
    await dragged();
    // writeRecord stages `<file>.<24 hex>` and publishes it by rename. A crash
    // between the staged write and the rename leaves only this file behind.
    const stray = `${adoptedFile()}.${"ab".repeat(12)}`;
    await fs.mkdir(path.dirname(adoptedFile()), { mode: 0o700 });
    await fs.writeFile(
      stray,
      `${JSON.stringify({ schema: "farol.adopted-baseline/1" })}\n`,
      { mode: 0o600 },
    );
    await noRecord();
    const controller = await checked();
    expect(controller.snapshot()).toMatchObject({ phase: "available" });
    expect(mocks.find).toHaveBeenCalledTimes(1);
    const stat = await fs.lstat(adoptedFile());
    expect(stat.nlink).toBe(1);
    expect(stat.mode & 0o777).toBe(0o600);
    expect(JSON.parse(await fs.readFile(adoptedFile(), "utf8"))).toMatchObject({
      slot,
      userData,
      manifest: published(),
    });
    await controller.close();
    const next = await checked(true);
    expect(next.snapshot()).toMatchObject({ phase: "available" });
    expect(mocks.find).toHaveBeenCalledTimes(1);
    await next.close();
  });

  it("lets the update receipt win over an adopted baseline after an update", async () => {
    await dragged();
    const controller = await prepared();
    expect(mocks.find).toHaveBeenCalledTimes(1);
    const adopted = await fs.readFile(adoptedFile());
    await controller.restart();
    const retained = JSON.parse(await fs.readFile(ready, "utf8"));
    const op = retained.operation;
    await fs.writeFile(
      path.join(userData, "installed-updates", op.operationId, "journal.json"),
      JSON.stringify({
        schema: "farol.installed-update-journal/1",
        ...op,
        phase: "completed",
      }),
      { mode: 0o600 },
    );
    await fs.mkdir(
      path.join(userData, "installed-updates", op.operationId, "previous.app"),
    );
    mocks.exec.mockImplementation(async (_file: unknown, args: string[]) => {
      if (_file === "/bin/ps") throw { code: 1, stdout: "", stderr: "" };
      return {
        stdout: JSON.stringify(
          args[0]!.endsWith("update-obligations.mjs")
            ? {
                drained: true,
                obligationCount: 0,
                unreadableCount: 0,
                changedCount: 0,
              }
            : args[1]!.endsWith("previous.app")
              ? source
              : target,
        ),
      };
    });
    const updatedBuild = {
      ...build,
      version: manifest.version,
      buildVersion: manifest.buildVersion,
      buildId: manifest.buildId,
    };
    const updated = (await createClassRuntime({
      ...options(),
      build: updatedBuild,
      goCoreArtifact: compiledFor(updatedBuild),
    }))!;
    await updated.initialize();
    const receipt = JSON.parse(
      await fs.readFile(
        path.join(userData, "installed-updates/last-update.json"),
        "utf8",
      ),
    );
    expect(receipt.runningBuildId).toBe(manifest.buildId);
    // The adopted record describes the old build. The running build would be
    // refused against it, so a successful check proves the receipt was used.
    mocks.discover.mockResolvedValueOnce({ ok: true, value: null });
    await updated.check(true);
    expect(updated.snapshot().phase).toBe("idle");
    expect(mocks.find).toHaveBeenCalledTimes(1);
    expect(await fs.readFile(adoptedFile())).toEqual(adopted);
    await updated.close();
  });

  it.each([
    ["a closed network code", { ok: false, code: "network_failure" }],
    ["a rejected request", new Error("offline")],
  ])(
    "writes nothing after %s and adopts once the network returns",
    async (_name, outcome) => {
      await dragged();
      if (outcome instanceof Error) mocks.find.mockRejectedValue(outcome);
      else mocks.find.mockResolvedValue(outcome);
      const offline = await checked();
      expect(offline.snapshot()).toMatchObject({
        phase: "failed",
        code: "UPDATE_ADOPTION_NETWORK_FAILURE",
      });
      await noRecord();
      mocks.find.mockResolvedValue({ ok: true, value: published() });
      await offline.check(true);
      expect(offline.snapshot()).toMatchObject({ phase: "available" });
      expect(
        JSON.parse(await fs.readFile(adoptedFile(), "utf8")),
      ).toMatchObject({ schema: "farol.adopted-baseline/1" });
      await offline.close();
    },
  );

  // A newer published build that the recipient installed by hand over the slot.
  const next = BuildIdentitySchema.parse({
    ...build,
    version: "0.1.0-owner.beta.2",
    buildVersion: "3",
    sourceCommit: "3".repeat(40),
    sourceTreeDigest: "4".repeat(64),
  });
  next.buildId = createHash("sha256")
    .update(canonicalBuildIdentityPayload(next))
    .digest("hex");
  const nextDigest = "a".repeat(64);
  const publishedNext = () => ({
    ...manifest,
    version: next.version,
    buildVersion: next.buildVersion!,
    buildId: next.buildId,
    sourceCommit: next.sourceCommit,
    sourceTreeDigest: next.sourceTreeDigest,
    artifactSha256: nextDigest,
    archiveName: `Farol-${next.version}-darwin-arm64.zip`,
  });
  function measureNext(digest = nextDigest) {
    mocks.exec.mockImplementation(async () => ({
      stdout: JSON.stringify({
        digest,
        version: next.version,
        buildId: next.buildId,
      }),
    }));
  }
  async function checkedNext() {
    const controller = (await createClassRuntime({
      ...options(),
      build: next,
      goCoreArtifact: compiledFor(next),
    }))!;
    await controller.initialize();
    await controller.check(true);
    return controller;
  }
  async function adoptedOld() {
    await dragged();
    const first = await checked();
    expect(first.snapshot()).toMatchObject({ phase: "available" });
    await first.close();
    return fs.readFile(adoptedFile());
  }

  it("re-adopts when a newer published build is installed over an adopted copy", async () => {
    await adoptedOld();
    mocks.find.mockResolvedValue({ ok: true, value: publishedNext() });
    measureNext();
    const controller = await checkedNext();
    expect(controller.snapshot()).toMatchObject({ phase: "available" });
    expect(mocks.find).toHaveBeenCalledTimes(2);
    expect(JSON.parse(await fs.readFile(adoptedFile(), "utf8"))).toMatchObject({
      schema: "farol.adopted-baseline/1",
      slot,
      userData,
      manifest: publishedNext(),
    });
    expect(
      (await fs.readdir(path.dirname(adoptedFile()))).filter((name) =>
        name.startsWith("adopted-baseline.json."),
      ),
    ).toEqual([]);
    await controller.close();
    // A record that already describes the running build is never rewritten.
    const bytes = await fs.readFile(adoptedFile());
    const inode = (await fs.lstat(adoptedFile())).ino;
    const again = await checkedNext();
    expect(again.snapshot()).toMatchObject({ phase: "available" });
    expect(mocks.find).toHaveBeenCalledTimes(2);
    expect(await fs.readFile(adoptedFile())).toEqual(bytes);
    expect((await fs.lstat(adoptedFile())).ino).toBe(inode);
    await again.close();
  });

  it("keeps the superseded record when the new copy does not match its release", async () => {
    const old = await adoptedOld();
    mocks.find.mockResolvedValue({ ok: true, value: publishedNext() });
    measureNext("0".repeat(64));
    const controller = await checkedNext();
    expect(controller.snapshot()).toMatchObject({
      phase: "failed",
      code: "UPDATE_ADOPTION_TREE_MISMATCH",
    });
    expect(await fs.readFile(adoptedFile())).toEqual(old);
    await controller.close();
  });

  it.each([
    [
      "a network failure",
      { ok: false, code: "network_failure" },
      "NETWORK_FAILURE",
    ],
    [
      "an unpublished version",
      { ok: false, code: "release_not_found" },
      "RELEASE_NOT_FOUND",
    ],
    [
      "a manifest of another build",
      { ok: true, value: { ...publishedNext(), buildId: "7".repeat(64) } },
      "RELEASE_MISMATCH",
    ],
  ])("keeps the superseded record after %s", async (_name, lookup, suffix) => {
    const old = await adoptedOld();
    mocks.find.mockResolvedValue(lookup);
    measureNext();
    const controller = await checkedNext();
    expect(controller.snapshot()).toMatchObject({
      phase: "failed",
      code: `UPDATE_ADOPTION_${suffix}`,
    });
    expect(await fs.readFile(adoptedFile())).toEqual(old);
    await controller.close();
  });

  it("keeps a record that changed while the superseded one was being replaced", async () => {
    await adoptedOld();
    const winner = {
      schema: "farol.adopted-baseline/1",
      slot,
      userData,
      manifest: publishedNext(),
      adoptedAt: "2026-10-21T00:00:00.000Z",
    };
    mocks.find.mockImplementation(async () => {
      await fs.writeFile(adoptedFile(), `${JSON.stringify(winner)}\n`);
      return { ok: true, value: publishedNext() };
    });
    measureNext();
    const controller = await checkedNext();
    expect(controller.snapshot()).toMatchObject({ phase: "available" });
    expect(JSON.parse(await fs.readFile(adoptedFile(), "utf8"))).toEqual(
      winner,
    );
    await controller.close();
  });

  it("does not replace a record that is tampered rather than superseded", async () => {
    await adoptedOld();
    const record = JSON.parse(await fs.readFile(adoptedFile(), "utf8"));
    record.slot = "/elsewhere/Farol.app";
    await fs.writeFile(adoptedFile(), JSON.stringify(record));
    const tampered = await fs.readFile(adoptedFile());
    mocks.find.mockResolvedValue({ ok: true, value: publishedNext() });
    measureNext();
    const controller = await checkedNext();
    expect(controller.snapshot()).toMatchObject({
      phase: "failed",
      code: "UPDATE_SOURCE_IDENTITY_UNCONFIRMED",
    });
    expect(mocks.find).toHaveBeenCalledTimes(1);
    expect(await fs.readFile(adoptedFile())).toEqual(tampered);
    await controller.close();
  });

  // An existing file whose JSON content is null is present evidence, not
  // absence: adoption needs the name to be missing (ENOENT).
  it.each([
    ["the adopted record", () => adoptedFile()],
    ["the promotion receipt", () => slot + ".receipt.json"],
    [
      "the update receipt",
      () => path.join(userData, "installed-updates/last-update.json"),
    ],
    ["the repair receipt", () => slot + ".repair.json"],
    [
      "the repair journal",
      () => path.join(path.dirname(slot), ".farol-closed-repair.json"),
    ],
  ])("never adopts over %s when it holds JSON null", async (_name, locate) => {
    await dragged();
    await fs.mkdir(path.dirname(adoptedFile()), { mode: 0o700 });
    const file = locate();
    await fs.writeFile(file, "null\n", { mode: 0o600 });
    const controller = await checked();
    expect(controller.snapshot()).toMatchObject({
      phase: "failed",
      // A null update receipt is refused by recovery itself, before adoption.
      code: file.endsWith("last-update.json")
        ? "UPDATE_RECORD_INVALID"
        : "UPDATE_SOURCE_IDENTITY_UNCONFIRMED",
    });
    expect(mocks.find).not.toHaveBeenCalled();
    expect(mocks.discover).not.toHaveBeenCalled();
    expect(await fs.readFile(file, "utf8")).toBe("null\n");
    if (file !== adoptedFile()) await noRecord();
    expect(
      (await fs.readdir(path.dirname(adoptedFile()))).filter((entry) =>
        entry.startsWith("adopted-baseline.json."),
      ),
    ).toEqual([]);
    await controller.close();
  });

  it("does not adopt when the measurement itself cannot be read", async () => {
    await dragged();
    mocks.exec.mockRejectedValue(new Error("unreadable"));
    const controller = await checked();
    expect(controller.snapshot()).toMatchObject({
      phase: "failed",
      code: "UPDATE_ADOPTION_TREE_UNREADABLE",
    });
    await noRecord();
    await controller.close();
  });
});

describe("immutable operation binding recovery (disposable bytes, mocked effects)", () => {
  it.each([
    "missing",
    "different-slot",
    "different-source",
    "different-target",
    "noncanonical",
    "symlink",
    "hardlink",
    "public",
    "oversized",
  ])(
    "fences authoritative %s binding without adopting, rewriting or dispatching",
    async (variant) => {
      const first = await prepared();
      await first.restart();
      await first.close();
      const retainedBytes = await fs.readFile(ready);
      const record = JSON.parse(retainedBytes.toString());
      const op = record.operation;
      const directory = path.join(
        userData,
        "installed-updates",
        op.operationId,
      );
      const file = path.join(directory, "slot-binding.json");
      const journal = path.join(directory, "journal.json");
      await fs.writeFile(
        journal,
        JSON.stringify({
          schema: "farol.installed-update-journal/1",
          ...op,
          phase: "prepared",
        }),
        { mode: 0o600 },
      );
      const journalBytes = await fs.readFile(journal);
      const binding = await fs.readFile(file);
      if (variant === "missing") await fs.unlink(file);
      if (variant === "different-slot")
        await fs.writeFile(file, installedSlotBindingBytes(op, "shared"));
      if (variant === "different-source" || variant === "different-target") {
        const part = variant === "different-source" ? "source" : "target";
        await fs.writeFile(
          file,
          installedSlotBindingBytes(
            { ...op, [part]: { ...op[part], digest: "e".repeat(64) } },
            "legacy",
          ),
        );
      }
      if (variant === "noncanonical")
        await fs.writeFile(
          file,
          JSON.stringify(JSON.parse(binding.toString()), null, 2),
        );
      if (variant === "symlink") {
        await fs.rename(file, file + ".original");
        await fs.symlink(file + ".original", file);
      }
      if (variant === "hardlink") await fs.link(file, file + ".alias");
      if (variant === "public") await fs.chmod(file, 0o644);
      if (variant === "oversized")
        await fs.writeFile(file, Buffer.alloc(8193, 120));
      const next = await createClassRuntime(options());
      await next!.initialize();
      expect(next!.snapshot()).toMatchObject({
        phase: "failed",
        code: "UPDATE_SLOT_BINDING_UNCONFIRMED",
        recoveryRequired: true,
      });
      expect(mocks.helper).toHaveBeenCalledTimes(1);
      expect(mocks.publishBinding).not.toHaveBeenCalled();
      expect(await fs.readFile(ready)).toEqual(retainedBytes);
      expect(await fs.readFile(journal)).toEqual(journalBytes);
      if (variant === "missing")
        await expect(fs.lstat(file)).rejects.toMatchObject({ code: "ENOENT" });
      await next!.close();
    },
  );
  it("captures the private execution image before publishing dispatch intent", async () => {
    const controller = await prepared();
    const capture = mocks.captureExecution.getMockImplementation()!;
    const seen: unknown[] = [];
    mocks.captureExecution.mockImplementation(async (...args) => {
      seen.push(JSON.parse(await fs.readFile(ready, "utf8")).operation);
      return capture(...args);
    });
    await controller.restart();
    expect(seen).toEqual([null]);
    expect(mocks.helper).toHaveBeenCalledOnce();
    await controller.close();
  });

  it("publishes canonical binding before copy and helper dispatch", async () => {
    const controller = await prepared();
    const copy = mocks.copyApp.getMockImplementation()!;
    mocks.copyApp.mockImplementation(async (from, to) => {
      const directory = path.dirname(to);
      const record = JSON.parse(await fs.readFile(ready, "utf8"));
      expect(
        await fs.readFile(path.join(directory, "slot-binding.json")),
      ).toEqual(installedSlotBindingBytes(record.preparation, "legacy"));
      return copy(from, to);
    });
    await controller.restart();
    expect(mocks.publishBinding).not.toHaveBeenCalled();
    expect(mocks.copyApp).toHaveBeenCalledOnce();
    expect(mocks.helper).toHaveBeenCalledTimes(1);
    // The same private execution image supplies the update helper: apply is
    // dispatched with a Go capability for the running build, never a path.
    expect(mocks.helper.mock.calls[0]![0]).toMatchObject({
      kind: "go",
      helper: { buildId: build.buildId, qualify: expect.any(Function) },
    });
    expect(mocks.captureExecution).toHaveBeenCalledTimes(1);
    expect(mocks.goAdapter).toHaveBeenCalledTimes(1);
    expect(mocks.goAdapter).toHaveBeenLastCalledWith(
      expect.objectContaining({
        build,
        directory: path.join(
          userData,
          "private-execution/Farol.app/Contents/Resources/app",
        ),
      }),
    );
    const request = mocks.helper.mock.calls[0]![1];
    expect(
      await fs.readFile(
        path.join(
          userData,
          "installed-updates",
          request.operationId,
          "slot-binding.json",
        ),
      ),
    ).toEqual(installedSlotBindingBytes(request, "legacy"));
    await controller.close();
  });
  it.each(["confirmed", "lost-publication"])(
    "selects the compiled Go slot publisher and fences %s without a legacy retry",
    async (mode) => {
      const compiled = {
        schema: "farol-core-artifact/1",
        build: {
          buildId: build.buildId,
          sourceSHA: build.sourceCommit,
          sourceTreeDigest: build.sourceTreeDigest,
          platform: { goos: "darwin", goarch: "arm64" },
        },
        binary: { path: "farol-backend", size: 128, sha256: "a".repeat(64) },
      };
      // Source composition only: capture and publication remain mocked here.
      // Separate fixtures exercise real resource attestation and the Go publisher.
      const controller = (await createClassRuntime({
        ...localOptions(),
        goCoreArtifact: compiled,
      }))!;
      await controller.initialize();
      await controller.prepareLocal();
      const publish = mocks.publishBinding.getMockImplementation()!;
      mocks.publishBinding.mockImplementation(async (...args) => {
        expect(args[0]).toMatchObject({
          buildId: build.buildId,
          qualify: expect.any(Function),
        });
        expect(typeof args[0]).toBe("object");
        await publish(...args);
        if (mode === "lost-publication") throw Error("lost Go publication ACK");
      });
      await controller.restart();
      expect(mocks.captureExecution).toHaveBeenCalledTimes(1);
      expect(mocks.publishBinding).toHaveBeenCalledTimes(1);
      if (mode === "confirmed") expect(mocks.helper).toHaveBeenCalledTimes(1);
      else {
        expect(controller.snapshot()).toMatchObject({
          phase: "failed",
          code: "UPDATE_SLOT_BINDING_UNCONFIRMED",
          recoveryRequired: true,
        });
        await controller.restart();
        expect(mocks.publishBinding).toHaveBeenCalledTimes(1);
        expect(mocks.helper).not.toHaveBeenCalled();
        expect(release).not.toHaveBeenCalled();
      }
      await controller.close();
    },
  );
  it("fences a binding changed during copy before helper dispatch", async () => {
    const controller = await prepared();
    const copy = mocks.copyApp.getMockImplementation()!;
    mocks.copyApp.mockImplementation(async (from, to) => {
      await copy(from, to);
      const op = JSON.parse(await fs.readFile(ready, "utf8")).preparation;
      await fs.writeFile(
        path.join(path.dirname(to), "slot-binding.json"),
        installedSlotBindingBytes(op, "shared"),
      );
    });
    await controller.restart();
    expect(controller.snapshot()).toMatchObject({
      phase: "failed",
      code: "UPDATE_SLOT_BINDING_UNCONFIRMED",
      recoveryRequired: true,
    });
    expect(mocks.helper).not.toHaveBeenCalled();
    await controller.close();
  });
  it("keeps a lost publication reply fenced without publishing again or dispatching", async () => {
    const controller = (await createClassRuntime(localOptions()))!;
    await controller.initialize();
    await controller.prepareLocal();
    const publish = mocks.publishBinding.getMockImplementation()!;
    mocks.publishBinding.mockImplementation(async (...args) => {
      await publish(...args);
      throw new Error("fixture lost publication ACK");
    });
    await controller.restart();
    expect(controller.snapshot()).toMatchObject({
      phase: "failed",
      code: "UPDATE_SLOT_BINDING_UNCONFIRMED",
      recoveryRequired: true,
    });
    await controller.restart();
    expect(mocks.publishBinding).toHaveBeenCalledTimes(1);
    expect(mocks.helper).not.toHaveBeenCalled();
    expect(release).not.toHaveBeenCalled();
    await controller.close();
  });
});

describe("attested Go update helper (no Python alternative; mocked launch seam)", () => {
  it("keeps a verified download ready when the running seed has no lifetime guardian", async () => {
    const { helperLifetime: _omitted, ...rest } = options();
    const controller = await createClassRuntime(rest);
    await controller!.initialize();
    await controller!.check();
    await controller!.download();
    await controller!.restart();
    expect(controller!.snapshot()).toMatchObject({
      phase: "ready",
      blockedBy: "UPDATE_HELPER_LIFETIME_UNAVAILABLE",
    });
    expect(mocks.helper).not.toHaveBeenCalled();
    expect(mocks.copyApp).not.toHaveBeenCalled();
    expect(mocks.publishBinding).not.toHaveBeenCalled();
    expect(quit).not.toHaveBeenCalled();
    expect(JSON.parse(await fs.readFile(ready, "utf8")).operation).toBeNull();
    await controller!.close();
  });
  async function legacy() {
    const { goCoreArtifact: _omitted, ...rest } = options();
    const controller = await createClassRuntime(rest);
    expect(controller).not.toBeNull();
    await controller!.initialize();
    await controller!.check();
    await controller!.download();
    expect(controller!.snapshot().phase).toBe("ready");
    return controller!;
  }

  it("refuses a legacy build's apply with a closed reason before any copy, binding or process", async () => {
    const controller = await legacy();
    await controller.restart();
    expect(controller.snapshot()).toMatchObject({
      phase: "ready",
      blockedBy: "UPDATE_HELPER_GO_CORE_REQUIRED",
    });
    expect(mocks.helper).not.toHaveBeenCalled();
    expect(mocks.publishBinding).not.toHaveBeenCalled();
    expect(mocks.goAdapter).not.toHaveBeenCalled();
    expect(mocks.copyApp).not.toHaveBeenCalled();
    expect(mocks.captureExecution).not.toHaveBeenCalled();
    expect(release).not.toHaveBeenCalled();
    expect(quit).not.toHaveBeenCalled();
    // No interpreter is started on any path of the refused attempt.
    expect(JSON.stringify(mocks.exec.mock.calls)).not.toMatch(/python/u);
    expect(JSON.parse(await fs.readFile(ready, "utf8")).operation).toBeNull();
    await controller.close();
  });

  it("settles a legacy build's known source without needing another helper", async () => {
    const first = await prepared();
    await first.restart();
    const op = JSON.parse(await fs.readFile(ready, "utf8")).operation;
    await fs.writeFile(
      path.join(userData, "installed-updates", op.operationId, "journal.json"),
      JSON.stringify({
        schema: "farol.installed-update-journal/1",
        ...op,
        phase: "prepared",
      }),
      { mode: 0o600 },
    );
    mocks.exec.mockImplementation(async (file: unknown, args: string[]) =>
      file === "/bin/ps"
        ? Promise.reject({ code: 1, stdout: "", stderr: "" })
        : {
            stdout: JSON.stringify(
              args[0]!.endsWith("update-obligations.mjs")
                ? {
                    drained: true,
                    obligationCount: 0,
                    unreadableCount: 0,
                    changedCount: 0,
                  }
                : args[1]!.endsWith("staged.app")
                  ? target
                  : source,
            ),
          },
    );
    const { goCoreArtifact: _omitted, ...rest } = options();
    const next = await createClassRuntime(rest);
    await next!.initialize();
    expect(next!.snapshot()).toMatchObject({
      phase: "failed",
      recoveryRequired: false,
    });
    const dispatched = mocks.helper.mock.calls.length;
    expect(mocks.helper).toHaveBeenCalledTimes(dispatched);
    expect(next!.snapshot()).toMatchObject({
      phase: "failed",
      recoveryRequired: false,
    });
    expect(JSON.stringify(mocks.exec.mock.calls)).not.toMatch(/python/u);
    await next!.close();
  });

  it("refuses with the existing not-started reason, never Python, when the Go capability fails to qualify", async () => {
    const controller = await prepared();
    const actual = await vi.importActual<
      typeof import("../../src/modules/release/infra/native/helper")
    >("../../src/modules/release/infra/native/helper");
    // The engine has already bound the slot. Only the helper needs a capability.
    mocks.goAdapter.mockImplementationOnce(() => {
      throw new Error("UPDATE_SLOT_BINDING_GO_BUILD_MISMATCH");
    });
    const selections: unknown[] = [];
    mocks.helper.mockImplementationOnce(async (selection, request) => {
      selections.push(selection);
      return actual.startInstalledUpdateHelper(selection, request);
    });
    await controller.restart();
    expect(selections).toEqual([
      { kind: "refused", reason: "helper_preflight_failed" },
    ]);
    expect(controller.snapshot()).toMatchObject({
      phase: "ready",
      blockedBy: "UPDATE_HELPER_NOT_STARTED",
    });
    expect(JSON.stringify(mocks.exec.mock.calls)).not.toMatch(/python/u);
    expect(JSON.parse(await fs.readFile(ready, "utf8")).operation).toBeNull();
    expect(release).toHaveBeenCalledTimes(1);
    expect(quit).not.toHaveBeenCalled();
    await controller.close();
  });

  it("dispatches the live helper, with no promotion lease, for an ordinary update", async () => {
    const controller = await prepared();
    await controller.restart();
    const [selection, , launch] = mocks.helper.mock.calls[0]!;
    expect(selection).toMatchObject({ kind: "go" });
    // An ordinary installed update has no promotion lease to hand over.
    expect(launch.promotionLease).toBeUndefined();
    await controller.close();
  });
});

describe("what a start recovers behind the cleanup of the engine (disposable state, engine scripted)", () => {
  const installed = () => path.join(userData, "installed-updates");
  const markerFile = () =>
    path.join(installed(), "package-cleanup-pending.json");
  const handle = () => path.join(installed(), "github-updates/archive.zip");
  beforeEach(async () => {
    // The process that wrote a record has ended.
    const base = mocks.exec.getMockImplementation()!;
    mocks.exec.mockImplementation(async (file: unknown, args: string[]) => {
      if (file !== "/bin/ps") return base(file, args);
      throw Object.assign(new Error("exit 1"), {
        code: 1,
        stdout: "",
        stderr: "",
      });
    });
    await fs.mkdir(installed(), { mode: 0o700, recursive: true });
    await fs.chmod(installed(), 0o700);
  });
  /** The cleanup of a start left something, or could not look everywhere. */
  const cleaned = (kept: number, incomplete = false) =>
    mocks.cleanup.mockImplementation(async () => {
      const { dev, ino } = await fs.lstat(installed(), { bigint: true });
      return {
        complete: kept === 0 && !incomplete,
        incomplete,
        kept,
        device: String(dev),
        inode: String(ino),
      };
    });
  const exists = (file: string) =>
    fs.lstat(file).then(
      () => true,
      () => false,
    );
  const lifetime = async () => {
    const controller = (await createClassRuntime(options()))!;
    await controller.initialize();
    return controller;
  };
  // What a leftover holds, and whether it may go, is judged by Go.
  const pendingFile = () => path.join(installed(), "download-pending.json");
  const readyFile = () => path.join(installed(), "ready.json");
  /** The first lifetime dies while a package is judged; the record says so. */
  const interrupted = async () => {
    mocks.download.mockImplementation(async (_manifest, progress) => {
      await progress.verifying();
      throw new Error("fixture lost verifier result");
    });
    const first = await createClassRuntime(options());
    await first!.initialize();
    await first!.check();
    await first!.download();
    await first!.close();
    mocks.cleanup.mockClear();
    const intent = JSON.parse(await fs.readFile(pendingFile(), "utf8"));
    expect(intent.download.phase).toBe("verifying");
    return path.join(installed(), `download-${intent.download.id}`);
  };
  describe("a download interrupted in its verifying phase", () => {
    it("says that it was interrupted once its stage is gone", async () => {
      const stage = await interrupted();
      const controller = await lifetime();
      expect(controller.snapshot()).toMatchObject({
        phase: "failed",
        code: "UPDATE_DOWNLOAD_INTERRUPTED",
        recoveryRequired: false,
      });
      expect(mocks.cleanup).toHaveBeenCalledOnce();
      expect(await exists(stage)).toBe(false);
      expect(await exists(pendingFile())).toBe(false);
      await controller.close();
    });
    // The failure notice of an unresolved stage outcome is never acknowledgeable:
    // it is created blocked, so nothing durable records it as seen.
    it.each([
      "UPDATE_DOWNLOAD_EXTRACTION_UNCONFIRMED",
      "UPDATE_DOWNLOAD_STAGE_CHANGED",
      "UPDATE_DOWNLOAD_STAGE_DISPLACED",
    ])("reports a stage that stays as %s, blocked", async (code) => {
      const stage = await interrupted();
      mocks.reconcile.mockResolvedValue(code);
      const controller = await lifetime();
      const view = controller.snapshot();
      expect(view).toMatchObject({
        phase: "failed",
        code,
        recoveryRequired: true,
      });
      expect((view as { notice?: unknown }).notice).toMatchObject({
        seen: false,
        blockedBy: code,
      });
      expect(await exists(stage)).toBe(true);
      expect(await exists(pendingFile())).toBe(true);
      await controller.close();
    });
  });

  describe("a Ready update beside an extraction that the cleanup kept", () => {
    // The lifetime that verified it died with a child nobody can name. Recovery
    // must not start a second verification beside an outcome nobody knows.
    const readyRecord = async () => {
      await (await prepared()).close();
      mocks.verify.mockClear();
      return fs.readFile(readyFile());
    };
    it.each([
      ["kept an extraction", () => cleaned(1)],
      ["did not see all", () => cleaned(0, true)],
    ])(
      "starts no verification at any launch when the cleanup %s",
      async (_name, arrange) => {
        const record = await readyRecord();
        arrange();
        for (let launch = 0; launch < 2; launch++) {
          const controller = await lifetime();
          await controller.restart();
          expect(controller.snapshot()).toMatchObject({
            phase: "failed",
            code: "UPDATE_DOWNLOAD_EXTRACTION_UNCONFIRMED",
            recoveryRequired: true,
          });
          await controller.close();
        }
        expect(mocks.verify).not.toHaveBeenCalled();
        expect(mocks.helper).not.toHaveBeenCalled();
        expect(await fs.readFile(readyFile())).toEqual(record);
        expect(await exists(markerFile())).toBe(false);
      },
    );
    it("verifies once the cleanup saw all and kept nothing", async () => {
      await readyRecord();
      const controller = await lifetime();
      expect(controller.snapshot().phase).toBe("ready");
      expect(mocks.verify).toHaveBeenCalledTimes(1);
      await controller.close();
    });
  });

  describe("after a Quit deadline expires mid-apply", () => {
    let clock: number;
    let deadlineAt: number;
    const request = () => ({ kind: "ordinary-quit" as const, deadlineAt });
    const optedIn = async () => {
      const controller = (await createClassRuntime(options()))!;
      await controller.initialize();
      await controller.check();
      await controller.download();
      expect(await controller.setInstallOnQuitPreference(true)).toMatchObject({
        status: "confirmed",
      });
      return controller;
    };
    beforeEach(() => {
      clock = Date.now();
      deadlineAt = clock + 10_000;
      vi.spyOn(Date, "now").mockImplementation(() => clock);
      // The retained archive sits where the transport keeps it: inside the
      // update root, which is what a marker's handle must name.
      mocks.download.mockResolvedValue({
        ok: true,
        value: {
          handle: handle(),
          manifest,
          identity: { ...manifest, updateChannel: "github-owner-beta" },
          stagedAppPath: staging,
          stagingRoot: path.dirname(staging),
        },
      });
    });
    const preparedCopyOf = async () => {
      const [operation] = (await fs.readdir(installed())).filter((name) =>
        /^[0-9a-f]{32}$/u.test(name),
      );
      return path.join(installed(), operation!, "staged.app");
    };

    it("settles a timeout during the copy through the preparation reconciliation", async () => {
      const controller = await optedIn();
      const copy = mocks.copyApp.getMockImplementation()!;
      mocks.copyApp.mockImplementation(async (...args) => {
        await copy(...args);
        clock = deadlineAt;
      });
      expect((await controller.applyOnNormalQuit(request())).status).toBe(
        "unknown",
      );
      const staged = await preparedCopyOf();
      const stale = JSON.parse(await fs.readFile(markerFile(), "utf8"));
      expect(stale.operationRoot).toBe(path.dirname(staged));
      expect(await exists(staged)).toBe(true);
      await controller.close();
      clock = deadlineAt + 60_000;
      const next = await lifetime();
      expect(next.snapshot().phase).toBe("ready");
      expect(await exists(staged)).toBe(false);
      expect(await exists(markerFile())).toBe(false);
      await next.close();
    });
    it("removes that prepared copy before refusing for an extraction that stays", async () => {
      const controller = await optedIn();
      const copy = mocks.copyApp.getMockImplementation()!;
      mocks.copyApp.mockImplementation(async (...args) => {
        await copy(...args);
        clock = deadlineAt;
      });
      await controller.applyOnNormalQuit(request());
      const staged = await preparedCopyOf();
      await controller.close();
      clock = deadlineAt + 60_000;
      cleaned(1);
      const next = await lifetime();
      expect(next.snapshot()).toMatchObject({
        phase: "failed",
        code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
      });
      expect(await exists(staged)).toBe(false);
      expect(await exists(markerFile())).toBe(true);
      await next.close();
    });
    it("settles a verification that finished after the deadline at the next launch", async () => {
      const controller = await optedIn();
      const verify = mocks.verify.getMockImplementation()!;
      mocks.verify.mockImplementationOnce(async (...args) => {
        clock = deadlineAt;
        return verify(...args);
      });
      expect((await controller.applyOnNormalQuit(request())).status).toBe(
        "unknown",
      );
      expect(await exists(markerFile())).toBe(true);
      await controller.close();
      clock = deadlineAt + 60_000;
      const next = await lifetime();
      expect(next.snapshot().phase).toBe("ready");
      expect(await exists(markerFile())).toBe(false);
      await next.close();
    });
  });
});
