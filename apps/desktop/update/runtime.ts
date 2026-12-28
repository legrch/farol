import { recordedUpdaterPorts } from "../operations/updater";
import type { Client } from "../bridge/client";
import { BridgeError } from "../bridge/errors";
import { UpdateDriver } from "./driver/driver";
import { UpdateDelivery } from "./delivery";
import type { ReleaseDeliveryImage } from "../bridge/wire.ts";
import type { OperationsRecorder } from "../operations/recorder";
import { execFile } from "node:child_process";
import { constants } from "node:fs";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { randomBytes } from "node:crypto";
import { promisify } from "node:util";
import { z } from "zod";
import {
  UPDATE_NOTICE_TIMEOUT_MS,
  UpdateNoticeTimeoutError,
  type ConfirmedUpdateRestart,
  type ReadyUpdate,
  type UpdateHandoff,
} from "../../../src/modules/release/app/installed";
import type { InstalledUpdaterPorts } from "../../../src/modules/release/contract/updater";
import { parseRetainedGithubReleaseManifest } from "../../../src/modules/release/app/github-release";
import type {
  ReleaseManifest,
  RetainedReleaseManifest,
} from "../../../src/modules/release/domain/github";
import { compareReleaseVersions } from "../../../src/modules/release/domain/version";
import {
  AutomaticUpdatePreferenceResultSchema,
  InstallOnQuitPreferenceResultSchema,
  type AutomaticUpdatePreference,
  type AutomaticUpdatePreferenceResult,
  type InstallOnQuitPreference,
  type InstallOnQuitPreferenceResult,
  type NormalQuitApplyContext,
  type NormalQuitUpdateReceipt,
  type NormalQuitUpdateRequest,
  type NormalQuitUpdateState,
  type InstalledUpdateView,
} from "../../../src/modules/release/contract/installed";
import { createGithubUpdateTransport } from "../../../src/modules/release/infra/native/transport";
import {
  captureInstalledProcessStart,
  installedFarolSlot,
  installedSlotBindingBytes,
  INSTALLED_SLOT_BINDING_FILE,
  type InstalledAppLocation,
} from "../../../src/modules/release/infra/native/helper";
import {
  BuildIdentitySchema,
  canonicalBuildIdentityPayload,
  type BuildIdentity,
} from "../../../src/pkg/build-info/identity";
import {
  ADOPTED_BASELINE_FILE,
  adoptedRecordFor,
  adoptionBuildEligible,
  confirmPublisher,
  publishAdoptedRecord,
  readAdoptedRecord,
  recordAbsent,
  resolveAdoptionManifest,
} from "./adoption";

import {
  captureInstalledExecutionSnapshot,
  type InstalledExecutionSnapshot,
} from "./execution";

import {
  UpdatePreferences,
  NoticePreferences,
  AutomaticUpdatePreferences,
  InstallOnQuitPreferences,
  AcceptedBuild,
  PromotionReceipt,
  ClosedRepairReceipt,
  ClosedRepairJournal,
  Operation,
  Retained,
  SavedReceipt,
  RestoreIntent,
  sameBuild,
  sameOperation,
} from "./record";
import {
  canonicalOwnedDirectory,
  privateDirectory,
  readRecord,
  readRestoreIntent,
  repairDirectoryIdentity,
  writeRecord,
} from "./records";
import { installedUpdateStartupDecision, startupHelperState } from "./decision";
import { createPreferences } from "./preference";
import { observeHelper } from "./process";
import { createRelaunchWait } from "./wait";
import {
  confirmStart,
  confirmUserSlotStart,
  createStartup,
  type InstalledUpdateRelaunchGuard,
  type InstalledUpdateRelaunchOptions,
  type InstalledUpdateResourcesOrigin,
} from "./startup";
import {
  createAdmissionGate,
  recheckAdmission,
  type Admission,
} from "./admission";
import {
  applyEntryRefusal,
  applyUnsettledCode,
  classifyPackageVerification,
  confirmationStale,
  increasingRelease,
  prepareFailureHandoff,
  quitDeadlineExpired,
  quitFailureHandoff,
  quitTimerDelayMs,
  verificationHandoff,
} from "./stage";

import { cleanupMarkerFor, DrainReport } from "./intent";
import {
  parseRelaunchHint,
  relaunchExpected,
  relaunchIdentityMismatch,
  relaunchPairMismatch,
  relaunchPhaseInvalid,
  relaunchReceiptMismatch,
  updateIneligible,
} from "./hint";
import {
  deferredPreferences,
  discoveryFindings,
  preferencesUnreadable,
  releaseChannel,
  skippedPreferences,
  stagingUnknown,
} from "./outcome";
import { resourcesOriginRefused } from "./origin";
import {
  automaticChoiceCandidate,
  automaticChoiceView,
  automaticConfirmation,
  automaticScopeRequired,
  automaticUnconfirmedRecord,
  quitChoiceCandidate,
  quitConfirmation,
  quitUnconfirmedRecord,
} from "./choice";
import {
  newFailureNotice,
  noticeDecision,
  noticeSeenRecord,
  noticeUnresolved,
} from "./notice";
import {
  manualReplacementApplies,
  promotionUnconfirmed,
  receiptTargetMismatch,
  repairIdentityMismatch,
  repairInstalledMismatch,
  repairPrevious,
  repairRollbackMismatch,
  repairUnresolved,
} from "./baseline";
import {
  buildForPhase,
  manifestTarget,
  runsAsBuild,
  settledBuild,
} from "./identity";

export { installedUpdateStartupDecision };
export type {
  InstalledUpdateRelaunchGuard,
  InstalledUpdateRelaunchOptions,
  InstalledUpdateResourcesOrigin,
};

const execute = promisify(execFile);

function isIncreasingUpdate(
  manifest: Pick<ReleaseManifest, "version" | "buildVersion">,
  currentVersion: string,
  currentBuildVersion: string,
): boolean {
  return increasingRelease(
    compareReleaseVersions(manifest.version, currentVersion),
    manifest.buildVersion,
    currentBuildVersion,
  );
}

async function runInstalledTrusted(
  directory: string,
  entry: string,
  args: string[],
  timeout = 180000,
  execution?: InstalledExecutionSnapshot,
  beforeEffect: () => void = () => undefined,
): Promise<unknown> {
  await execution?.recheck();
  beforeEffect();
  const { stdout } = await execute(
    execution?.executable ?? process.execPath,
    [path.join(execution?.directory ?? directory, entry), ...args],
    {
      env: {
        PATH: "/usr/bin:/bin",
        ELECTRON_RUN_AS_NODE: "1",
        ELECTRON_NO_ASAR: "1",
      },
      encoding: "utf8",
      maxBuffer: 65536,
      timeout,
    },
  );
  return JSON.parse(stdout) as unknown;
}

export async function readInstalledProcess(
  pid: number,
): Promise<Readonly<{ stdout: string; stderr: string }>> {
  return execute("/bin/ps", ["-p", String(pid), "-o", "lstart="], {
    timeout: 3000,
    maxBuffer: 4096,
    env: { PATH: "/usr/bin:/bin", LC_ALL: "C" },
  });
}

const observeInstalledHelper = (
  helper: z.infer<typeof Retained>["helper"],
  read: typeof readInstalledProcess = readInstalledProcess,
): Promise<"live" | "ended" | "unknown"> => observeHelper(helper, read);

// The startup observation lives in `apps/desktop/update/startup.ts`. These are
// the ports it needs from the release module and the one pinned `ps` read.
const {
  readOperationBinding,
  readOperationJournal,
  readStartupOperationJournal,
  recheckSharedUpdateSource,
  readInstallerManifestForStartup,
  observeSharedSlotStartup,
  observeCompletedPrivateLaunch,
} = createStartup({
  slotBinding: {
    file: INSTALLED_SLOT_BINDING_FILE,
    bytes: (operation, location) =>
      installedSlotBindingBytes(operation, location),
  },
  retained: (record) => parseRetainedGithubReleaseManifest(record),
  compareVersions: (left, right) => compareReleaseVersions(left, right),
  adoptionManifest: ({ build }) => {
    const transport = createGithubUpdateTransport();
    return resolveAdoptionManifest({
      build,
      fetchJson: (url, maximum) => transport.fetchJson(url, maximum),
    });
  },
  readProcess: (pid) => readInstalledProcess(pid),
});

/** Observe one explicit updater relaunch before the first startup lease acquire. */
export async function waitForInstalledUpdateRelaunch(
  options: InstalledUpdateRelaunchOptions,
): Promise<InstalledUpdateRelaunchGuard | null> {
  const hint = parseRelaunchHint(options.args);
  if (hint === null)
    return (
      (await observeSharedSlotStartup(options)) ??
      (await observeCompletedPrivateLaunch(options)) ??
      confirmUserSlotStart(options)
    );
  const build = BuildIdentitySchema.parse(options.build);
  const profile = path.join(
    os.userInfo().homedir,
    "Library/Application Support/io.github.legrch.farol",
  );
  const root = path.join(profile, "installed-updates");
  const actualApp = path.resolve(options.directory, "../../..");
  const privateApp = path.join(root, hint.operationId, "launch-Farol.app");
  const privateLaunch = actualApp === privateApp;
  if (privateLaunch && hint.phase !== "completed")
    throw new Error("UPDATE_RELAUNCH_HINT_INVALID");
  const slot = privateLaunch
    ? "/Applications/Farol.app"
    : installedFarolSlot(options.directory);
  const directory = path.join(
    privateLaunch ? privateApp : slot,
    "Contents/Resources/app",
  );
  if (
    relaunchIdentityMismatch({
      hint,
      build,
      userData: options.userData,
      profile,
      directory: options.directory,
      expectedDirectory: directory,
    })
  )
    throw new Error("UPDATE_RELAUNCH_IDENTITY_MISMATCH");
  if (relaunchPhaseInvalid(hint))
    throw new Error("UPDATE_RELAUNCH_HINT_INVALID");
  const budgets = createRelaunchWait(options, {
    now: options.now ?? (() => performance.now()),
    pause:
      options.pause ??
      ((ms: number) => new Promise<void>((resolve) => setTimeout(resolve, ms))),
  });
  let execution: Promise<InstalledExecutionSnapshot> | undefined;
  const reads: NonNullable<InstalledUpdateRelaunchOptions["observation"]> =
    options.observation ?? {
      canonicalOwnedDirectory,
      readRecord,
      readBuild: async (
        appDirectory: string,
        file: string,
        remaining: number,
      ) => {
        if (slot === "/Applications/Farol.app") {
          if (!pinned || !options.copyApp || !options.physicalFiles)
            throw new Error("UPDATE_EXECUTION_RESOURCES_UNCONFIRMED");
          const expected = relaunchExpected(hint.phase, pinned);
          execution ??= captureInstalledExecutionSnapshot({
            sourceApp: actualApp,
            sourceExecutable: process.execPath,
            privateParent: root,
            expectedDigest: expected.digest,
            copyApp: options.copyApp,
            physicalFiles: options.physicalFiles,
          });
        }
        return runInstalledTrusted(
          appDirectory,
          "update-slot.mjs",
          [file],
          remaining,
          execution ? await execution : undefined,
        );
      },
      readProcess: readInstalledProcess,
    };
  const receiptFile = path.join(
    root,
    hint.action === "apply" ? "ready.json" : "restore-pending.json",
  );
  let pinned: z.infer<typeof Operation> | undefined;

  const observe = async (wait: boolean): Promise<void> => {
    const { remaining, bounded, awaitHelper } = budgets.begin();
    await bounded(() => confirmStart(options, slot, profile));
    if (slot === "/Applications/Farol.app")
      await bounded(() =>
        readInstallerManifestForStartup(options, profile, build),
      );
    const routes = async () => {
      for (const [route, privateMode] of [
        [path.dirname(slot), false],
        [slot, false],
        [directory, false],
        [path.dirname(profile), false],
        [profile, true],
        [root, true],
      ] as const)
        await bounded(() => reads.canonicalOwnedDirectory(route, privateMode));
      const operation = pinned;
      if (operation)
        await bounded(() =>
          reads.canonicalOwnedDirectory(
            path.join(root, operation.operationId),
            true,
          ),
        );
    };
    const correlate = async () => {
      await routes();
      const restoreAbsent = reads.recordAbsent ?? recordAbsent;
      const restoreRecord = (file: string) =>
        bounded(() => readRestoreIntent(file, reads.readRecord, restoreAbsent));
      let receipt: z.infer<typeof Retained> | z.infer<typeof RestoreIntent>;
      if (hint.action === "apply") {
        const raw = await bounded(() => reads.readRecord(receiptFile));
        // A restore record supersedes an apply hint; a null or malformed one is
        // invalid evidence and is classified as such, not as a mismatch.
        if (await restoreRecord(path.join(root, "restore-pending.json")))
          throw new Error("UPDATE_RELAUNCH_RECEIPT_MISMATCH");
        receipt = Retained.parse(raw);
      } else {
        const intent = await restoreRecord(receiptFile);
        if (!intent) throw new Error("UPDATE_RELAUNCH_RECEIPT_MISMATCH");
        receipt = intent;
      }
      const op = receipt.operation;
      if (relaunchReceiptMismatch({ receipt, hint, pinned }))
        throw new Error("UPDATE_RELAUNCH_RECEIPT_MISMATCH");
      if ("preparation" in receipt && receipt.preparation)
        throw new Error("UPDATE_RELAUNCH_RECEIPT_MISMATCH");
      pinned ??= Operation.parse(op);
      await bounded(() =>
        reads.canonicalOwnedDirectory(
          path.join(root, pinned!.operationId),
          true,
        ),
      );
      await bounded(() =>
        readOperationBinding(
          root,
          pinned!,
          slot === "/Applications/Farol.app" ? "shared" : "legacy",
          reads.readRecord,
        ),
      );
      const expected = relaunchExpected(hint.phase, pinned);
      if (relaunchPairMismatch(expected, build, pinned))
        throw new Error("UPDATE_RELAUNCH_IDENTITY_MISMATCH");
      // Read the journal after process observation: a confirmed exit must see
      // the completion written before that exit, not an earlier launch intent.
      const helper = await bounded(() =>
        observeInstalledHelper(hint.helper, reads.readProcess),
      );
      const journal = await bounded(() =>
        readStartupOperationJournal(
          root,
          pinned!,
          slot === "/Applications/Farol.app" ? "shared" : "legacy",
          reads.readRecord,
          "update",
          reads.recordAbsent ?? recordAbsent,
        ),
      );
      if (helper === "unknown")
        throw new Error("UPDATE_RELAUNCH_HELPER_UNCONFIRMED");
      return { journal, helper };
    };
    const physical = async () => {
      const expected = relaunchExpected(hint.phase, pinned!);
      const stored = BuildIdentitySchema.parse(
        await bounded(() =>
          reads.readRecord(path.join(directory, "build-identity.json"), false),
        ),
      );
      if (
        stored.buildId !== build.buildId ||
        canonicalBuildIdentityPayload(stored) !==
          canonicalBuildIdentityPayload(build) ||
        !sameBuild(
          AcceptedBuild.parse(
            await bounded(() => reads.readBuild(directory, slot, remaining())),
          ),
          expected,
        )
      )
        throw new Error("UPDATE_RELAUNCH_PHYSICAL_PAIR_CHANGED");
    };
    for (;;) {
      const result = await correlate();
      if (result.helper === "live") {
        if (!wait) throw new Error("UPDATE_RELAUNCH_COMPLETION_UNCONFIRMED");
        await awaitHelper();
        continue;
      }
      // Never replay an uncertain open. Once the helper has ended, the same
      // content decision admits both interrupted and already settled journals.
      await physical();
      const expected = relaunchExpected(hint.phase, pinned!);
      const installed = AcceptedBuild.parse(
        await bounded(() => reads.readBuild(directory, slot, remaining())),
      );
      const decision = installedUpdateStartupDecision({
        phase: result.journal?.phase ?? null,
        helper: startupHelperState(result.helper),
        installed,
        running: build,
        operation: pinned!,
      });
      if (!decision.mayStart || !sameBuild(installed, expected))
        throw new Error("UPDATE_RELAUNCH_PHYSICAL_PAIR_CHANGED");
      const final = await correlate();
      if (
        final.helper === "live" ||
        final.journal?.phase !== result.journal?.phase
      )
        throw new Error("UPDATE_RELAUNCH_COMPLETION_UNCONFIRMED");
      return;
    }
  };
  await observe(true);
  // The caller invokes this under its existing lease, before the run marker.
  if (slot === "/Applications/Farol.app") {
    if (!pinned || !options.copyApp || !options.physicalFiles)
      throw new Error("UPDATE_EXECUTION_RESOURCES_UNCONFIRMED");
    const operation = pinned;
    const expected = relaunchExpected(hint.phase, operation);
    execution ??= captureInstalledExecutionSnapshot({
      sourceApp: actualApp,
      sourceExecutable: process.execPath,
      privateParent: root,
      expectedDigest: expected.digest,
      copyApp: options.copyApp,
      physicalFiles: options.physicalFiles,
    });
    const captured = await execution;
    if (captured.digest !== expected.digest)
      throw new Error("UPDATE_EXECUTION_RESOURCES_UNCONFIRMED");
    const resourcesOrigin: InstalledUpdateResourcesOrigin = Object.freeze({
      ...(privateLaunch
        ? {
            kind: "private-launch" as const,
            operationId: operation.operationId,
          }
        : { kind: "shared-slot" as const }),
      slot: "/Applications/Farol.app",
      app: actualApp,
      execution: captured,
      recheckUpdateSource: () => recheckSharedUpdateSource(options, expected),
      recheck: async () => {
        // The Ready receipt is consumed by initialization. Executable authority
        // subsequently binds the immutable original operation and private bytes,
        // not that mutable receipt or another public-slot pathname.
        await readOperationBinding(root, operation, "shared", reads.readRecord);
        await captured.recheck();
      },
    });
    return Object.freeze({ recheck: () => observe(false), resourcesOrigin });
  }
  return Object.freeze({ recheck: () => observe(false) });
}

export type InstalledUpdateAdmission = Admission;

/** What the desktop asks of an updater, whoever decides for it. */
export interface UpdateOwner {
  snapshot(): InstalledUpdateView;
  ownerHandoffSafe(): boolean;
  installOnQuitPreference(): InstallOnQuitPreference;
  normalQuitUpdateState(): NormalQuitUpdateState;
  automaticUpdatePreference(): AutomaticUpdatePreference;
  setInstallOnQuitPreference(
    enabled: boolean,
  ): Promise<InstallOnQuitPreferenceResult>;
  setAutomaticUpdatePreference(
    enabled: boolean,
  ): Promise<AutomaticUpdatePreferenceResult>;
  applyOnNormalQuit(
    request: NormalQuitUpdateRequest,
  ): Promise<NormalQuitUpdateReceipt>;
  acknowledgeNotice(key: string): Promise<void>;
  initialize(): Promise<void>;
  scheduledCheck(): Promise<void>;
  manualCheck(): Promise<void>;
  check(manual?: boolean): Promise<void>;
  download(): Promise<void>;
  skip(): Promise<void>;
  later(): Promise<void>;
  restartConfirmed(version: string): Promise<void>;
  restart(confirmation?: ConfirmedUpdateRestart): Promise<void>;
  close(): Promise<void>;
}

/** A started Go core's updater methods. */
export type UpdateCore = Pick<Client, "request">;

// Where no core started nobody decides: the driver finds its channel lost
// before anything was asked, and says that updates need the engine.
const absentCore: UpdateCore = {
  request: () =>
    Promise.reject(new BridgeError("unavailable", "backend_unavailable")),
};

// How long the engine may take from the dispatch to the helper's answer.
const LAUNCH_MS = 180_000;

export type InstalledUpdateRuntimeOptions = Readonly<{
  /** Explicit test presentation from trusted process argv only. */
  relaunchPresentation?: "sidecar-only";
  operations?: OperationsRecorder;
  directory: string;
  userData: string;
  build: BuildIdentity;
  // Independent builder declaration from the trusted host. Absent only for a
  // legacy build, which no longer updates: the Go release helpers are the only
  // update path and a selected Go failure never falls back to Python.
  goCoreArtifact?: unknown;
  // Electron must copy physical ASAR files, not its virtual archive filesystem.
  copyApp(source: string, destination: string): Promise<void>;
  physicalFiles?: typeof fs;
  // Only the host's fully correlated private relaunch can supply this origin.
  resourcesOrigin?: InstalledUpdateResourcesOrigin;
  // The Codex configuration this build uses. Saved configuration can name an
  // app image, so without it no image is removed.
  codexConfig?: string;
  // Evaluate this existing durable report while admission is held, before
  // stopping clients. The runtime also rechecks it after the drain.
  acquireAdmission(
    desktopWorkSettled: () => Promise<boolean>,
    quit?: NormalQuitApplyContext,
    confirmation?: ConfirmedUpdateRestart,
  ): Promise<InstalledUpdateAdmission>;
  // Bound to the current normal-Quit hook lifetime, never wire/request data.
  // The host closes this fence before destructive collection or hook settlement.
  canStartNormalQuitEffect?(): boolean;
  quit(): void;
  publish(view: InstalledUpdateView): void;
  // Present where the Go core of this run started.
  updateCore?: UpdateCore;
}>;

/**
 * One notice persistence lane for the release owner: operations run one at a
 * time, each bounded by `timeoutMs`. A stalled or failed operation fences the
 * lane with an unknown outcome: it rejects that call, every later call returns
 * its `blocked` value without executing, and the queue keeps settling. The
 * stalled operation itself is abandoned, never cancelled or replayed.
 */
export type NoticeLane = Readonly<{
  serialize<T>(run: () => Promise<T>, blocked: T): Promise<T>;
  readonly outcomeUnknown: boolean;
}>;

export function createNoticeLane(timeoutMs: number): NoticeLane {
  let queue: Promise<void> = Promise.resolve();
  let unknown = false;
  return {
    get outcomeUnknown() {
      return unknown;
    },
    serialize<T>(run: () => Promise<T>, blocked: T): Promise<T> {
      const result = queue.then(async () => {
        if (unknown) return blocked;
        let timer: ReturnType<typeof setTimeout> | undefined;
        try {
          return await Promise.race([
            run(),
            new Promise<never>((_, reject) => {
              timer = setTimeout(() => {
                unknown = true;
                reject(new UpdateNoticeTimeoutError());
              }, timeoutMs);
            }),
          ]);
        } catch (error) {
          unknown = true;
          throw error;
        } finally {
          if (timer !== undefined) clearTimeout(timer);
        }
      });
      queue = result.then(
        () => undefined,
        () => undefined,
      );
      return result;
    },
  };
}

/**
 * Returns the single release owner, whose rules are Go's: with no started core
 * it asks and performs nothing. After initialize(), composition uses
 * scheduledCheck() for startup/periodic checks and check(true) for explicit
 * checks. Only explicit download-and-install consent permits scheduled idle
 * installation; legacy automatic-download consent never does. close() drains
 * any download/retention already dispatched by that owner.
 */
export async function createInstalledUpdateRuntime(
  options: InstalledUpdateRuntimeOptions,
): Promise<UpdateDriver | null> {
  const core = options.updateCore ?? absentCore;
  return composeInstalledUpdates(
    options,
    (ports, delivery) =>
      new UpdateDriver(core, ports, (next) => delivery.over(next)),
    core,
  );
}

/**
 * The effects of an update over this installation, given to whoever decides:
 * in the app that is Go's driver. What brings an update in is asked of the core.
 */
export async function composeInstalledUpdates<Owner extends UpdateOwner>(
  options: InstalledUpdateRuntimeOptions,
  decide: (ports: InstalledUpdaterPorts, delivery: UpdateDelivery) => Owner,
  core: UpdateCore,
): Promise<Owner | null> {
  if (updateIneligible(options.build)) return null;
  let slot: string;
  try {
    slot =
      options.resourcesOrigin?.slot ?? installedFarolSlot(options.directory);
  } catch {
    return null;
  }
  const actualApp = path.resolve(options.directory, "../../..");
  const origin = options.resourcesOrigin;
  if (origin) {
    if (
      resourcesOriginRefused({
        origin,
        actualApp,
        userData: options.userData,
      })
    )
      return null;
    await origin.recheck();
  }
  // Ordinary checkouts cannot mutate the slot.
  if (
    actualApp !== (origin?.app ?? slot) ||
    (await fs.realpath(actualApp)) !== (origin?.app ?? slot) ||
    options.userData !==
      path.join(
        os.userInfo().homedir,
        "Library/Application Support/io.github.legrch.farol",
      )
  )
    return null;
  const root = path.join(options.userData, "installed-updates");
  const installLocation: InstalledAppLocation =
    slot === "/Applications/Farol.app" ? "shared" : "legacy";
  const verifyBinding = (op: z.infer<typeof Operation>) =>
    readOperationBinding(root, op, installLocation);
  await privateDirectory(root);
  let execution: Promise<InstalledExecutionSnapshot> | undefined;
  const captureExecution = async (
    expected: z.infer<typeof AcceptedBuild>,
    beforeEffect: () => void,
  ) => {
    if (installLocation !== "shared") return;
    if (
      expected.buildId !== options.build.buildId ||
      expected.version !== options.build.version ||
      !options.physicalFiles
    )
      throw new Error("UPDATE_EXECUTION_RESOURCES_UNCONFIRMED");
    beforeEffect();
    // A rejected/unknown capture remains rejected. Never fall back to the slot.
    if (origin) {
      await origin.recheck();
      await origin.recheckUpdateSource();
      beforeEffect();
    }
    execution ??= origin
      ? Promise.resolve(origin.execution)
      : captureInstalledExecutionSnapshot({
          sourceApp: actualApp,
          sourceExecutable: process.execPath,
          privateParent: root,
          expectedDigest: expected.digest,
          copyApp: options.copyApp,
          physicalFiles: options.physicalFiles,
        });
    const captured = await execution;
    if (captured.digest !== expected.digest)
      throw new Error("UPDATE_EXECUTION_RESOURCES_UNCONFIRMED");
    beforeEffect();
  };
  const requireExecution = async () => {
    if (installLocation !== "shared") return undefined;
    if (!execution) await readAcceptedSource();
    if (!execution) throw new Error("UPDATE_EXECUTION_RESOURCES_UNCONFIRMED");
    return execution;
  };
  let bindingExecution: Promise<InstalledExecutionSnapshot> | undefined;
  const captureHelperImage = async (
    expected: z.infer<typeof AcceptedBuild>,
    beforeEffect: () => void,
  ) => {
    beforeEffect();
    let captured = await requireExecution();
    if (!captured) {
      if (!options.physicalFiles)
        throw new Error("UPDATE_EXECUTION_RESOURCES_UNCONFIRMED");
      // Legacy owned slots also need an immutable image for this Go capability.
      // Reuse the existing image custody owner; never execute a mutable slot.
      bindingExecution ??= captureInstalledExecutionSnapshot({
        sourceApp: actualApp,
        sourceExecutable: process.execPath,
        privateParent: root,
        expectedDigest: expected.digest,
        copyApp: options.copyApp,
        physicalFiles: options.physicalFiles,
      });
      captured = await bindingExecution;
    }
    if (captured.digest !== expected.digest)
      throw new Error("UPDATE_EXECUTION_RESOURCES_UNCONFIRMED");
    beforeEffect();
    return captured;
  };
  // The desktop itself reads only the published documents of the running release.
  const transport = createGithubUpdateTransport();
  // Where Go finds the tools that judge a package: in the image that was captured
  // of the running application, which it measures again itself.
  const deliveryImage = async (): Promise<ReleaseDeliveryImage> => {
    const captured = await requireExecution();
    await captured?.recheck();
    const directory = captured?.directory ?? options.directory;
    return {
      extractor: path.join(directory, "update-archive.py"),
      verifier: path.join(directory, "update-package.mjs"),
      node: captured?.executable ?? process.execPath,
      slot,
      ...(captured ? { app: captured.app, digest: captured.digest } : {}),
    };
  };
  const delivery = new UpdateDelivery(core, root, deliveryImage);
  let downloadId: string | undefined;
  const downloadDirectory = (id: string) => path.join(root, `download-${id}`);
  const selectDownload = async (id?: string) => {
    const directory = id === undefined ? root : downloadDirectory(id);
    await canonicalOwnedDirectory(directory, true);
    downloadId = id;
  };
  // The check of a kept archive after its download.
  const verifyKept = async (
    handle: string,
    manifest: RetainedReleaseManifest,
  ) => {
    // Go may already own the extraction when the reply is lost. A manual
    // Restart must fence the admission just as Quit does in that case.
    const opened = await delivery
      .verify({ handle, downloadId, manifest })
      .catch(() => null);
    if (!opened)
      return { ok: false as const, matches: false, certainty: "unknown" };
    return opened.ok
      ? { ok: true as const, matches: true }
      : {
          ok: false as const,
          matches: false,
          certainty: opened.unknown ? "unknown" : "known",
          ...(opened.reason ? { reason: opened.reason } : {}),
        };
  };
  const preferencesFile = path.join(root, "preferences.json");
  const automaticPreferenceFile = path.join(
    root,
    "automatic-update-preference.json",
  );
  const automaticUnconfirmedFile = path.join(
    root,
    "automatic-update-unconfirmed.json",
  );
  const quitPreferenceFile = path.join(root, "install-on-quit-preference.json");
  const quitUnconfirmedFile = path.join(
    root,
    "install-on-quit-unconfirmed.json",
  );
  const noticesFile = path.join(root, "notice-preferences.json");
  const preferenceReaders = createPreferences({
    files: {
      preferences: preferencesFile,
      notices: noticesFile,
      automatic: automaticPreferenceFile,
      automaticUnconfirmed: automaticUnconfirmedFile,
      quit: quitPreferenceFile,
      quitUnconfirmed: quitUnconfirmedFile,
    },
    readRecord: (file) => readRecord(file),
    probe: (file) => fs.lstat(file),
    ensureRoot: () => canonicalOwnedDirectory(root, true),
  });
  const readPreferences = preferenceReaders.readPreferences;
  const readAutomaticPreference = preferenceReaders.readAutomatic;
  const readQuitPreference = preferenceReaders.readQuit;
  const readNoticePreferences = preferenceReaders.readNotices;
  // One notice persistence lane inside the existing release owner. It serializes
  // this sibling record only; update staging/handoff authority stays independent.
  const noticeLane = createNoticeLane(UPDATE_NOTICE_TIMEOUT_MS);
  const serializeNotice = noticeLane.serialize;
  // What Go found; it keeps the addresses of its files itself.
  let candidate: Readonly<{
    manifest: ReleaseManifest;
    notes?: string;
  }> | null = null;
  let verified: Readonly<{ handle: string }> | null = null;
  let stagingUncertain = false;
  let retained: z.infer<typeof Retained> | null = null;
  // The gate owns the kernel lease. close() only drains updater work; process
  // exit releases this final fence.
  const admissions = createAdmissionGate<
    NormalQuitApplyContext,
    ConfirmedUpdateRestart
  >({
    acquire: (...args) => options.acquireAdmission(...args),
    drained: (beforeEffect) => drained(beforeEffect),
  });
  const readyFile = path.join(root, "ready.json");
  const cleanupFile = path.join(root, "package-cleanup-pending.json");
  const receiptFile = path.join(root, "last-update.json");
  const adoptedFile = path.join(root, ADOPTED_BASELINE_FILE);
  const restoreFile = path.join(root, "restore-pending.json");
  let declinedBuildId: string | null = null;
  // The digest of the ready record that this start admitted, or Go wrote since. Any
  // other content is somebody else's, and a restart does not write over it.
  let readyDigest: string | null = null;
  const readyUnchanged = async (): Promise<boolean> => {
    let digest: string | null = null;
    await readRecord(readyFile, true, (value) => {
      digest = value;
    }).catch(() => undefined);
    return digest !== null && digest === readyDigest;
  };

  const runTrusted = async (
    entry: string,
    args: string[],
    beforeEffect: () => void = () => undefined,
  ) => {
    beforeEffect();
    const captured = await requireExecution();
    beforeEffect();
    const value = await runInstalledTrusted(
      options.directory,
      entry,
      args,
      180000,
      captured,
      beforeEffect,
    );
    beforeEffect();
    return value;
  };
  const readBuild = async (
    file: string,
    beforeEffect: () => void = () => undefined,
  ) =>
    AcceptedBuild.parse(
      await runTrusted("update-slot.mjs", [file], beforeEffect),
    );
  const known = (code: string, retryAt?: number) => ({
    ok: false as const,
    code,
    ...(retryAt === undefined ? {} : { retryAt }),
  });
  // First-launch adoption may read a valid record in either slot. Writing at the
  // first update check is allowed only in the user slot: the shared slot adopts
  // once, at startup, before its immutable backend resources are captured, and
  // never from here.
  const adoptionWriteAppliesAtDiscovery = installLocation !== "shared";
  // Digest of the adopted record last found to describe another published
  // build. Only an unchanged record with this digest may be replaced.
  let supersededDigest: string | null = null;
  const readAdoptedExpectation = async (): Promise<
    z.infer<typeof AcceptedBuild>
  > => {
    const state = await readAdoptedRecord({
      file: adoptedFile,
      slot,
      userData: options.userData,
      build: options.build,
      read: readRecord,
      absent: recordAbsent,
    });
    if (state.kind === "absent")
      throw new Error("UPDATE_BASELINE_ADOPTION_REQUIRED");
    if (state.kind === "superseded") {
      supersededDigest = state.digest;
      throw new Error("UPDATE_BASELINE_ADOPTION_SUPERSEDED");
    }
    return { ...state.expected };
  };
  const readAcceptedSource = async (
    beforeEffect: () => void = () => undefined,
  ) => {
    await canonicalOwnedDirectory(path.dirname(slot), false);
    await confirmPublisher({
      root,
      slot,
      userData: options.userData,
      read: readRecord,
      absent: recordAbsent,
    });
    const repairRaw = await readRecord(slot + ".repair.json");
    const repair =
      repairRaw === null ? null : ClosedRepairReceipt.parse(repairRaw);
    const journalRaw = await readRecord(
      path.join(path.dirname(slot), ".farol-closed-repair.json"),
    );
    const journal = ClosedRepairJournal.safeParse(journalRaw);
    // The journal precedes receipt publication. Even a still-valid ordinary
    // baseline cannot admit updates while this repair outcome is unresolved.
    if (
      repairUnresolved({
        receiptRaw: repairRaw,
        journalRaw,
        repair,
        journal,
      })
    )
      throw new Error("UPDATE_REPAIR_RECOVERY_REQUIRED");
    let expected: z.infer<typeof AcceptedBuild>;
    const saved = await readRecord(receiptFile);
    if (saved !== null) {
      const receipt = SavedReceipt.parse(saved);
      const op = receipt.operation;
      const parsed = parseRetainedGithubReleaseManifest(receipt);
      if (!op || !parsed.ok || receiptTargetMismatch(op, parsed.value))
        throw new Error("UPDATE_ACCEPTED_SOURCE_UNCONFIRMED");
      await verifyBinding(op);
      const manualReplacement = manualReplacementApplies({
        installLocation,
        settled: settledBuild(receipt.phase, op),
        receiptRunningBuildId: receipt.runningBuildId,
        running: options.build,
        target: op.target,
        compareVersions: compareReleaseVersions,
      });
      if (manualReplacement) {
        const oldJournal = await readOperationJournal(
          root,
          op,
          installLocation,
        );
        const oldHelper = await observeInstalledHelper(receipt.helper);
        if (
          oldJournal.phase !== receipt.phase ||
          startupHelperState(oldHelper) !== "exited" ||
          !(await recordAbsent(restoreFile))
        )
          throw new Error("UPDATE_ACCEPTED_SOURCE_UNCONFIRMED");
        expected = await readAdoptedExpectation();
      } else {
        const phaseBuild = buildForPhase(receipt.phase, op);
        if (phaseBuild === null)
          throw new Error("UPDATE_ACCEPTED_SOURCE_UNCONFIRMED");
        expected = phaseBuild;
      }
      if (!manualReplacement && receipt.runningBuildId !== expected.buildId)
        throw new Error("UPDATE_ACCEPTED_SOURCE_UNCONFIRMED");
    } else {
      // The first installed generation is anchored by the normal installer's
      // private receipt. Never adopt a freshly measured tree as accepted bytes.
      if (repair) {
        if (!journal.success)
          throw new Error("UPDATE_REPAIR_RECOVERY_REQUIRED");
        const previous = repairPrevious(slot, repair.operationId);
        if (
          repairIdentityMismatch({
            repair,
            slot,
            userData: options.userData,
            previous,
          })
        )
          throw new Error("UPDATE_REPAIR_IDENTITY_UNCONFIRMED");
        await canonicalOwnedDirectory(path.dirname(previous), true);
        const checkRepairPair = async () => {
          await repairDirectoryIdentity(
            slot,
            repair.phase === "installed"
              ? journal.data.targetInode
              : journal.data.sourceInode,
            false,
          );
          await repairDirectoryIdentity(
            previous,
            repair.phase === "installed"
              ? journal.data.sourceInode
              : journal.data.targetInode,
            false,
          );
          if (repair.quarantined !== (journal.data.updatesInode !== null))
            throw new Error("UPDATE_REPAIR_QUARANTINE_CHANGED");
          if (journal.data.updatesInode !== null) {
            await repairDirectoryIdentity(
              repair.quarantine,
              journal.data.updatesInode,
              true,
            );
          } else {
            let absent = false;
            try {
              await fs.lstat(repair.quarantine);
            } catch (error) {
              absent = (error as NodeJS.ErrnoException).code === "ENOENT";
            }
            if (!absent) throw new Error("UPDATE_REPAIR_QUARANTINE_CHANGED");
          }
        };
        await checkRepairPair();
        // Select the current accepted image before invoking even a companion
        // measurement helper from the shared application slot.
        await captureExecution(
          repair.phase === "installed" ? repair.target : repair.source,
          beforeEffect,
        );
        const companion = await readBuild(previous, beforeEffect);
        if (
          !sameBuild(
            companion,
            repair.phase === "installed" ? repair.source : repair.target,
          )
        )
          throw new Error("UPDATE_REPAIR_PREDECESSOR_CHANGED");
        if (repair.phase === "installed") {
          if (repairInstalledMismatch(repair, options.build))
            throw new Error("UPDATE_REPAIR_IDENTITY_UNCONFIRMED");
          const measured = await readBuild(slot, beforeEffect);
          if (!sameBuild(measured, repair.target))
            throw new Error("UPDATE_ACCEPTED_SOURCE_CHANGED");
          await checkRepairPair();
          return measured;
        }
        // A cold rollback still needs the predecessor's genuine initial install anchor.
        if (repairRollbackMismatch(repair, options.build))
          throw new Error("UPDATE_REPAIR_IDENTITY_UNCONFIRMED");
      }
      const file = slot + ".receipt.json";
      const receiptRaw = await readRecord(file);
      if (
        receiptRaw === null &&
        !repair &&
        // Every other piece of baseline evidence must be truly absent. A file
        // that exists with JSON null keeps main's behaviour and never adopts.
        (
          await Promise.all(
            [
              receiptFile,
              file,
              slot + ".repair.json",
              path.join(path.dirname(slot), ".farol-closed-repair.json"),
            ].map(recordAbsent),
          )
        ).every(Boolean)
      ) {
        // No owner-tool receipt: only a previously adopted baseline can anchor
        // this copy. Its absence is the one condition that permits adoption.
        expected = await readAdoptedExpectation();
      } else {
        const receipt = PromotionReceipt.parse(receiptRaw);
        if (
          promotionUnconfirmed({
            receipt,
            slot,
            file,
            userData: options.userData,
            running: options.build,
          })
        )
          throw new Error("UPDATE_ACCEPTED_SOURCE_UNCONFIRMED");
        expected = {
          digest: receipt.verifiedDestinationSha256,
          version: receipt.version,
          buildId: options.build.buildId,
        };
      }
    }
    if (!runsAsBuild(expected, options.build))
      throw new Error("UPDATE_ACCEPTED_SOURCE_UNCONFIRMED");
    await captureExecution(expected, beforeEffect);
    const measured = await readBuild(slot, beforeEffect);
    if (!sameBuild(measured, expected))
      throw new Error("UPDATE_ACCEPTED_SOURCE_CHANGED");
    return measured;
  };
  // First-launch adoption from discovery, for the user slot only. It runs when
  // neither an owner-tool receipt nor an update receipt anchors this copy, and
  // it never overwrites a record. A failure writes nothing.
  const adoptBaseline = async (
    replacing: string | null,
  ): Promise<
    | Readonly<{ ok: true }>
    | Readonly<{ ok: false; code: string; retryAt?: number }>
  > => {
    if (
      !adoptionWriteAppliesAtDiscovery ||
      !adoptionBuildEligible(options.build)
    )
      return known("UPDATE_ADOPTION_BUILD_INELIGIBLE");
    const resolved = await resolveAdoptionManifest({
      build: options.build,
      fetchJson: (url, maximum) => transport.fetchJson(url, maximum),
    });
    if (!resolved.ok) return known(resolved.code, resolved.retryAt);
    const manifest = resolved.value;
    let measured: z.infer<typeof AcceptedBuild>;
    try {
      measured = await readBuild(slot);
    } catch {
      return known("UPDATE_ADOPTION_TREE_UNREADABLE");
    }
    if (
      measured.digest !== manifest.artifactSha256 ||
      !sameBuild(measured, manifestTarget(manifest))
    )
      return known("UPDATE_ADOPTION_TREE_MISMATCH");
    try {
      // A skipped replacement means another writer owns the file now: leave it
      // and let the caller validate it.
      await publishAdoptedRecord({
        file: adoptedFile,
        record: adoptedRecordFor({
          slot,
          userData: options.userData,
          manifest,
        }),
        replacing,
        read: readRecord,
        write: (file, value) => writeRecord(file, value),
      });
    } catch {
      return known("UPDATE_ADOPTION_RECORD_UNWRITTEN");
    }
    return { ok: true };
  };
  const drained = async (beforeEffect: () => void = () => undefined) => {
    const report = DrainReport.parse(
      await runTrusted(
        "update-obligations.mjs",
        [options.userData, String(process.pid)],
        beforeEffect,
      ),
    );
    return report.drained;
  };
  const discardVerifiedStage = async (
    handle: string,
    beforeEffect: () => void = () => undefined,
  ) => {
    verified = null;
    try {
      beforeEffect();
      const discarded = await delivery.discard(handle);
      if (!discarded.ok) throw new Error(discarded.code);
      beforeEffect();
      return true;
    } catch {
      stagingUncertain = true;
      beforeEffect();
      await writeRecord(cleanupFile, cleanupMarkerFor(handle));
      return false;
    }
  };
  // Go reads the records and ends what an earlier process left. It asks for the
  // accepted source only when its answer depends on it.
  const settle: InstalledUpdaterPorts["recover"] = async () => {
    const running = {
      slot,
      version: options.build.version,
      buildVersion: options.build.buildVersion!,
      buildId: options.build.buildId,
      sourceCommit: options.build.sourceCommit,
      sourceTreeDigest: options.build.sourceTreeDigest,
      channel: releaseChannel(options.build.updateChannel),
    };
    let settled = await delivery.settle(running);
    if (settled.ok && settled.value.outcome === "source") {
      const digest = await readAcceptedSource().then(
        (accepted) => accepted.digest,
        () => undefined,
      );
      const image = await deliveryImage().catch(() => undefined);
      settled = await delivery.settle({
        ...running,
        source: { ...(digest ? { digest } : {}), ...(image ? { image } : {}) },
      });
    }
    if (!settled.ok) return known(settled.code);
    const { outcome, phase, blockedBy, record } = settled.value;
    // It has been told all there is, and is not asked a third time.
    if (outcome === "source") return known("UPDATE_RECOVERY_UNAVAILABLE");
    declinedBuildId = settled.value.declinedBuildId ?? null;
    if (outcome === "interrupted" || phase === "rolled_back")
      return {
        ok: false,
        code:
          outcome === "interrupted"
            ? "UPDATE_DOWNLOAD_INTERRUPTED"
            : "UPDATE_ROLLED_BACK",
        recoveryRequired: false,
      };
    if (outcome !== "ready") return { ok: true, update: null };
    // The restart begins from what Go has just admitted, not from another reading.
    const { handle, manifest, notes, downloadId: id } = settled.value;
    const admitted = Retained.safeParse({
      schema: "farol.ready-update/1",
      handle,
      manifest,
      ...(notes === undefined ? {} : { notes }),
      operation: null,
      ...(id === undefined ? {} : { downloadId: id }),
    });
    if (!admitted.success || record === undefined)
      return known("UPDATE_RETAINED_MANIFEST_INVALID");
    const kept = admitted.data;
    const parsed = parseRetainedGithubReleaseManifest(kept);
    if (!parsed.ok) return known("UPDATE_RETAINED_MANIFEST_INVALID");
    await selectDownload(kept.downloadId);
    retained = kept;
    readyDigest = record;
    return {
      ok: true,
      update: {
        handle: kept.handle,
        manifest: parsed.value,
        ...(kept.notes ? { notes: kept.notes } : {}),
      },
      ...(blockedBy ? { blockedBy } : {}),
    };
  };

  // Once a start has settled, the images of every earlier version go, behind
  // the window. Go decides and removes, one image a call. An update ends the call
  // under way, waits for its end, and none begins after it. A private launch runs
  // from an operation directory itself and removes nothing.
  let imagesAsked = false;
  let imagesFenced = false;
  // Until a call has answered, what it began may still be removing.
  let imagesUnanswered = false;
  const releaseImages = async (codexConfig: string) => {
    let digest: string | undefined;
    for (let more = true; more && !imagesFenced;) {
      imagesUnanswered = true;
      const swept = await delivery.sweep({
        codexConfig,
        buildId: options.build.buildId,
        ...(digest === undefined ? {} : { digest }),
      });
      imagesUnanswered = false;
      if (imagesFenced) return;
      if (!swept.ok) throw new Error(swept.code);
      const { kept } = swept.value;
      if (kept.length) console.warn(`App images kept: ${kept.join("; ")}`);
      more = swept.value.more;
      if (!swept.value.digest || !more) continue;
      const accepted = await readAcceptedSource();
      if (!runsAsBuild(accepted, options.build))
        throw new Error("the running build is not the accepted one");
      digest = accepted.digest;
    }
  };
  const recoverAndRelease: InstalledUpdaterPorts["recover"] = async () => {
    const recovered = await settle();
    if (
      (recovered.ok || recovered.recoveryRequired === false) &&
      !imagesAsked &&
      origin?.kind !== "private-launch" &&
      options.codexConfig !== undefined
    ) {
      imagesAsked = true;
      // Nothing waits for it, and a failure is left for the next start.
      void releaseImages(options.codexConfig).catch((error: unknown) =>
        console.warn(`App images kept: ${String(error)}`),
      );
    }
    return recovered;
  };

  const updaterPorts: InstalledUpdaterPorts = {
    cancelPending: () => {
      transport.cancelPending();
      delivery.cancel();
    },
    now: Date.now,
    publish: options.publish,
    readAutomaticUpdatePreference: async () => {
      try {
        const preference = await readAutomaticPreference();
        return automaticChoiceView(preference, options.build.updateChannel);
      } catch {
        return {
          status: preferenceReaders.automaticUnknown() ? "unknown" : "blocked",
          enabled: false,
          code: preferenceReaders.automaticUnknown()
            ? "UPDATE_AUTOMATIC_PREFERENCE_OUTCOME_UNKNOWN"
            : "UPDATE_AUTOMATIC_PREFERENCE_UNREADABLE",
        };
      }
    },
    writeAutomaticUpdatePreference: async (enabled, scope) => {
      if (preferenceReaders.automaticUnknown())
        return {
          status: "unknown",
          code: "UPDATE_AUTOMATIC_PREFERENCE_OUTCOME_UNKNOWN",
        };
      const record = AutomaticUpdatePreferences.safeParse(
        automaticChoiceCandidate(enabled, scope),
      );
      if (!record.success)
        return {
          status: "refused",
          code: "UPDATE_AUTOMATIC_PREFERENCE_INVALID",
        };
      try {
        const prior = await readAutomaticPreference();
        if (automaticScopeRequired(options.build.updateChannel, prior, scope))
          return {
            status: "refused",
            code: "UPDATE_AUTOMATIC_PREFERENCE_SCOPE_REQUIRED",
          };
      } catch {
        return {
          status: "refused",
          code: "UPDATE_AUTOMATIC_PREFERENCE_UNREADABLE",
        };
      }
      if (scope === "download-and-install")
        try {
          await writeRecord(
            automaticUnconfirmedFile,
            automaticUnconfirmedRecord(enabled, scope),
          );
        } catch {
          return {
            status: "refused",
            code: "UPDATE_AUTOMATIC_PREFERENCE_FENCE_UNCONFIRMED",
          };
        }
      try {
        await writeRecord(automaticPreferenceFile, record.data);
        const observed = AutomaticUpdatePreferences.parse(
          await readRecord(automaticPreferenceFile),
        );
        if (JSON.stringify(observed) !== JSON.stringify(record.data))
          throw new Error("UPDATE_AUTOMATIC_PREFERENCE_CHANGED");
      } catch {
        preferenceReaders.markAutomaticUnknown();
        return {
          status: "unknown",
          code: "UPDATE_AUTOMATIC_PREFERENCE_OUTCOME_UNKNOWN",
        };
      }
      if (scope === "download-and-install")
        try {
          await fs.unlink(automaticUnconfirmedFile);
          const parent = await fs.open(
            root,
            constants.O_RDONLY | constants.O_DIRECTORY | constants.O_NOFOLLOW,
          );
          try {
            await parent.sync();
          } finally {
            await parent.close();
          }
        } catch {
          /* Exact durable preference ACK survives conservative fence cleanup. */
        }
      return AutomaticUpdatePreferenceResultSchema.parse(
        automaticConfirmation(enabled, scope),
      );
    },
    readInstallOnQuitPreference: async () => {
      try {
        return await readQuitPreference();
      } catch {
        return {
          status: "blocked",
          enabled: false,
          code: "UPDATE_QUIT_PREFERENCE_UNREADABLE",
        };
      }
    },
    writeInstallOnQuitPreference: async (enabled) => {
      const record = InstallOnQuitPreferences.safeParse(
        quitChoiceCandidate(enabled),
      );
      if (!record.success)
        return { status: "refused", code: "UPDATE_QUIT_PREFERENCE_INVALID" };
      try {
        const prior = await readQuitPreference();
        if (prior.status === "unknown")
          return { status: "unknown", code: prior.code };
      } catch {
        return {
          status: "refused",
          code: "UPDATE_QUIT_PREFERENCE_UNREADABLE",
        };
      }
      try {
        await writeRecord(quitUnconfirmedFile, quitUnconfirmedRecord(enabled));
      } catch {
        // The choice write has not been dispatched. An unconfirmed fence may
        // conservatively block reload, but cannot be mistaken for a new choice.
        return {
          status: "refused",
          code: "UPDATE_QUIT_PREFERENCE_FENCE_UNCONFIRMED",
        };
      }
      try {
        await writeRecord(quitPreferenceFile, record.data);
        const observed = InstallOnQuitPreferences.parse(
          await readRecord(quitPreferenceFile),
        );
        if (observed.enabled !== enabled)
          throw new Error("UPDATE_QUIT_PREFERENCE_CHANGED");
      } catch {
        preferenceReaders.markQuitUnknown();
        // Never clear the prewritten witness or retry an unacknowledged choice.
        return {
          status: "unknown",
          code: "UPDATE_QUIT_PREFERENCE_OUTCOME_UNKNOWN",
        };
      }
      // The choice already has a durable exact ACK. Fence housekeeping cannot
      // rewrite that original result as unknown. A remaining/reappearing fence
      // only makes the next owner conservative; lost unlink ACK cannot enable
      // an unacknowledged choice because the choice write is already confirmed.
      try {
        await fs.unlink(quitUnconfirmedFile);
        const parent = await fs.open(
          root,
          constants.O_RDONLY | constants.O_DIRECTORY | constants.O_NOFOLLOW,
        );
        try {
          await parent.sync();
        } finally {
          await parent.close();
        }
      } catch {
        /* Keep the known preference ACK; do not retry fence removal. */
      }
      return InstallOnQuitPreferenceResultSchema.parse(
        quitConfirmation(enabled),
      );
    },
    notice: (view, version, reusePreviousFailure) =>
      serializeNotice(
        async () => {
          const unresolved = noticeUnresolved(view);
          if (unresolved) return unresolved;
          let preferences: z.infer<typeof NoticePreferences>;
          try {
            preferences = await readNoticePreferences();
          } catch {
            return {
              key: "unconfirmed",
              seen: false,
              blockedBy: "UPDATE_PREFERENCES_UNREADABLE",
            };
          }
          const decision = noticeDecision({
            view,
            version,
            reusePreviousFailure,
            preferences,
          });
          if (decision.kind === "known") return decision.outcome;
          if (decision.kind === "not-available" || view.phase !== "failed")
            throw new Error("UPDATE_NOTICE_NOT_AVAILABLE");
          const failureNotice = newFailureNotice(
            version,
            view.code,
            `failure:${randomBytes(12).toString("hex")}`,
          );
          await writeRecord(noticesFile, { ...preferences, failureNotice });
          return { key: failureNotice.key, seen: false, blockedBy: null };
        },
        {
          key: "unconfirmed",
          seen: false,
          blockedBy: "UPDATE_NOTICE_OUTCOME_UNKNOWN",
        },
      ),
    noticeFailureResolved: () =>
      serializeNotice(async () => {
        let preferences: z.infer<typeof NoticePreferences>;
        try {
          preferences = await readNoticePreferences();
        } catch {
          return known("UPDATE_PREFERENCES_UNREADABLE");
        }
        if (preferences.failureNotice)
          await writeRecord(noticesFile, {
            ...preferences,
            failureNotice: null,
          });
        return { ok: true as const };
      }, known("UPDATE_NOTICE_OUTCOME_UNKNOWN")),
    noticeSeen: (key) =>
      serializeNotice(async () => {
        let preferences: z.infer<typeof NoticePreferences>;
        try {
          preferences = await readNoticePreferences();
        } catch {
          return known("UPDATE_PREFERENCES_UNREADABLE");
        }
        const seen = noticeSeenRecord(preferences, key);
        if (seen === null) return known("UPDATE_NOTICE_CHANGED");
        await writeRecord(noticesFile, seen);
        return { ok: true as const };
      }, known("UPDATE_NOTICE_OUTCOME_UNKNOWN")),
    recover: recoverAndRelease,
    discover: async () => {
      let current: z.infer<typeof AcceptedBuild>;
      try {
        // update-slot measures CFBundleVersion and binds it to this identity.
        // Do not query GitHub using an unconfirmed installed baseline.
        current = await readAcceptedSource();
      } catch (error) {
        const superseded =
          error instanceof Error &&
          error.message === "UPDATE_BASELINE_ADOPTION_SUPERSEDED";
        if (
          !adoptionWriteAppliesAtDiscovery ||
          !(error instanceof Error) ||
          (error.message !== "UPDATE_BASELINE_ADOPTION_REQUIRED" && !superseded)
        )
          return known("UPDATE_SOURCE_IDENTITY_UNCONFIRMED");
        const adopted = await adoptBaseline(
          superseded ? supersededDigest : null,
        );
        if (!adopted.ok) return known(adopted.code, adopted.retryAt);
        try {
          current = await readAcceptedSource();
        } catch {
          return known("UPDATE_SOURCE_IDENTITY_UNCONFIRMED");
        }
      }
      if (!runsAsBuild(current, options.build))
        return known("UPDATE_SOURCE_IDENTITY_MISMATCH");
      const installed = {
        version: options.build.version,
        buildVersion: options.build.buildVersion!,
      };
      const channel = releaseChannel(options.build.updateChannel);
      const found = await delivery.find(installed, channel);
      if (!found.ok) return known(found.code, found.retryAt);
      // Go admitted every field of the manifest, and the wire is its own.
      candidate = found.value && {
        ...found.value,
        manifest: found.value.manifest as unknown as ReleaseManifest,
      };
      return discoveryFindings(
        candidate,
        declinedBuildId,
        await readPreferences().catch(() => null),
      );
    },
    download: async (buildId, onProgress) => {
      if (!candidate) return known("UPDATE_CANDIDATE_MISSING");
      const selected = candidate;
      if (selected.manifest.buildId !== buildId)
        return known("UPDATE_CANDIDATE_CHANGED");
      const { archiveSize: totalBytes } = selected.manifest;
      const got = await delivery.download(buildId, (progress) =>
        onProgress?.(
          progress.stage === "verifying"
            ? progress
            : { ...progress, totalBytes },
        ),
      );
      if (!got.ok)
        return got.unknown ? stagingUnknown() : known(got.code, got.retryAt);
      downloadId = got.value.downloadId;
      return {
        ok: true as const,
        update: {
          handle: got.value.handle,
          manifest: selected.manifest,
          ...(selected.notes ? { notes: selected.notes } : {}),
        },
      };
    },
    skip: async (buildId) => {
      if (!candidate || candidate.manifest.buildId !== buildId)
        return known("UPDATE_CANDIDATE_CHANGED");
      try {
        await readPreferences();
      } catch {
        return preferencesUnreadable();
      }
      await writeRecord(
        preferencesFile,
        skippedPreferences(candidate.manifest.version, buildId),
      );
      candidate = null;
      return { ok: true as const };
    },
    defer: async (buildId) => {
      if (!candidate || candidate.manifest.buildId !== buildId)
        return known("UPDATE_CANDIDATE_CHANGED");
      let preferences: z.infer<typeof UpdatePreferences>;
      try {
        preferences = await readPreferences();
      } catch {
        return preferencesUnreadable();
      }
      await writeRecord(
        preferencesFile,
        deferredPreferences(preferences, candidate.manifest.version),
      );
      return { ok: true as const };
    },
    retain: async (update: ReadyUpdate) => {
      // Later retains the archive, not an extra expanded application. Restart
      // re-verifies the same archive before copying it to the helper's stage.
      retained = {
        schema: "farol.ready-update/1",
        ...update,
        operation: null,
        ...(downloadId === undefined ? {} : { downloadId }),
      };
      const offered = await delivery.retain(update.handle);
      if (offered.ok) {
        readyDigest = offered.value.record;
        return undefined;
      }
      if (offered.code === "UPDATE_READY_COMMIT_UNKNOWN")
        return {
          ok: false as const,
          code: offered.code,
          recoveryRequired: true,
        };
      if (offered.unknown) throw new Error(offered.code);
      retained = null;
      return known(offered.code);
    },
    restart: (update, confirmation) => apply(update, undefined, confirmation),
    canInstallOnNormalQuit: () => origin?.kind !== "private-launch",
    applyOnQuit: (update, context) => apply(update, context),
  };
  const controller = decide(
    recordedUpdaterPorts(options.operations, updaterPorts),
    delivery,
  );
  const apply = async (
    update: ReadyUpdate,
    quitContext?: NormalQuitApplyContext,
    confirmation?: ConfirmedUpdateRestart,
  ): Promise<UpdateHandoff> => {
    // The Python helper is retired. A build without its compiled Go core can
    // run no update helper, so refuse before any admission, copy or binding.
    const entryRefusal = applyEntryRefusal({
      releaseUnconfirmed: admissions.releaseUnconfirmed(),
      admissionHeld: admissions.held(),
      retainedOperation: !!retained?.operation,
      retainedPreparation: !!retained?.preparation,
      packageReady: !!retained && retained.handle === update.handle,
      goCoreRequired: options.goCoreArtifact === undefined,
    });
    if (entryRefusal) return entryRefusal;
    const confirmedManifest = confirmation
      ? parseRetainedGithubReleaseManifest(retained!)
      : null;
    if (
      confirmation &&
      confirmationStale({
        confirmation,
        quitApply: !!quitContext,
        updateVersion: update.manifest.version,
        retainedVersion: confirmedManifest?.ok
          ? confirmedManifest.value.version
          : null,
      })
    )
      return { status: "blocked", code: "UPDATE_CONFIRMATION_STALE" };
    let keepAdmission = false;
    let preparationUnanswered = false;
    // A timer can end a millisecond before Date.now reaches the deadline, so a
    // wait that timed out has spent the Quit's time whatever the clock says.
    let timedOut = false;
    const expired = () =>
      quitContext !== undefined &&
      (timedOut ||
        quitDeadlineExpired(Date.now(), quitContext.deadlineAt) ||
        options.canStartNormalQuitEffect?.() === false);
    const ensureActive = () => {
      if (expired()) throw new Error("UPDATE_QUIT_DEADLINE_EXPIRED");
    };
    const wait = async <T>(run: () => Promise<T>): Promise<T> => {
      if (!quitContext) return run();
      ensureActive();
      let timer: ReturnType<typeof setTimeout> | undefined;
      try {
        const value = await Promise.race([
          run(),
          new Promise<never>((_resolve, reject) => {
            timer = setTimeout(
              () => {
                timedOut = true;
                reject(new Error("UPDATE_QUIT_DEADLINE_EXPIRED"));
              },
              quitTimerDelayMs(Date.now(), quitContext.deadlineAt),
            );
          }),
        ]);
        ensureActive();
        return value;
      } finally {
        clearTimeout(timer);
      }
    };
    // Any restore record, valid or not, fences an apply. Admission is destructive
    // (it releases the ChatGPT window and connector), so refuse before acquiring
    // it, and before the dispatch record or a helper.
    try {
      if (!(await wait(() => recordAbsent(restoreFile))))
        return { status: "blocked", code: "UPDATE_RESTORE_NOT_READY" };
    } catch {
      return { status: "blocked", code: "UPDATE_RESTORE_NOT_READY" };
    }
    // Nor may a restart begin from a record that nobody admitted.
    try {
      if (!(await wait(readyUnchanged)))
        return { status: "blocked", code: "UPDATE_ORIGINAL_READY_CHANGED" };
    } catch {
      return { status: "blocked", code: "UPDATE_ORIGINAL_READY_CHANGED" };
    }
    // Nor may an image be on its way out. The core itself has to say that none
    // is: the answer to a call may have been lost while it goes on.
    imagesFenced = true;
    try {
      if (imagesUnanswered && !(await wait(() => delivery.endSweep())))
        return { status: "blocked", code: "UPDATE_WORK_PENDING" };
    } catch {
      return { status: "blocked", code: "UPDATE_WORK_PENDING" };
    }
    let admission: InstalledUpdateAdmission;
    try {
      admission = await wait(async () => {
        const acquired = await admissions.acquire(
          ensureActive,
          quitContext,
          confirmation,
        );
        // If the host timed out while acquiring, retain the original lease
        // until its actual result can be settled. Timeout is not cancellation.
        if (acquired.ok && quitContext) admissions.hold(acquired);
        return acquired;
      });
    } catch {
      return { status: "unknown", code: "UPDATE_QUIT_ADMISSION_UNKNOWN" };
    }
    if (!admission.ok) return { status: "blocked", code: admission.code };
    if (quitContext) admissions.hold(null);
    const admitted = admission;
    const attempt = async (): Promise<UpdateHandoff> => {
      if (!retained || retained.handle !== update.handle)
        return { status: "blocked", code: "UPDATE_PACKAGE_NOT_READY" };
      try {
        if (!(await wait(() => drained(ensureActive))))
          return { status: "blocked", code: "UPDATE_WORK_PENDING" };
        const source = await wait(() => readAcceptedSource(ensureActive));
        if (!runsAsBuild(source, options.build))
          return {
            status: "blocked",
            code: "UPDATE_SOURCE_IDENTITY_MISMATCH",
          };
        if (
          !isIncreasingUpdate(
            update.manifest,
            source.version,
            options.build.buildVersion!,
          )
        )
          return {
            status: "blocked",
            code: "UPDATE_RETAINED_VERSION_MISMATCH",
          };
        const processStart = await wait(() =>
          captureInstalledProcessStart(process.pid),
        );
        if (quitContext) {
          keepAdmission = true;
          await wait(() =>
            writeRecord(
              cleanupFile,
              cleanupMarkerFor(update.handle),
              ensureActive,
            ),
          );
        }
        const check = await wait(() =>
          verifyKept(update.handle, update.manifest),
        );
        const verification = classifyPackageVerification(check, check.matches);
        if (verification !== "verified" || !check.ok) {
          keepAdmission = verification === "outcome_unknown";
          if (quitContext && !keepAdmission)
            await wait(() => fs.unlink(cleanupFile));
          return verificationHandoff(verification);
        }
        if (quitContext) {
          await wait(() => fs.unlink(cleanupFile));
          keepAdmission = false;
        }
        verified = { handle: update.handle };
        // The package is that of the release, so the release names it.
        const target = manifestTarget(update.manifest);
        const firstRecheck = await wait(() => recheckAdmission(admitted));
        // The check of the package took its time, and nothing is written yet.
        const refused = !firstRecheck.ok
          ? firstRecheck.code
          : (await wait(readyUnchanged))
            ? null
            : "UPDATE_ORIGINAL_READY_CHANGED";
        if (refused !== null) {
          // The next Restart of this launch unpacks the package again.
          if (
            !(await wait(() =>
              discardVerifiedStage(update.handle, ensureActive),
            ))
          )
            return {
              status: "unknown",
              code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
            };
          return { status: "blocked", code: refused };
        }
        const operationId = randomBytes(16).toString("hex");
        const operationRoot = path.join(root, operationId);
        const preparing = { operationId, source, target };
        const priorAdmission = keepAdmission;
        // Capture before committing intent. A crash while creating the private
        // image must not leave an operation waiting for a nonexistent helper.
        await wait(() => captureHelperImage(source, ensureActive));
        // Record allocation before staging. This phase proves no helper was
        // dispatched; startup may reconcile only this exact unfinished copy.
        ensureActive();
        if (quitContext) keepAdmission = true;
        const offeredRecord = readyDigest;
        retained = { ...retained, preparation: preparing };
        readyDigest = null;
        if (!offeredRecord) throw new Error("UPDATE_ORIGINAL_READY_CHANGED");
        // A manual restart can lose the channel too. The engine may still
        // own the extraction when the desktop stops receiving replies.
        keepAdmission = true;
        preparationUnanswered = true;
        if (quitContext)
          await wait(() =>
            writeRecord(
              cleanupFile,
              cleanupMarkerFor(update.handle, operationRoot),
              ensureActive,
            ),
          );
        const written = await wait(() =>
          delivery.prepare({
            slot,
            version: source.version,
            buildVersion: options.build.buildVersion!,
            buildId: source.buildId,
            digest: source.digest,
            operationId,
            record: offeredRecord,
          }),
        );
        ensureActive();
        if (!written.ok) throw new Error(written.code);
        // Preserve Go's exact ownership evidence across dispatch and refusal.
        let observed: string | null = null;
        const prepared = Retained.parse(
          await wait(() =>
            readRecord(readyFile, true, (digest) => {
              observed = digest;
            }),
          ),
        );
        if (
          observed !== written.value.record ||
          !prepared.preparation ||
          !sameOperation(prepared.preparation, preparing) ||
          prepared.handle !== update.handle ||
          !prepared.stagedIdentity
        )
          throw new Error("UPDATE_PREPARATION_UNRECONCILED");
        retained = prepared;
        verified = null;
        readyDigest = written.value.record;
        if (quitContext) await wait(() => fs.unlink(cleanupFile));
        preparationUnanswered = false;
        keepAdmission = priorAdmission || !!quitContext;
        // Staging may take long enough for the record to change. Give up
        // only the preparation written above, even after a lost reply.
        const undoPreparation = async () => {
          if (!retained?.preparation)
            throw new Error("UPDATE_PREPARATION_UNRECONCILED");
          const record = readyDigest;
          readyDigest = null;
          if (!record) throw new Error("UPDATE_ORIGINAL_READY_CHANGED");
          const undone = await wait(() =>
            delivery.unprepare({
              slot,
              version: options.build.version,
              buildId: options.build.buildId,
              operationId,
              record,
            }),
          );
          ensureActive();
          if (!undone.ok) throw new Error(undone.code);
          readyDigest = undone.value.record;
          retained = {
            ...retained,
            preparation: undefined,
            stagedIdentity: undefined,
          };
        };
        // Staging and physical verification can take time. Re-read fenced
        // browser state immediately before durable dispatch, not just at click.
        const finalRecheck = await wait(() => recheckAdmission(admitted));
        if (!finalRecheck.ok) {
          // Without its answer a withdrawal may have happened or not.
          keepAdmission = true;
          preparationUnanswered = true;
          await undoPreparation();
          preparationUnanswered = false;
          keepAdmission = false;
          return { status: "blocked", code: finalRecheck.code };
        }
        try {
          await wait(() => verifyBinding(preparing));
        } catch {
          keepAdmission = true;
          return { status: "unknown", code: "UPDATE_SLOT_BINDING_UNCONFIRMED" };
        }
        keepAdmission = true;
        const image = await wait(() =>
          captureHelperImage(source, ensureActive),
        );
        const record = readyDigest;
        if (!image) throw new Error("UPDATE_EXECUTION_RESOURCES_UNCONFIRMED");
        if (!record) throw new Error("UPDATE_ORIGINAL_READY_CHANGED");
        ensureActive();
        // The engine owns the record, the helper and the proof of what became
        // of both. Without its answer nothing is known, and nothing is retried.
        preparationUnanswered = true;
        readyDigest = null;
        retained = {
          ...retained,
          preparation: undefined,
          operation: preparing,
        };
        const launched = await wait(() =>
          delivery.launch({
            slot,
            version: source.version,
            buildId: source.buildId,
            operationId,
            record,
            app: image.app,
            digest: image.digest,
            pid: String(process.pid),
            processStart,
            quit: !!quitContext,
            ...(!quitContext && options.relaunchPresentation
              ? { presentation: options.relaunchPresentation }
              : {}),
            deadlineMillis: String(
              quitContext?.deadlineAt ?? Date.now() + LAUNCH_MS,
            ),
          }),
        );
        if (!launched.ok) throw new Error(launched.code);
        const { outcome, code, reason } = launched.value;
        if (outcome !== "accepted")
          process.stderr.write(
            `farol-update-helper ${JSON.stringify({ operationId, outcome, code, reason })}\n`,
          );
        if (outcome === "blocked" && launched.value.record && code) {
          readyDigest = launched.value.record;
          retained = {
            ...retained,
            operation: null,
            helper: null,
            stagedIdentity: undefined,
          };
          preparationUnanswered = false;
          keepAdmission = false;
          return { status: "blocked", code };
        }
        if (outcome !== "accepted")
          return {
            status: "unknown",
            code: code ?? "UPDATE_STAGING_OUTCOME_UNKNOWN",
          };
        preparationUnanswered = false;
        ensureActive();
        if (!quitContext) options.quit();
        return { status: "accepted" };
      } catch {
        if (preparationUnanswered && quitContext && expired())
          return quitFailureHandoff(true);
        if (preparationUnanswered)
          return { status: "unknown", code: "UPDATE_STAGING_OUTCOME_UNKNOWN" };
        if (quitContext && expired()) return quitFailureHandoff(keepAdmission);
        if (
          verified &&
          !(await wait(() =>
            discardVerifiedStage(verified!.handle, ensureActive),
          ))
        )
          return {
            status: "unknown",
            code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
          };
        if (stagingUncertain || retained?.preparation)
          return {
            status: "unknown",
            code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
          };
        return prepareFailureHandoff(keepAdmission);
      }
    };
    return admissions.settle(
      admission,
      () => keepAdmission,
      attempt,
      () => applyUnsettledCode(keepAdmission),
    );
  };

  return controller;
}
