import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { writeFileSync } from "node:fs";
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
import { UpdateDriver } from "../../apps/desktop/update/driver/driver";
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
  reclaimArchive: vi.fn(),
  discardPackage: vi.fn(),
  cancelPending: vi.fn(),
  verify: vi.fn(),
  helper: vi.fn(),
  captureStart: vi.fn(),
  exec: vi.fn(),
  copyApp: vi.fn(),
  captureExecution: vi.fn(),
  recheckExecution: vi.fn(),
  stagingParents: [] as string[],
  // The team pinned in the build that judges an imported package.
  team: undefined as string | undefined,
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
    cancelPending: mocks.cancelPending,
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
}));
import {
  composeInstalledUpdates,
  createInstalledUpdateRuntime,
  type InstalledUpdateRuntimeOptions,
} from "../../apps/desktop/update/runtime";
import { installedSlotBindingBytes } from "../../src/modules/release/infra/native/helper";
import { drainInstalledComputerWork } from "../../apps/desktop/update/drain";
import { decidedPorts } from "../support/decided-ports";
import {
  scriptedDelivery,
  scriptPreparation,
  scriptLaunch,
  type ScriptedLaunch,
  type ScriptedRequest,
} from "../support/scripted-delivery";
import { signedCases } from "../support/signed-cases";

// The effects under the TypeScript rules, with the engine that brings an update in
// scripted. The app asks Go for the rules too: createInstalledUpdateRuntime.
const helped = (request: ScriptedRequest, launch: ScriptedLaunch) =>
  mocks.helper("engine", request, launch);
const createClassRuntime = (options: InstalledUpdateRuntimeOptions) =>
  composeInstalledUpdates(
    options,
    (ports) => new InstalledUpdater(decidedPorts(ports)),
    scriptedDelivery(path.join(options.userData, "installed-updates"), {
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
      helper: helped,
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
    directory: path.join(slot, "Contents/Resources/app"),
    userData,
    build,
    // Every update runs the attested Go helper; a legacy build refuses.
    goCoreArtifact: compiledFor(build),
    copyApp: mocks.copyApp,
    physicalFiles: fs,
    acquireAdmission: async () => ({ ok: true as const, release }),
    quit,
    publish: vi.fn(),
  };
}
/** What Go leaves of a restart that has ended, and what then runs. */
async function settledAs(phase: "completed" | "rolled_back") {
  const { stagedIdentity: _, ...record } = JSON.parse(
    await fs.readFile(ready, "utf8"),
  );
  const { operation } = record;
  const root = path.dirname(ready);
  const journal = path.join(root, operation.operationId, "journal.json");
  const receipt = path.join(root, "last-update.json");
  const running = phase === "completed" ? target : source;
  await fs.writeFile(
    journal,
    JSON.stringify({
      schema: "farol.installed-update-journal/1",
      ...operation,
      phase,
    }),
    { mode: 0o600 },
  );
  await fs.writeFile(
    receipt,
    JSON.stringify({
      ...record,
      observedAt: "2020-01-01T00:00:00.000Z",
      phase,
      runningBuildId: running.buildId,
      archiveReleased: true,
    }),
    { mode: 0o600 },
  );
  await fs.unlink(ready);
  mocks.exec.mockImplementation(async (_file: unknown, args: string[]) => ({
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
          : running,
    ),
  }));
  return { journal, receipt };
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
  mocks.reclaimArchive.mockResolvedValue({ ok: true, value: undefined });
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

describe("installed updater composition (disposable filesystem and mocked native/GitHub ports)", () => {
  async function completedOtaHistory() {
    const first = await prepared();
    await first.restart();
    await first.close();
    const { journal: journalFile, receipt: receiptFile } =
      await settledAs("completed");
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
      if (name === "release.delivery.wait" && works.at(-1)?.kind === "launch") {
        const result = await scriptLaunch(
          path.dirname(ready),
          works.at(-1)!.body as Record<string, unknown>,
          helped,
        );
        return ok(results.launch ?? { state: "done", result });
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

  // The engine owns the record, the helper and the proof of its end. Only an
  // outcome says what may happen here; a code alone never releases anything.
  it.each([
    [
      "lost answer",
      {
        state: "failed",
        code: "UPDATE_RECOVERY_UNAVAILABLE",
        unknown: true,
      },
      "UPDATE_STAGING_OUTCOME_UNKNOWN",
    ],
    [
      "refusal known to have failed before its work",
      { state: "failed", code: "UPDATE_HELPER_REFUSED", unknown: false },
      "UPDATE_STAGING_OUTCOME_UNKNOWN",
    ],
    [
      "refusal that nobody proved",
      {
        state: "done",
        result: { outcome: "unknown", code: "UPDATE_HELPER_REFUSED" },
      },
      "UPDATE_HELPER_REFUSED",
    ],
    [
      "block without its record",
      {
        state: "done",
        result: { outcome: "blocked", code: "UPDATE_HELPER_NOT_STARTED" },
      },
      "UPDATE_HELPER_NOT_STARTED",
    ],
  ])(
    "keeps admission and never launches twice after a %s",
    async (_name, launch, code) => {
      await (await prepared()).close();
      const go = scriptedCore({
        settle: await stillReady(),
        verify: { state: "done", result: {} },
        launch,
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
        code,
      });
      const bytes = await fs.readFile(ready, "utf8");
      const { operation } = JSON.parse(bytes);
      expect(operation.operationId).toMatch(/^[a-f0-9]{32}$/u);
      const count = go.works.length;
      await controller.restart();
      await controller.applyOnNormalQuit({
        kind: "ordinary-quit",
        deadlineAt: Date.now() + 10_000,
      });
      expect(go.works).toHaveLength(count);
      expect(go.works.at(-1)!.kind).toBe("launch");
      expect(await fs.readFile(ready, "utf8")).toEqual(bytes);
      expect(mocks.helper).toHaveBeenCalledOnce();
      expect(mocks.copyApp).not.toHaveBeenCalled();
      expect(quit).not.toHaveBeenCalled();
      expect(giveBack).not.toHaveBeenCalled();
      await controller.close();
    },
  );

  it("says on stderr why the engine did not launch the helper", async () => {
    await (await prepared()).close();
    const go = scriptedCore({
      settle: await stillReady(),
      verify: { state: "done", result: {} },
      launch: {
        state: "done",
        result: {
          outcome: "unknown",
          code: "UPDATE_HANDOFF_UNKNOWN",
          reason: "helper_spawn_failed",
        },
      },
    });
    const controller = (await overCore(go.core, {
      acquireAdmission: async () => ({ ok: true, release: async () => {} }),
    }))!;
    await controller.initialize();
    const said = vi.spyOn(process.stderr, "write").mockReturnValue(true);
    try {
      await controller.restart();
      expect(said.mock.calls.map(([line]) => String(line))).toEqual([
        expect.stringMatching(
          /^farol-update-helper \{"operationId":"[a-f0-9]{32}","outcome":"unknown","code":"UPDATE_HANDOFF_UNKNOWN","reason":"helper_spawn_failed"\}\n$/u,
        ),
      ]);
    } finally {
      said.mockRestore();
    }
    await controller.close();
  });

  it("launches the exact preparation with the image of the running build", async () => {
    await (await prepared()).close();
    const go = scriptedCore({
      settle: await stillReady(),
      verify: { state: "done", result: {} },
    });
    let preparation = Buffer.alloc(0);
    // The last look at the browser is the last thing before the launch.
    const recheck = vi.fn(async () => {
      preparation = await fs.readFile(ready);
      return { ok: true as const };
    });
    const controller = (await overCore(go.core, {
      acquireAdmission: async () => ({ ok: true, release, recheck }),
    }))!;
    await controller.initialize();
    const before = Date.now();
    await controller.restart();
    const asked = go.works.filter(({ kind }) => kind === "launch");
    expect(asked).toHaveLength(1);
    const body = asked[0]!.body as Record<string, string>;
    expect(body).toStrictEqual({
      slot,
      version: source.version,
      buildId: source.buildId,
      operationId: JSON.parse(await fs.readFile(ready, "utf8")).operation
        .operationId,
      record: createHash("sha256").update(preparation).digest("hex"),
      app: path.join(userData, "private-execution/Farol.app"),
      digest: source.digest,
      pid: String(process.pid),
      processStart: "fixture-start",
      quit: false,
      deadlineMillis: expect.stringMatching(/^[1-9][0-9]*$/u),
    });
    expect(Number(body.deadlineMillis)).toBeGreaterThan(before);
    expect(Number(body.deadlineMillis)).toBeLessThan(before + 300_000);
    expect(quit).toHaveBeenCalledOnce();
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

  it.each(["spawn", "PID sync", "start time", "last admission"])(
    "preserves a replacement ready during helper %s without sending the request",
    async (boundary) => {
      const controller = await prepared();
      const foreign = await fs.readFile(ready);
      const replace = () => writeFileSync(ready, foreign);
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
      expect(mocks.helper).toHaveBeenCalledTimes(1);
      expect(send).not.toHaveBeenCalled();
      expect(await fs.readFile(ready)).toEqual(foreign);
      expect(release).not.toHaveBeenCalled();
      expect(quit).not.toHaveBeenCalled();
      await controller.close();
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
    // The engine writes this marker first, and the desktop after its refusal.
    const marker = path.join(
      userData,
      "installed-updates/package-cleanup-pending.json",
    );
    const failed: string[] = [];
    const write = fs.writeFile.bind(fs);
    vi.spyOn(fs, "writeFile").mockImplementation(async (...args) => {
      if (args[0] !== marker) return write(...args);
      failed.push("engine");
      throw new Error("fixture cleanup record failed");
    });
    const rename = fs.rename.bind(fs);
    vi.spyOn(fs, "rename").mockImplementation(async (from, to) => {
      if (to !== marker) return rename(from, to);
      failed.push("desktop");
      throw new Error("fixture cleanup record failed");
    });
    await controller.restart();
    expect(failed).toEqual(["engine", "desktop"]);
    await expect(fs.lstat(marker)).rejects.toMatchObject({ code: "ENOENT" });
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
  });

  it("defers automatic retry after a rollback while allowing deliberate retry across restarts", async () => {
    const first = await prepared();
    await first.restart();
    await first.close();
    await settledAs("rolled_back");
    await fs.writeFile(
      path.join(userData, "installed-updates/automatic-update-preference.json"),
      JSON.stringify({
        schema: "farol.installed-automatic-update-preference/2",
        scope: "download-and-install",
        enabled: true,
      }),
      { mode: 0o600 },
    );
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

    it("gives the adopted source to the engine for a kept download", async () => {
      await (await prepared()).close();
      const retained = await fs.readFile(ready);
      await dragged();
      await writeAdopted(recordFor());
      const baseline = await fs.readFile(adoptedFile());
      const controller = (await createClassRuntime(options()))!;
      await controller.initialize();
      expect(controller.snapshot()).toMatchObject({
        phase: "ready",
        version: manifest.version,
      });
      expect(await fs.readFile(adoptedFile())).toEqual(baseline);
      expect(await fs.readFile(ready)).toEqual(retained);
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
    await controller.close();
    await settledAs("completed");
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
    expect(mocks.copyApp).toHaveBeenCalledOnce();
    expect(mocks.helper).toHaveBeenCalledTimes(1);
    // The engine of the same private image becomes the helper, and nothing in
    // the desktop looks for another one.
    expect(mocks.helper.mock.calls[0]![2].image).toEqual({
      app: path.join(userData, "private-execution/Farol.app"),
      digest: source.digest,
    });
    expect(mocks.captureExecution).toHaveBeenCalledTimes(1);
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
});

describe("attested Go update helper (no Python alternative; mocked launch seam)", () => {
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
    expect(mocks.copyApp).not.toHaveBeenCalled();
    expect(mocks.captureExecution).not.toHaveBeenCalled();
    expect(release).not.toHaveBeenCalled();
    expect(quit).not.toHaveBeenCalled();
    // No interpreter is started on any path of the refused attempt.
    expect(JSON.stringify(mocks.exec.mock.calls)).not.toMatch(/python/u);
    expect(JSON.parse(await fs.readFile(ready, "utf8")).operation).toBeNull();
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
