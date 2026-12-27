import { recordedUpdaterPorts } from "../operations/updater";
import type { Client } from "../bridge/client";
import { BridgeError } from "../bridge/errors";
import { UpdateDriver } from "../bridge/update";
import { UpdateDelivery } from "./delivery";
import type { ReleaseDeliveryImage } from "../bridge/wire.ts";
import type { OperationsRecorder } from "../renderer/operations-contract";
import { execFile } from "node:child_process";
import { constants } from "node:fs";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { createHash, randomBytes } from "node:crypto";
import { promisify } from "node:util";
import { z } from "zod";
import {
  InstalledUpdater,
  UPDATE_NOTICE_TIMEOUT_MS,
  UpdateNoticeTimeoutError,
  type ConfirmedUpdateRestart,
  type ReadyUpdate,
  type UpdateHandoff,
} from "../../../src/modules/release/app/installed";
import type { InstalledUpdaterPorts } from "../../../src/modules/release/contract/updater";
import {
  packageMatchesRelease,
  parseGithubReleaseManifest,
  parseRetainedGithubReleaseManifest,
  replacementSourceManifest,
} from "../../../src/modules/release/app/github-release";
import type {
  GithubReleasePorts,
  Outcome,
  VerifiedPackage,
  ReleaseManifest,
  RetainedReleaseManifest,
} from "../../../src/modules/release/domain/github";
import { compareReleaseVersions } from "../../../src/modules/release/domain/version";
import {
  AutomaticUpdatePreferenceResultSchema,
  InstallOnQuitPreferenceResultSchema,
  type NormalQuitApplyContext,
  type InstalledUpdateView,
} from "../../../src/modules/release/contract/installed";
import { createGithubUpdateTransport } from "../../../src/modules/release/infra/native/transport";
import { createUpdatePackageVerifier } from "../../../src/modules/release/infra/native/verifier";
import {
  captureInstalledProcessStart,
  installedFarolSlot,
  installedSlotBindingBytes,
  INSTALLED_SLOT_BINDING_FILE,
  publishInstalledOperationBinding,
  placeVerifiedUpdate,
  discardVerifiedExtraction,
  retireLocalDownload,
  retireInterruptedDownload,
  settleLocalDownload,
  publishLocalRecord,
  type InstalledAppLocation,
  startInstalledUpdateHelper,
  type InstalledUpdateOperation,
  type InstalledUpdateLaunch,
  type InstalledUpdateHelperSelection,
  type InstalledHelperLifetime,
} from "../../../src/modules/release/infra/native/helper";
import {
  BuildIdentitySchema,
  canonicalBuildIdentityPayload,
  type BuildIdentity,
} from "../../../src/pkg/build-info/identity";
import {
  createPromotionLeaseTransfer,
  promotionLeasePath,
  type PromotionLeaseHandle,
  type PromotionLeaseTransfer,
} from "./lease";
import type {
  ClosedInstalledPredecessor,
  InstalledPredecessorControl,
} from "./predecessor";
import { originalPredecessorSettingsReadable } from "./readability";
import {
  ADOPTED_BASELINE_FILE,
  adoptedRecordFor,
  adoptionBuildEligible,
  adoptionChannel,
  confirmPublisher,
  publishAdoptedRecord,
  readAdoptedRecord,
  recordAbsent,
  resolveAdoptionManifest,
} from "./adoption";
import { installedGoSlotBindingHelper } from "./binding";

import {
  captureInstalledExecutionSnapshot,
  type InstalledExecutionSnapshot,
} from "./execution";

import {
  Digest,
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
  DownloadStage,
  DownloadIntent,
  SavedReceipt,
  RestoreIntent,
  MAX_RECORD_BYTES,
  sameBuild,
  sameOperation,
} from "./record";
import {
  canonicalOwnedDirectory,
  privateDirectory,
  readCleanupMarker,
  readDownloadPending,
  readReadyRecord,
  diskFull,
  readRecord,
  readRestoreIntent,
  repairDirectoryIdentity,
  recordBytes,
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
  applyRolledBack,
  applyUnsettledCode,
  claimableInterruptedDownload,
  classifyPackageVerification,
  confirmationStale,
  downloadFailureCode,
  downloadIntentConflicts,
  downloadRecoveryAtStartup,
  downloadStageIdentityChanged,
  emptyRecoveryOutcome,
  handoffAdmitted,
  helperNoEffectCode,
  increasingRelease,
  prepareFailureHandoff,
  preparationUnreconciled,
  quitDeadlineExpired,
  quitFailureHandoff,
  quitTimerDelayMs,
  readinessTimeoutMs,
  restoreExitWitnessApplies,
  restoreNotStartedMismatch,
  retainedBuildRelation,
  retainedReadyReclaimable,
  settledReceiptUnchanged,
  startupSettlement,
  unadmittedHandoff,
  verificationHandoff,
  verificationRefusalCode,
} from "./stage";

import {
  applyRefusalRecord,
  cleanupMarkerFor,
  downloadIntentFor,
  DrainReport,
  interruptedDownloadRecord,
  newDownloadStage,
  preparedEntryAllowed,
  restoreExitRecord,
  retainedFromReceipt,
  settledJournal,
  settledReceiptRecord,
  stageIdentityOf,
} from "./intent";
import { applyRequest } from "./request";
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
  archiveMoved,
  archivePredecessorAdmitted,
  archiveUntrusted,
} from "./history";
import {
  deferredPreferences,
  discoveryFindings,
  preferencesUnreadable,
  releaseChannel,
  skippedPreferences,
  stagingUnknown,
  transportUnknown,
} from "./outcome";
import {
  readyMatches,
  resourcesOriginRefused,
  supervisedControlRefused,
} from "./origin";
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
  buildIdentityCanonical,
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
  adoptionManifest: ({ build, root }) => {
    const transport = createGithubUpdateTransport({
      privateStateDirectory: root,
      verifyPackage: async () => {
        throw new Error("UPDATE_ADOPTION_PACKAGE_UNUSED");
      },
    });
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

// Preserve the exact prior receipt before a different OTA replaces its active
// name. Publication is exclusive; a previous identical archive is re-synced
// before use so an interrupted sync may be safely checked on the next launch.
async function archivePreviousReceipt(
  root: string,
  receiptFile: string,
  nextOperation: z.infer<typeof Operation>,
): Promise<void> {
  let digest: string | undefined;
  let original: Buffer | undefined;
  const raw = await readRecord(
    receiptFile,
    true,
    (value) => {
      digest = value;
    },
    MAX_RECORD_BYTES,
    (value) => {
      original = value;
    },
  );
  if (raw === null) {
    if (!(await recordAbsent(receiptFile)))
      throw new Error("invalid history archive");
    return;
  }
  const previous = SavedReceipt.parse(raw);
  if (!previous.operation || !original || !digest)
    throw new Error("invalid history archive");
  if (sameOperation(previous.operation, nextOperation)) return;
  if (
    !archivePredecessorAdmitted({
      previous: { ...previous, operation: previous.operation },
      next: nextOperation,
      compareVersions: compareReleaseVersions,
    })
  )
    throw new Error("invalid history archive");
  const directory = path.join(root, previous.operation.operationId);
  await canonicalOwnedDirectory(root, true);
  await canonicalOwnedDirectory(directory, true);
  const archive = path.join(directory, "settled-receipt.json");
  let exists = true;
  try {
    await fs.lstat(archive);
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code !== "ENOENT") throw error;
    exists = false;
  }
  if (!exists) {
    const temporary = path.join(
      directory,
      `.settled-receipt-${randomBytes(12).toString("hex")}`,
    );
    let created = false;
    try {
      const fd = await fs.open(temporary, "wx", 0o600);
      created = true;
      try {
        await fd.writeFile(original);
        await fd.sync();
      } finally {
        await fd.close();
      }
      try {
        await fs.link(temporary, archive);
      } catch (error) {
        if ((error as NodeJS.ErrnoException).code !== "EEXIST") throw error;
      }
    } finally {
      if (created) await fs.unlink(temporary);
    }
  }
  const before = await fs.lstat(archive);
  if (archiveUntrusted(before, process.getuid?.(), original.length))
    throw new Error("invalid history archive");
  const fd = await fs.open(
    archive,
    constants.O_RDONLY | constants.O_NOFOLLOW | constants.O_NONBLOCK,
  );
  try {
    const opened = await fd.stat();
    if (
      !opened.isFile() ||
      opened.dev !== before.dev ||
      opened.ino !== before.ino
    )
      throw new Error("history archive changed");
    const copied = await fd.readFile();
    if (!copied.equals(original)) throw new Error("history archive conflict");
    await fd.sync();
  } finally {
    await fd.close();
  }
  const after = await fs.lstat(archive);
  if (archiveMoved(before, after)) throw new Error("history archive changed");
  const parent = await fs.open(
    directory,
    constants.O_RDONLY | constants.O_DIRECTORY | constants.O_NOFOLLOW,
  );
  try {
    await parent.sync();
  } finally {
    await parent.close();
  }
  let currentDigest: string | undefined;
  await readRecord(receiptFile, true, (value) => {
    currentDigest = value;
  });
  if (currentDigest !== digest) throw new Error("history archive changed");
}

// A refusal acknowledgment alone is not a terminal process observation. Keep
// every uncertain child bound; only its exact pre-mutation exit permits retry.
async function confirmedNoEffect(
  handoff: InstalledUpdateLaunch,
): Promise<boolean> {
  if (handoff.status !== "refused" && handoff.status !== "not_started")
    return false;
  let timer: ReturnType<typeof setTimeout> | undefined;
  try {
    const terminal = await Promise.race([
      handoff.operation.completion,
      new Promise<null>((resolve) => {
        timer = setTimeout(() => resolve(null), 3000);
      }),
    ]);
    if (handoff.status === "not_started")
      return (
        handoff.operation.pid === null &&
        terminal !== null &&
        (handoff.reason === "helper_spawn_failed"
          ? terminal.code !== null && terminal.code < 0
          : terminal.code === null) &&
        terminal.signal === null &&
        terminal.terminal === null &&
        terminal.protocolError === handoff.reason
      );
    return (
      terminal?.code === 70 &&
      terminal.signal === null &&
      terminal.protocolError === null &&
      terminal.terminal?.phase === "refused" &&
      terminal.terminal.error === handoff.reason
    );
  } finally {
    clearTimeout(timer);
  }
}

export type InstalledUpdateAdmission = Admission;

/** What the desktop asks of an updater, whoever decides for it. */
export type UpdateOwner = Pick<InstalledUpdater, keyof InstalledUpdater>;

/** A started Go core's updater methods. */
export type UpdateCore = Pick<Client, "request">;

// Where no core started nobody decides: the driver finds its channel lost
// before anything was asked, and says that updates need the engine.
const absentCore: UpdateCore = {
  request: () =>
    Promise.reject(new BridgeError("unavailable", "backend_unavailable")),
};

export type InstalledUpdateRuntimeOptions = Readonly<{
  /** Explicit test presentation from trusted process argv only. */
  relaunchPresentation?: "sidecar-only";
  helperLifetime?: InstalledHelperLifetime;
  operations?: OperationsRecorder;
  directory: string;
  userData: string;
  build: BuildIdentity;
  // Independent builder declaration from the trusted host. Absent only for a
  // legacy build, which no longer updates: the Go release helpers are the only
  // update path and a selected Go failure never falls back to Python.
  goCoreArtifact?: unknown;
  // The build that declaration belongs to when it is not the running build:
  // the supervised controller executes the accepted target package's helper.
  goCoreBuild?: BuildIdentity;
  // Selected by the trusted supervisory caller, never renderer request data.
  // This is a source for the existing staging/retention owner, not a Ready record.
  localArchive?: Readonly<{ path: string; manifest: unknown }>;
  // Electron must copy physical ASAR files, not its virtual archive filesystem.
  copyApp(source: string, destination: string): Promise<void>;
  physicalFiles?: typeof fs;
  // Only the host's fully correlated private relaunch can supply this origin.
  resourcesOrigin?: InstalledUpdateResourcesOrigin;
  // Removal has the same physical ASAR boundary as copying a package.
  removeDirectory(directory: string, force: boolean): Promise<void>;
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
      new UpdateDriver(core, ports, (next) => delivery?.over(next)),
    undefined,
    core,
  );
}

export type SupervisedInstalledUpdateOptions = Omit<
  InstalledUpdateRuntimeOptions,
  "build" | "acquireAdmission" | "quit" | "updateCore"
> &
  Readonly<{
    // Trusted controller selection of the captured installed slot; no discovery.
    installedResourcesDirectory?: string;
    predecessor: InstalledPredecessorControl;
    lease: PromotionLeaseHandle;
    // Exact original bytes copied by the existing closed-pair preservation owner.
    preservedSettingsSha256?: string | null;
    replaceReady?: Readonly<{ recordSha256: string; buildId: string }>;
    observeHelper(operation: InstalledUpdateOperation): void;
    resources: Readonly<{
      app: string;
      // The standalone controller verifies this exact accepted package using the
      // existing package verifier. A checkout directory is never sufficient.
      verify(): Promise<boolean>;
    }>;
  }>;

type SupervisedExecution = Readonly<{
  app: string;
  slot: string;
  predecessor: ClosedInstalledPredecessor;
  transfer: PromotionLeaseTransfer;
  verifyResources(): Promise<boolean>;
  observeHelper(operation: InstalledUpdateOperation): void;
  replaceReady?: Readonly<{ recordSha256: string; buildId: string }>;
}>;

/** Read-only existing Release record inspection; this grants no update authority. */
export async function observeSupervisedReadyUpdate(
  userData: string,
  expected: Readonly<{ recordSha256: string; buildId: string }>,
  candidate?: Pick<
    ReleaseManifest,
    "buildId" | "archiveSha256" | "artifactSha256"
  >,
  inspectArchive?: (
    handle: string,
    manifest: Pick<RetainedReleaseManifest, "archiveSize" | "archiveSha256">,
  ) => Promise<boolean>,
): Promise<boolean> {
  try {
    Digest.parse(expected.recordSha256);
    Digest.parse(expected.buildId);
    const root = path.join(userData, "installed-updates");
    await canonicalOwnedDirectory(userData, false);
    await canonicalOwnedDirectory(root, true);
    let digest: string | null = null;
    const raw = await readRecord(
      path.join(root, "ready.json"),
      true,
      (value) => {
        digest = value;
      },
    );
    const ready = Retained.parse(raw);
    const prior = replacementSourceManifest(ready, candidate);
    if (
      !prior ||
      !readyMatches({
        digest,
        expectedDigest: expected.recordSha256,
        manifestBuildId: prior.buildId,
        expectedBuildId: expected.buildId,
        ready,
        root,
      })
    )
      return false;
    if (!inspectArchive) return true;
    const directory = path.dirname(ready.handle);
    await canonicalOwnedDirectory(path.dirname(directory), true);
    await canonicalOwnedDirectory(directory, true);
    return await inspectArchive(ready.handle, {
      archiveSize: prior.archiveSize,
      archiveSha256: prior.archiveSha256,
    });
  } catch {
    return false;
  }
}

/** Explicit external control after a captured predecessor's confirmed Quit. */
export async function createSupervisedInstalledUpdateRuntime(
  options: SupervisedInstalledUpdateOptions,
): Promise<UpdateOwner | null> {
  const slot =
    options.installedResourcesDirectory === undefined
      ? installedFarolSlot()
      : installedFarolSlot(options.installedResourcesDirectory);
  const profile = path.join(
    os.userInfo().homedir,
    "Library/Application Support/io.github.legrch.farol",
  );
  const resources = {
    app: options.resources.app,
    verify: options.resources.verify.bind(options.resources),
  };
  if (
    supervisedControlRefused({
      userData: options.userData,
      profile,
      leaseFile: options.lease.file,
      leasePath: promotionLeasePath,
      resourcesApp: resources.app,
      slot,
      directory: options.directory,
    })
  )
    return null;
  if (
    options.replaceReady &&
    !(await observeSupervisedReadyUpdate(profile, options.replaceReady))
  )
    return null;
  await canonicalOwnedDirectory(slot, false);
  await canonicalOwnedDirectory(resources.app, false);
  await canonicalOwnedDirectory(options.directory, false);
  if ((await resources.verify()) !== true) return null;
  const predecessor = await options.predecessor.observeClosed();
  const build = BuildIdentitySchema.parse(
    await readRecord(
      path.join(slot, "Contents/Resources/app/build-identity.json"),
      false,
    ),
  );
  if (!buildIdentityCanonical(build)) return null;
  // The accepted target package's own build supplies the Go helper. It must be
  // a canonical identity; the declaration is measured against it at launch.
  let goCoreBuild: BuildIdentity | undefined;
  if (options.goCoreBuild !== undefined) {
    const parsed = BuildIdentitySchema.safeParse(options.goCoreBuild);
    if (!parsed.success || !buildIdentityCanonical(parsed.data)) return null;
    goCoreBuild = parsed.data;
  }
  const verifyOriginalState = async () => {
    if (build.version !== "0.2.0-owner.beta.3") return true;
    if (!Digest.safeParse(options.preservedSettingsSha256).success)
      return false;
    await canonicalOwnedDirectory(path.join(profile, "farol-state"), true);
    let digest: string | null = null;
    const config = await readRecord(
      path.join(profile, "farol-state/config.json"),
      true,
      (value) => {
        digest = value;
      },
      256 * 1024, // Existing ProductSettingsStore byte bound, not updater-record size.
    );
    if (
      digest !== options.preservedSettingsSha256 ||
      !originalPredecessorSettingsReadable(
        { version: build.version, sourceCommit: build.sourceCommit },
        config,
      )
    )
      return false;
    // Beta3's strict Retained/SavedReceipt readers do not accept notes. Local
    // preparation adds none; inspect actual records again before dispatch.
    for (const name of ["ready.json", "last-update.json"]) {
      const file = path.join(profile, "installed-updates", name);
      let raw: unknown;
      try {
        // Only a verified absence means the record does not exist: a present
        // file holding JSON null is unreadable evidence and refuses.
        raw =
          name === "ready.json"
            ? await readReadyRecord(file, readRecord, recordAbsent)
            : await readRecord(file);
      } catch (error) {
        if (error instanceof Error && error.message === "UPDATE_RECORD_INVALID")
          return false;
        throw error;
      }
      if (raw === null) {
        if (await recordAbsent(file)) continue;
        return false;
      }
      const record =
        name === "ready.json" ? Retained.parse(raw) : SavedReceipt.parse(raw);
      if (record.notes !== undefined) return false;
    }
    await canonicalOwnedDirectory(path.join(profile, "farol-state"), true);
    return true;
  };
  if (!(await verifyOriginalState())) return null;
  const transfer = await createPromotionLeaseTransfer(options.lease);
  const expectedProof = JSON.stringify(predecessor);
  let admitted = false;
  const recheck = async () => {
    try {
      if (
        (await transfer.verify()) !== true ||
        (await resources.verify()) !== true ||
        !(await verifyOriginalState()) ||
        JSON.stringify(await options.predecessor.observeClosed()) !==
          expectedProof
      ) {
        return { ok: false as const, code: "UPDATE_SUPERVISOR_UNCONFIRMED" };
      }
      return { ok: true as const };
    } catch {
      return { ok: false as const, code: "UPDATE_SUPERVISOR_UNCONFIRMED" };
    }
  };
  return composeInstalledUpdates(
    {
      ...options,
      build,
      ...(goCoreBuild ? { goCoreBuild } : {}),
      acquireAdmission: async (settled) => {
        if (admitted)
          return { ok: false, code: "UPDATE_SUPERVISOR_ALREADY_USED" };
        admitted = true;
        const checked = await recheck();
        if (!checked.ok) return checked;
        if (!(await settled()))
          return { ok: false, code: "UPDATE_WORK_PENDING" };
        return { ok: true, release: () => transfer.release(), recheck };
      },
      quit: () => {
        throw new Error("UPDATE_SUPERVISOR_PREDECESSOR_ALREADY_CLOSED");
      },
    },
    // The app is closed, so no core runs that could decide. The archive is
    // brought along: a search can only be refused, and names no build.
    (ports) =>
      new InstalledUpdater({
        ...ports,
        discover: async () => {
          const refused = await ports.discover();
          if (refused.ok)
            throw new Error("the supervised route looks for none");
          return refused;
        },
        download: (onProgress) => ports.download("", onProgress),
      }),
    {
      app: resources.app,
      slot,
      predecessor,
      transfer,
      verifyResources: resources.verify,
      observeHelper: options.observeHelper,
      ...(options.replaceReady ? { replaceReady: options.replaceReady } : {}),
    },
  );
}

// A present record the strict reader refused, or an operation journal it
// refused (startup reports that one under its own name). Both are invalid
// evidence that keeps the fence.
const INVALID_RECORD_CODES: ReadonlySet<string> = new Set([
  "UPDATE_RECORD_INVALID",
  "UPDATE_OPERATION_JOURNAL_INVALID",
]);
function invalidRecordCode(error: unknown): string | null {
  return error instanceof Error && INVALID_RECORD_CODES.has(error.message)
    ? error.message
    : null;
}
// What the interrupted-download reconciliation reports for a stage it kept.
const STAGE_OUTCOME_CODES: ReadonlySet<string> = new Set([
  "UPDATE_DOWNLOAD_EXTRACTION_UNCONFIRMED",
  "UPDATE_DOWNLOAD_STAGE_CHANGED",
  "UPDATE_DOWNLOAD_STAGE_DISPLACED",
]);
/**
 * The effects of an update over this installation, given to whoever decides.
 * The app gives them to Go's driver; only the supervised route, which runs with
 * the app closed, still gives them to the TypeScript rules.
 */
export async function composeInstalledUpdates<Owner extends UpdateOwner>(
  options: InstalledUpdateRuntimeOptions,
  decide: (
    ports: InstalledUpdaterPorts,
    delivery: UpdateDelivery | null,
  ) => Owner,
  supervised?: SupervisedExecution,
  // The app brings its updates in through Go. The supervised import runs while
  // the app is closed, without a core, and does its own.
  core?: UpdateCore,
): Promise<Owner | null> {
  const selectedLocal = options.localArchive;
  const parsedLocal = selectedLocal
    ? parseGithubReleaseManifest(selectedLocal.manifest)
    : null;
  const localArchive = selectedLocal
    ? {
        path: selectedLocal.path,
        manifest: parsedLocal?.ok
          ? Object.freeze({ ...parsedLocal.value })
          : null,
      }
    : null;
  if (updateIneligible(options.build)) return null;
  let slot: string;
  try {
    slot =
      supervised?.slot ??
      options.resourcesOrigin?.slot ??
      installedFarolSlot(options.directory);
  } catch {
    return null;
  }
  const actualApp = path.resolve(options.directory, "../../..");
  const origin = options.resourcesOrigin;
  if (origin) {
    if (
      resourcesOriginRefused({
        origin,
        supervised: !!supervised,
        actualApp,
        userData: options.userData,
      })
    )
      return null;
    await origin.recheck();
  }
  // Ordinary checkouts cannot mutate the slot. Only the separate supervisory
  // entry can supply verified controller resources and confirmed closure.
  if (
    actualApp !== (supervised?.app ?? origin?.app ?? slot) ||
    (await fs.realpath(actualApp)) !==
      (supervised?.app ?? origin?.app ?? slot) ||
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
    if (installLocation !== "shared" || supervised) return;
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
    if (installLocation !== "shared" || supervised) return undefined;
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
    if (!captured && !supervised) {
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
    if (captured && captured.digest !== expected.digest)
      throw new Error("UPDATE_EXECUTION_RESOURCES_UNCONFIRMED");
    beforeEffect();
    return captured;
  };
  const selectGoHelper = async (
    expected: z.infer<typeof AcceptedBuild>,
    beforeEffect: () => void,
  ) => {
    const image = await captureHelperImage(expected, beforeEffect);
    return installedGoSlotBindingHelper({
      compiledArtifact: options.goCoreArtifact,
      build: options.goCoreBuild ?? options.build,
      directory: image?.directory ?? options.directory,
      // Resource custody only; the adapter brackets it with `beforeEffect`
      // for qualification and omits the fence for the post-close measurement.
      recheck: async () => {
        if (image) await image.recheck();
        else if (!supervised || (await supervised.verifyResources()) !== true)
          throw new Error("UPDATE_SUPERVISOR_RESOURCES_CHANGED");
      },
      beforeEffect,
    });
  };
  // Only the attested Go publisher writes the slot binding. A build without the
  // compiled Go core refuses before admission, so this guard is never reached.
  const selectBindingHelper = async (
    expected: z.infer<typeof AcceptedBuild>,
    beforeEffect: () => void,
  ) => {
    if (options.goCoreArtifact === undefined)
      throw new Error("UPDATE_HELPER_GO_CORE_REQUIRED");
    return selectGoHelper(expected, beforeEffect);
  };
  // The only update helper is the attested Go one. A legacy build refuses with a
  // closed reason and a failed qualification refuses too; neither starts Python.
  const selectUpdateHelper = async (
    expected: z.infer<typeof AcceptedBuild>,
    beforeEffect: () => void,
  ): Promise<InstalledUpdateHelperSelection> => {
    if (options.goCoreArtifact === undefined)
      return { kind: "refused", reason: "helper_go_core_required" };
    try {
      return {
        kind: "go",
        helper: await selectGoHelper(expected, beforeEffect),
      };
    } catch {
      // An expired Quit deadline is the caller's refusal, not a helper fault.
      beforeEffect();
      return { kind: "refused", reason: "helper_preflight_failed" };
    }
  };
  const localCleanupHelper = () =>
    installedGoSlotBindingHelper({
      compiledArtifact: options.goCoreArtifact,
      build: options.goCoreBuild ?? options.build,
      directory: options.directory,
      recheck: async () => {
        if (!supervised || (await supervised.verifyResources()) !== true)
          throw new Error("UPDATE_SUPERVISOR_RESOURCES_CHANGED");
      },
      beforeEffect: () => undefined,
    });
  const context = (directory: string) => {
    const verifier = createUpdatePackageVerifier({
      archivePathForHandle: async (handle) => handle,
      stagingParent: directory,
      extractorPath: path.join(options.directory, "update-archive.py"),
      verifierPath: path.join(options.directory, "update-package.mjs"),
      removeDirectory: options.removeDirectory,
      ...(supervised
        ? {
            discardHeld: async (
              fd: Readonly<{ fd: number }>,
              directory: string,
              handle: string,
            ) => {
              const go = localCleanupHelper();
              await discardVerifiedExtraction(go, fd, directory, handle);
            },
          }
        : {}),
      executionResources: async () => {
        const captured = await requireExecution();
        if (!captured) return null;
        await captured.recheck();
        return {
          extractorPath: path.join(captured.directory, "update-archive.py"),
          verifierPath: path.join(captured.directory, "update-package.mjs"),
          nodeExecutable: captured.executable,
          recheck: captured.recheck,
        };
      },
    });
    const transport = createGithubUpdateTransport({
      privateStateDirectory: directory,
      verifyPackage: async (handle, manifest) => {
        if (supervised && (await supervised.verifyResources()) !== true)
          throw new Error("UPDATE_SUPERVISOR_RESOURCES_CHANGED");
        return verifier.verifyPackage(handle, manifest);
      },
    });
    return { verifier, transport };
  };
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
  const delivery = core ? new UpdateDelivery(core, root, deliveryImage) : null;
  let { verifier, transport } = context(root);
  let downloadId: string | undefined;
  let downloadsCancelled = false;
  const downloadDirectory = (id: string) => path.join(root, `download-${id}`);
  const selectDownload = async (id?: string) => {
    const directory = id === undefined ? root : downloadDirectory(id);
    await canonicalOwnedDirectory(directory, true);
    ({ verifier, transport } = context(directory));
    if (downloadsCancelled) transport.cancelPending();
    downloadId = id;
  };
  // The check of a kept archive after its download, whoever does it.
  const verifyKept = async (
    handle: string,
    manifest: RetainedReleaseManifest,
  ) => {
    if (!delivery) {
      const check = await transport.verifyPackage(handle, manifest);
      return check.ok
        ? {
            ok: true as const,
            matches: packageMatchesRelease(check.value.identity, manifest),
            stagedAppPath: check.value.stagedAppPath,
          }
        : { ...check, matches: false };
    }
    // Go may already own the extraction when the reply is lost. A manual
    // Restart must fence the admission just as Quit does in that case.
    const opened = await delivery
      .verify({ handle, downloadId, manifest })
      .catch(() => null);
    if (!opened)
      return { ok: false as const, matches: false, certainty: "unknown" };
    return opened.ok
      ? { ok: true as const, matches: true, stagedAppPath: null }
      : {
          ok: false as const,
          matches: false,
          certainty: opened.unknown ? "unknown" : "known",
          ...(opened.reason ? { reason: opened.reason } : {}),
        };
  };
  let transportOutcomeUnknown = false;
  let stagedDownloadHandle: string | null = null;
  const pendingDownloadFile = path.join(root, "download-pending.json");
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
  let verified: Readonly<{
    handle: string;
    stagedAppPath: string | null;
  }> | null = null;
  let stagingUncertain = false;
  let retained: z.infer<typeof Retained> | null = null;
  let operation: InstalledUpdateOperation | null = null;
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
  // The digest of the ready record that this start admitted, or wrote since. Any
  // other content is somebody else's, and a restart does not write over it.
  let readyDigest: string | null = null;
  const publishLocal =
    (digest: string, pending: string, previous: string) =>
    async (temporary: string) => {
      const parent = await fs.open(
        root,
        constants.O_RDONLY | constants.O_DIRECTORY | constants.O_NOFOLLOW,
      );
      try {
        await publishLocalRecord(
          localCleanupHelper(),
          parent,
          path.basename(temporary),
          digest,
          pending,
          previous,
        );
      } finally {
        await parent.close();
      }
    };
  const writeReady = async (
    beforeEffect?: () => void,
    expected?: string,
    pending?: string,
  ) => {
    readyDigest = null;
    const digest = createHash("sha256")
      .update(recordBytes(retained))
      .digest("hex");
    await writeRecord(
      readyFile,
      retained,
      beforeEffect,
      expected,
      pending === undefined
        ? undefined
        : publishLocal(digest, pending, expected ?? "-"),
    );
    readyDigest = digest;
    return digest;
  };
  const readReady = (file: string) =>
    readRecord(file, true, (digest) => {
      readyDigest = digest;
    });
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
    if (supervised && (await supervised.verifyResources()) !== true)
      throw new Error("UPDATE_SUPERVISOR_RESOURCES_CHANGED");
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
  // The two boundaries of first-launch adoption. Reading a valid record is
  // allowed to the ordinary desktop runtime in either slot, never to a
  // supervised owner runtime. Writing at the first update check is allowed only
  // in the user slot: the shared slot adopts once, at startup, before its
  // immutable backend resources are captured, and never from here.
  const adoptionReadApplies = !supervised;
  const adoptionWriteAppliesAtDiscovery =
    installLocation !== "shared" && !supervised;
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
        supervised: !!supervised,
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
        adoptionReadApplies &&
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
  const readJournal = (op: z.infer<typeof Operation>) =>
    readOperationJournal(root, op, installLocation);
  const originalHelperEnded = async (
    record: Pick<z.infer<typeof Retained>, "helper">,
  ) => {
    const status = await observeInstalledHelper(record.helper);
    return status === "ended";
  };
  // The exact intent written by this producer authorizes a single retirement.
  const createdStages = new Map<string, string>();
  const rememberStage = (id: string, intent: unknown) => {
    createdStages.set(
      id,
      createHash("sha256").update(recordBytes(intent)).digest("hex"),
    );
  };
  const lstatOrNull = async (file: string) => {
    try {
      return await fs.lstat(file, { bigint: true });
    } catch (error) {
      if ((error as NodeJS.ErrnoException).code === "ENOENT") return null;
      throw error;
    }
  };
  // A prior producer's recorded stage belongs to engine recovery.
  const finishDownloadStage = async (
    download: z.infer<typeof DownloadStage>,
    settled: boolean,
    record?: string,
  ) => {
    const stage = downloadDirectory(download.id);
    const tombstone = `${stage}.removing`;
    // A crash after the rename leaves the tombstone.
    const leftover = await lstatOrNull(tombstone);
    if (leftover)
      throw new Error(
        !download.identity ||
          downloadStageIdentityChanged(leftover, download.identity)
          ? "UPDATE_DOWNLOAD_STAGE_DISPLACED"
          : "UPDATE_DOWNLOAD_EXTRACTION_UNCONFIRMED",
      );
    const metadata = await lstatOrNull(stage);
    if (!metadata) {
      if (settled) throw new Error("UPDATE_DOWNLOAD_STAGE_CHANGED");
      return;
    }
    await canonicalOwnedDirectory(stage, true);
    if (!download.identity) {
      if (settled) throw new Error("UPDATE_DOWNLOAD_STAGE_CHANGED");
      // Interrupted allocation cannot have received bytes. rmdir refuses any
      // contents rather than claiming an unrecorded directory is disposable.
      await fs.rmdir(stage);
      return;
    }
    if (downloadStageIdentityChanged(metadata, download.identity))
      throw new Error("UPDATE_DOWNLOAD_STAGE_CHANGED");
    const digest = createdStages.get(download.id);
    if (!settled || !digest)
      throw new Error("UPDATE_DOWNLOAD_EXTRACTION_UNCONFIRMED");
    createdStages.delete(download.id);
    const fd = await fs.open(
      stage,
      constants.O_RDONLY | constants.O_DIRECTORY | constants.O_NOFOLLOW,
    );
    try {
      if (
        downloadStageIdentityChanged(
          await fd.stat({ bigint: true }),
          download.identity,
        )
      )
        throw new Error("UPDATE_DOWNLOAD_STAGE_CHANGED");
      if (record === undefined)
        await retireLocalDownload(localCleanupHelper(), fd, stage, digest);
      else
        await settleLocalDownload(
          localCleanupHelper(),
          fd,
          stage,
          digest,
          record,
        );
    } finally {
      await fd.close();
    }
    // Go settled the exact pending record under its claim. A new one is
    // somebody else's, even if it appeared before the reply arrived.
    if (await lstatOrNull(pendingDownloadFile))
      throw new Error("UPDATE_DOWNLOAD_STAGE_CHANGED");
  };
  const reconcileInterruptedDownload = async (
    intent: z.infer<typeof DownloadIntent>,
    expectedDigest: string,
  ) => {
    const unchanged = async () => {
      let observed: string | null = null;
      await readRecord(pendingDownloadFile, true, (digest) => {
        observed = digest;
      });
      if (observed !== expectedDigest)
        throw new Error("UPDATE_DOWNLOAD_STAGE_CHANGED");
    };
    const download = intent.download;
    // Legacy intents have no producer/stage witness. Never guess their ownership.
    if (
      !claimableInterruptedDownload(download) ||
      !(await originalHelperEnded({ helper: download.producer }))
    )
      throw new Error("UPDATE_DOWNLOAD_PRODUCER_UNCONFIRMED");
    await unchanged();
    await finishDownloadStage(download, false);
    await unchanged();
    const receipt = interruptedDownloadRecord(intent, new Date().toISOString());
    await writeRecord(
      path.join(root, "last-interrupted-download.json"),
      receipt,
    );
    await unchanged();
    const parent = await fs.open(
      root,
      constants.O_RDONLY | constants.O_DIRECTORY | constants.O_NOFOLLOW,
    );
    try {
      await retireInterruptedDownload(
        localCleanupHelper(),
        parent,
        expectedDigest,
        createHash("sha256").update(recordBytes(receipt)).digest("hex"),
      );
      if (await lstatOrNull(pendingDownloadFile))
        throw new Error("UPDATE_DOWNLOAD_STAGE_CHANGED");
    } finally {
      await parent.close();
    }
  };
  const drained = async (beforeEffect: () => void = () => undefined) => {
    const report = DrainReport.parse(
      await runTrusted(
        "update-obligations.mjs",
        [options.userData, String(supervised?.predecessor.pid ?? process.pid)],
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
      if (delivery) {
        const discarded = await delivery.discard(handle);
        if (!discarded.ok) throw new Error(discarded.code);
      } else await verifier.discard(handle);
      beforeEffect();
      return true;
    } catch {
      stagingUncertain = true;
      beforeEffect();
      await writeRecord(cleanupFile, cleanupMarkerFor(handle));
      return false;
    }
  };
  // The standalone supervisor cannot pin a directory across recursive
  // deletion. Only the engine may reclaim an existing prepared copy.
  const requireCopyAbsent = async (op: z.infer<typeof Operation>) => {
    await verifyBinding(op);
    const directory = path.join(root, op.operationId);
    for await (const entry of await fs.opendir(directory)) {
      if (
        entry.name === "staged.app" ||
        !preparedEntryAllowed(entry.name, INSTALLED_SLOT_BINDING_FILE)
      )
        throw new Error("UPDATE_PREPARATION_UNRECONCILED");
    }
    await verifyBinding(op);
  };
  const clearRestoreIntent = async (): Promise<void> => {
    await fs.unlink(restoreFile);
    const parent = await fs.open(
      root,
      constants.O_RDONLY | constants.O_DIRECTORY | constants.O_NOFOLLOW,
    );
    try {
      await parent.sync();
    } finally {
      await parent.close();
    }
  };
  const stageSelectedUpdate = async (
    manifest: ReleaseManifest,
    produce: (
      verify: GithubReleasePorts["verifyPackage"],
    ) => Promise<Outcome<VerifiedPackage & Readonly<{ handle: string }>>>,
  ): ReturnType<InstalledUpdaterPorts["download"]> => {
    let processStart: string;
    try {
      processStart = await captureInstalledProcessStart(process.pid);
    } catch {
      return known("UPDATE_PRODUCER_IDENTITY_UNCONFIRMED");
    }
    const download: z.infer<typeof DownloadStage> = newDownloadStage(
      randomBytes(16).toString("hex"),
      { pid: process.pid, processStart },
    );
    const intent = downloadIntentFor(manifest, download);
    const directory = downloadDirectory(download.id);
    // Bind allocation and the original process before any request or extraction.
    // A crash can reconcile this exact directory without touching an older one.
    try {
      if (await lstatOrNull(pendingDownloadFile)) return stagingUnknown();
      const allocated = createHash("sha256")
        .update(recordBytes(intent))
        .digest("hex");
      await writeRecord(
        pendingDownloadFile,
        intent,
        undefined,
        undefined,
        publishLocal(allocated, "-", "-"),
      );
      await fs.mkdir(directory, { mode: 0o700 });
      await canonicalOwnedDirectory(directory, true);
      const metadata = await fs.lstat(directory, { bigint: true });
      download.identity = stageIdentityOf(metadata);
      await writeRecord(pendingDownloadFile, intent, undefined, allocated);
      rememberStage(download.id, intent);
      await selectDownload(download.id);
    } catch (error) {
      // A partial allocation lacks an identity. Leave it for reconciliation,
      // including EEXIST where this request never created the directory.
      try {
        if (createdStages.has(download.id))
          await finishDownloadStage(download, true);
        else if (await lstatOrNull(pendingDownloadFile))
          return stagingUnknown();
      } catch {
        return stagingUnknown();
      }
      return known(
        downloadFailureCode(
          diskFull(error) ? "disk_full" : "stage_unavailable",
        ),
      );
    }
    if (downloadsCancelled) {
      // No request or extraction has begun. Do not revive a cancelled lifetime
      // by replacing its transport after Quit raced durable allocation.
      await finishDownloadStage(download, true);
      return known("UPDATE_DOWNLOAD_CANCELLED");
    }
    let downloaded: Awaited<ReturnType<typeof produce>>;
    try {
      downloaded = await produce(async (handle, expectedManifest) => {
        // Native verification may have its own child lifetime. A lost
        // result must not be treated as an interrupted import.
        download.phase = "verifying";
        try {
          const previous = createdStages.get(download.id);
          if (!previous) throw new Error("UPDATE_STAGING_OUTCOME_UNKNOWN");
          await writeRecord(pendingDownloadFile, intent, undefined, previous);
          rememberStage(download.id, intent);
        } catch (error) {
          // The verifier was never called: a known failure of this download.
          const full = diskFull(error);
          return {
            ok: false,
            kind: full ? "disk_full" : "stage_unavailable",
            reason: full ? "disk_full" : "private_state",
            certainty: "known",
          };
        }
        const checked = await transport.verifyPackage(handle, expectedManifest);
        if (transportUnknown(checked)) transportOutcomeUnknown = true;
        return checked;
      });
    } catch {
      return stagingUnknown();
    }
    if (transportOutcomeUnknown) return stagingUnknown();
    if (!downloaded.ok) {
      if (stagedDownloadHandle !== null) {
        try {
          await verifier.discard(stagedDownloadHandle);
          const cleanup = await transport.discard(stagedDownloadHandle);
          if (!cleanup.ok) throw new Error("UPDATE_STAGE_CLEANUP_UNKNOWN");
          stagedDownloadHandle = null;
        } catch {
          return stagingUnknown();
        }
      }
      // A known failed request has drained all its native work: the producer
      // returned a result (an unknown or lost one returned above) and any
      // staged extraction was discarded. That is the settlement proof.
      await finishDownloadStage(download, true);
      return known(downloadFailureCode(downloaded.code), downloaded.retryAt);
    }
    verified = downloaded.value;
    return {
      ok: true,
      update: { handle: verified.handle, manifest },
    };
  };

  // Recovery from the durable records behind a closed app, which has no engine to
  // do it. `stopAfterPreparation` runs only as far as the unfinished-copy
  // reconciliation, which a standing cleanup fence must not keep from running.
  const recoverFromRecords = async (
    stopAfterPreparation: boolean,
  ): ReturnType<InstalledUpdaterPorts["recover"]> => {
    // Presence, not content, decides each fence: a record holding JSON null is
    // present and invalid, and keeps recovery fenced like a corrupt one.
    let downloadRaw: unknown;
    let downloadDigest: string | null = null;
    let pending: z.infer<typeof RestoreIntent> | null;
    let raw: unknown;
    try {
      if (
        (await lstatOrNull(path.join(root, ".ready-exchange"))) ||
        (await lstatOrNull(path.join(root, ".retiring-interrupted")))
      )
        return stagingUnknown();
      if (await lstatOrNull(root)) {
        for await (const entry of await fs.opendir(root)) {
          if (entry.name.startsWith(".retiring-record-"))
            return stagingUnknown();
        }
      }
      downloadRaw = await readDownloadPending(
        pendingDownloadFile,
        (file) =>
          readRecord(file, true, (digest) => {
            downloadDigest = digest;
          }),
        recordAbsent,
      );
      pending = await readRestoreIntent(restoreFile, readRecord, recordAbsent);
      raw = await readReadyRecord(readyFile, readReady, recordAbsent);
    } catch (error) {
      // Keep the classified code: the updater would otherwise collapse it
      // into the generic recovery-unavailable outcome.
      if (error instanceof Error && error.message === "UPDATE_RECORD_INVALID")
        return known("UPDATE_RECORD_INVALID");
      throw error;
    }
    let downloadIntent =
      downloadRaw === null ? null : DownloadIntent.parse(downloadRaw);
    const fromReady = raw !== null;
    let interruptedDownload = false;
    const downloadRecovery = downloadRecoveryAtStartup({
      hasIntent: downloadIntent !== null,
      fromReady,
      restorePending: pending !== null,
    });
    if (downloadRecovery === "restore_unknown")
      return known("UPDATE_RESTORE_OUTCOME_UNKNOWN");
    if (downloadRecovery === "reconcile") {
      try {
        if (downloadDigest === null)
          throw new Error("UPDATE_DOWNLOAD_STAGE_CHANGED");
        await reconcileInterruptedDownload(downloadIntent!, downloadDigest);
      } catch (error) {
        // These say why the stage was kept, and each is its own unknown
        // outcome; every other failure is the generic staging one.
        return known(
          error instanceof Error && STAGE_OUTCOME_CODES.has(error.message)
            ? error.message
            : "UPDATE_STAGING_OUTCOME_UNKNOWN",
        );
      }
      downloadIntent = null;
      interruptedDownload = true;
    }
    const previous = fromReady ? null : await readRecord(receiptFile);
    if (raw === null && previous === null) {
      const empty = emptyRecoveryOutcome({
        restorePending: pending !== null,
        interruptedDownload,
      });
      return empty === "restore_unknown"
        ? known("UPDATE_RESTORE_OUTCOME_UNKNOWN")
        : empty === "download_interrupted"
          ? {
              ok: false,
              code: "UPDATE_DOWNLOAD_INTERRUPTED",
              recoveryRequired: false,
            }
          : { ok: true, update: null };
    }
    retained = fromReady
      ? Retained.parse(raw)
      : Retained.parse(retainedFromReceipt(SavedReceipt.parse(previous)));
    try {
      for (const op of [
        retained.operation,
        retained.preparation,
        pending?.operation,
      ])
        if (op) await verifyBinding(op);
    } catch {
      return known("UPDATE_SLOT_BINDING_UNCONFIRMED");
    }
    await selectDownload(retained.downloadId);
    const parsed = parseRetainedGithubReleaseManifest(retained);
    if (!parsed.ok) return known("UPDATE_RETAINED_MANIFEST_INVALID");
    const executionOperation =
      retained.operation ?? retained.preparation ?? pending?.operation;
    if (executionOperation) {
      if (receiptTargetMismatch(executionOperation, parsed.value))
        return known("UPDATE_RECOVERY_IDENTITY_MISMATCH");
      if (
        ![executionOperation.source, executionOperation.target].some(
          (value) =>
            value.buildId === options.build.buildId &&
            value.version === options.build.version,
        )
      )
        return known("UPDATE_RECOVERY_IDENTITY_MISMATCH");
    }

    if (
      downloadIntent &&
      downloadIntentConflicts(downloadIntent, retained, parsed.value)
    )
      return known("UPDATE_STAGING_OUTCOME_UNKNOWN");
    if (pending?.notStartedAt) {
      const current = await readBuild(slot);
      if (
        restoreNotStartedMismatch({
          pendingOperation: pending.operation,
          retainedOperation: retained.operation,
          notStartedAt: pending.notStartedAt,
          current,
          running: options.build,
        }) ||
        (await readJournal(pending.operation)).phase !== pending.priorPhase
      )
        return known("UPDATE_RECOVERY_IDENTITY_MISMATCH");
      await clearRestoreIntent();
      pending = null;
    }
    if (retained.preparation) {
      const op = retained.preparation;
      const current = await readBuild(slot);
      if (
        preparationUnreconciled({
          fromReady,
          restorePending: pending !== null,
          retained,
          current,
          running: options.build,
          preparation: op,
          manifestTarget: manifestTarget(parsed.value),
        }) ||
        (await readRecord(path.join(root, op.operationId, "journal.json"))) !==
          null
      )
        return known("UPDATE_PREPARATION_UNRECONCILED");
      const expected = readyDigest;
      if (!expected) return known("UPDATE_PREPARATION_UNRECONCILED");
      try {
        await requireCopyAbsent(op);
      } catch {
        return known("UPDATE_PREPARATION_UNRECONCILED");
      }
      retained = {
        ...retained,
        preparation: undefined,
        stagedIdentity: undefined,
      };
      await writeReady(undefined, expected);
    }
    // The startup fence settles after this point has run, not before it.
    if (stopAfterPreparation) return { ok: true as const, update: null };
    if (retained.operation) {
      const op = retained.operation;
      if (pending && !sameOperation(pending.operation, op))
        return known("UPDATE_OPERATION_IDENTITY_MISMATCH");
      const journalFile = path.join(root, op.operationId, "journal.json");
      const readStartupJournal = () =>
        readStartupOperationJournal(root, op, installLocation);
      const journal = await readStartupJournal();
      // A restore owns a distinct helper. Its exit is required even when the
      // original apply helper has long since ended. No phase-based shortcut.
      const helper = await observeInstalledHelper(
        pending ? pending.helper : retained.helper,
      );
      const current = await readBuild(slot);
      const decision = installedUpdateStartupDecision({
        phase: journal?.phase ?? null,
        helper: startupHelperState(helper),
        installed: current,
        running: options.build,
        operation: op,
      });
      const settlement = startupSettlement({ decision, helper });
      if (!settlement.ok) return known(settlement.code);
      if (
        pending &&
        restoreExitWitnessApplies({
          pending,
          journalPhase: journal?.phase,
          current,
        })
      )
        await writeRecord(
          path.join(root, op.operationId, "restore-exit.json"),
          restoreExitRecord(pending, op),
        );
      // The sole settlement writer. Recheck exact content, phase and helper
      // before publishing. Subsequent lifetimes make the identical decision;
      // they never re-open an operation because a companion is damaged.
      if (
        !sameBuild(await readBuild(slot), current) ||
        (await readStartupJournal())?.phase !== journal?.phase ||
        !(await originalHelperEnded(pending ?? retained))
      )
        return known("UPDATE_RECOVERY_IDENTITY_MISMATCH");
      try {
        await archivePreviousReceipt(root, receiptFile, op);
      } catch {
        // History retention is best-effort. Settlement still depends on the
        // actual operation, helper and installed-build checks above.
        console.warn("Previous update receipt could not be archived.");
      }
      const settledPhase = settlement.phase;
      if (journal?.phase !== settledPhase)
        await writeRecord(
          journalFile,
          settledJournal(journal, op, settledPhase),
        );
      if (settledPhase !== "completed") declinedBuildId = op.target.buildId;
      // The settled journal and installed content establish that this
      // operation no longer needs its archive. Reconcile a prior truncation
      // through the same private handle before acknowledging reclamation.
      if (!retained.archiveReleased) {
        const reclaimed = await transport.reclaimRetained(
          retained.handle,
          parsed.value,
        );
        if (!reclaimed.ok) return known("UPDATE_ARCHIVE_CLEANUP_UNCONFIRMED");
        retained = { ...retained, archiveReleased: true };
      }
      // A settled receipt is historical evidence. Re-observing the same
      // operation must not replace its timestamp or bytes on every launch.
      // Write only when settling new evidence or when archive reclamation
      // changed the retained record; pending work keeps its existing path.
      if (retained.stagedIdentity)
        retained = { ...retained, stagedIdentity: undefined };
      const saved = previous === null ? null : SavedReceipt.parse(previous);
      const unchangedReceipt = settledReceiptUnchanged({
        fromReady,
        restorePending: pending !== null,
        saved,
        retained,
        phase: settledPhase,
        runningBuildId: options.build.buildId,
      });
      if (unchangedReceipt) {
        // A concurrent replacement is not the historical record we just
        // verified; do not silently accept it as an unchanged settlement.
        if (
          JSON.stringify(await readRecord(receiptFile)) !==
          JSON.stringify(previous)
        )
          return known("UPDATE_RECOVERY_IDENTITY_MISMATCH");
      } else
        await writeRecord(
          receiptFile,
          settledReceiptRecord(
            retained,
            new Date().toISOString(),
            settledPhase,
            options.build.buildId,
          ),
        );
      if (fromReady) await fs.unlink(readyFile);
      if (pending) await fs.unlink(restoreFile);
      const failedApply = applyRolledBack({
        fromReady,
        restorePending: pending !== null,
        current,
        source: op.source,
      });
      retained = null;
      if (failedApply)
        return {
          ok: false,
          code: "UPDATE_ROLLED_BACK",
          recoveryRequired: false,
        };
      return { ok: true, update: null };
    }
    if (pending) return known("UPDATE_RESTORE_OUTCOME_UNKNOWN");
    let current: z.infer<typeof AcceptedBuild>;
    try {
      current = await readAcceptedSource();
    } catch {
      return known("UPDATE_SOURCE_IDENTITY_UNCONFIRMED");
    }
    if (!runsAsBuild(current, options.build))
      return known("UPDATE_SOURCE_IDENTITY_MISMATCH");
    // A ready-only download can have been installed manually, or superseded
    // by a later authenticated build. Pending download, helper, preparation
    // and operation records remain subject to their existing recovery paths.
    const retainedOrder = compareReleaseVersions(
      parsed.value.version,
      options.build.version,
    );
    const relation = retainedBuildRelation({
      order: retainedOrder,
      manifest: parsed.value,
      running: {
        buildVersion: options.build.buildVersion!,
        buildId: options.build.buildId,
        sourceCommit: options.build.sourceCommit,
        sourceTreeDigest: options.build.sourceTreeDigest,
      },
      installedDigest: current.digest,
    });
    if (
      retainedReadyReclaimable({
        fromReady,
        retained,
        hasDownloadIntent: downloadIntent !== null,
        repository: parsed.value.repository,
        channel: parsed.value.channel,
        expectedChannel: adoptionChannel(options.build),
        relation,
      })
    ) {
      const reclaimed = await transport.reclaimRetained(
        retained.handle,
        parsed.value,
      );
      if (!reclaimed.ok) return known("UPDATE_ARCHIVE_CLEANUP_UNCONFIRMED");
      await fs.unlink(readyFile);
      retained = null;
      return { ok: true, update: null };
    }
    if (
      !isIncreasingUpdate(
        parsed.value,
        current.version,
        options.build.buildVersion!,
      )
    )
      return known("UPDATE_RETAINED_VERSION_MISMATCH");
    // This supervisor did not create an earlier producer's intent. Only the
    // normal engine can settle the pair under its recovery claim.
    if (downloadIntent) return known("UPDATE_STAGING_OUTCOME_UNKNOWN");
    const check = await verifyKept(retained.handle, parsed.value);
    const verification = classifyPackageVerification(check, check.matches);
    if (verification !== "verified")
      return known(verificationRefusalCode(verification));
    if (!(await discardVerifiedStage(retained.handle)))
      return known("UPDATE_STAGING_OUTCOME_UNKNOWN");
    return {
      ok: true,
      update: {
        handle: retained.handle,
        manifest: parsed.value,
        ...(retained.notes ? { notes: retained.notes } : {}),
      },
    };
  };

  // The supervised route judges no extraction, so it never lifts the cleanup
  // fence: that is left to the engine of the next ordinary start. A present record
  // the strict reader refuses (JSON null, a repeated key, invalid UTF-8, a
  // byte-order mark) is classified as such, whichever record it was: the updater
  // would otherwise collapse the throw into the generic recovery-unavailable
  // outcome.
  const recoverWithoutEngine: InstalledUpdaterPorts["recover"] = async () => {
    try {
      let fenced = true;
      try {
        fenced =
          (await readCleanupMarker(cleanupFile, readRecord, recordAbsent)) !==
          null;
      } finally {
        // An unfinished copy goes behind the fence too.
        if (fenced) {
          await recoverFromRecords(true).catch(() => undefined);
          retained = null;
        }
      }
      if (!fenced) return await recoverFromRecords(false);
      return known("UPDATE_STAGING_OUTCOME_UNKNOWN");
    } catch (error) {
      const code = invalidRecordCode(error);
      if (code !== null) return known(code);
      throw error;
    }
  };
  // Go reads the records and ends what an earlier process left. It asks for the
  // accepted source only when its answer depends on it.
  const settleByEngine = async (
    owner: UpdateDelivery,
  ): ReturnType<InstalledUpdaterPorts["recover"]> => {
    const running = {
      slot,
      version: options.build.version,
      buildVersion: options.build.buildVersion!,
      buildId: options.build.buildId,
      sourceCommit: options.build.sourceCommit,
      sourceTreeDigest: options.build.sourceTreeDigest,
      channel: releaseChannel(options.build.updateChannel),
    };
    let settled = await owner.settle(running);
    if (settled.ok && settled.value.outcome === "source") {
      const digest = await readAcceptedSource().then(
        (accepted) => accepted.digest,
        () => undefined,
      );
      const image = await deliveryImage().catch(() => undefined);
      settled = await owner.settle({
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
  // under way, waits for its end, and none begins after it. A supervised runtime
  // is a repair tool, and a private launch runs from an operation directory
  // itself; neither removes anything.
  let imagesAsked = false;
  let imagesFenced = false;
  // Until a call has answered, what it began may still be removing.
  let imagesUnanswered = false;
  const releaseImages = async (owner: UpdateDelivery, codexConfig: string) => {
    let digest: string | undefined;
    for (let more = true; more && !imagesFenced;) {
      imagesUnanswered = true;
      const swept = await owner.sweep({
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
    const recovered = await (delivery
      ? settleByEngine(delivery)
      : recoverWithoutEngine());
    if (
      (recovered.ok || recovered.recoveryRequired === false) &&
      !imagesAsked &&
      !supervised &&
      origin?.kind !== "private-launch" &&
      delivery &&
      options.codexConfig !== undefined
    ) {
      imagesAsked = true;
      // Nothing waits for it, and a failure is left for the next start.
      void releaseImages(delivery, options.codexConfig).catch(
        (error: unknown) => console.warn(`App images kept: ${String(error)}`),
      );
    }
    return recovered;
  };

  const updaterPorts: InstalledUpdaterPorts = {
    cancelPending: () => {
      downloadsCancelled = true;
      transport.cancelPending();
      delivery?.cancel();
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
      // The supervised route brings its archive along and looks for none.
      if (!delivery) throw new Error("the supervised route looks for none");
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
      if (!delivery || !candidate) return known("UPDATE_CANDIDATE_MISSING");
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
    ...(localArchive
      ? {
          prepareLocal: async () => {
            if (
              supervised?.replaceReady &&
              !(await observeSupervisedReadyUpdate(
                options.userData,
                supervised.replaceReady,
              ))
            )
              return known("UPDATE_ORIGINAL_READY_CHANGED");
            const manifest = localArchive.manifest;
            if (
              !manifest ||
              manifest.channel !== releaseChannel(options.build.updateChannel)
            )
              return known("UPDATE_LOCAL_MANIFEST_INVALID");
            let current: z.infer<typeof AcceptedBuild>;
            try {
              current = await readAcceptedSource();
            } catch {
              return known("UPDATE_SOURCE_IDENTITY_UNCONFIRMED");
            }
            if (!runsAsBuild(current, options.build))
              return known("UPDATE_SOURCE_IDENTITY_MISMATCH");
            if (
              !isIncreasingUpdate(
                manifest,
                current.version,
                options.build.buildVersion!,
              )
            )
              return known("UPDATE_LOCAL_VERSION_MISMATCH");
            if (options.goCoreArtifact === undefined)
              return known("UPDATE_HELPER_GO_CORE_REQUIRED");
            return stageSelectedUpdate(manifest, async (verifyPackage) => {
              const imported = await transport.importLocal(
                localArchive.path,
                manifest,
              );
              if (!imported.ok) {
                if (imported.certainty === "unknown")
                  transportOutcomeUnknown = true;
                return { ok: false, code: imported.kind };
              }
              const archive = imported.value;
              stagedDownloadHandle = archive.handle;
              if (
                archive.size !== manifest.archiveSize ||
                archive.sha256 !== manifest.archiveSha256
              )
                return { ok: false, code: "checksum_mismatch" };
              const checked = await verifyPackage(archive.handle, manifest);
              if (!checked.ok) return { ok: false, code: checked.kind };
              if (!packageMatchesRelease(checked.value.identity, manifest))
                return { ok: false, code: "package_mismatch" };
              return {
                ok: true,
                value: { handle: archive.handle, ...checked.value },
              };
            });
          },
        }
      : {}),
    retain: async (update: ReadyUpdate) => {
      if (
        supervised?.replaceReady &&
        !(await observeSupervisedReadyUpdate(
          options.userData,
          supervised.replaceReady,
        ))
      )
        throw new Error("UPDATE_ORIGINAL_READY_CHANGED");
      // Later retains the archive, not an extra expanded application. Restart
      // re-verifies the same archive before copying it to the helper's stage.
      retained = {
        schema: "farol.ready-update/1",
        ...update,
        operation: null,
        ...(downloadId === undefined ? {} : { downloadId }),
      };
      if (delivery) {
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
      }
      try {
        const pending = downloadId && createdStages.get(downloadId);
        if (!pending) throw new Error("UPDATE_STAGING_OUTCOME_UNKNOWN");
        await writeReady(
          undefined,
          supervised?.replaceReady?.recordSha256,
          pending,
        );
      } catch (error) {
        // A lost acknowledgment may have committed ready.json. Keep that archive
        // for startup reconciliation; do not reclaim it as a failed write.
        // A present ready.json, even one that is null or unreadable, may be
        // the committed record: only a verified absence reclaims the archive.
        // The commit is unknown, never a success or a retryable failure: it
        // is returned, not thrown, so the caller publishes it as itself. That
        // holds for every readback that cannot show the write did not happen:
        // a present record that is null, malformed, replaced or changed while
        // read (UPDATE_RECORD_INVALID, UPDATE_RECORD_CHANGED) and a read that
        // fails outright (an I/O error), as well as a readable committed one.
        const commitUnknown = {
          ok: false as const,
          code: "UPDATE_READY_COMMIT_UNKNOWN",
          recoveryRequired: true,
        };
        if (
          error instanceof Error &&
          error.message === "UPDATE_SLOT_BINDING_UNCONFIRMED"
        )
          return commitUnknown;
        let committed: unknown;
        try {
          committed = await readReadyRecord(
            readyFile,
            readRecord,
            recordAbsent,
          );
        } catch {
          return commitUnknown;
        }
        if (committed !== null) return commitUnknown;
        const pending = DownloadIntent.parse(
          await readRecord(pendingDownloadFile),
        );
        if (
          pending.buildId !== update.manifest.buildId ||
          pending.archiveSha256 !== update.manifest.archiveSha256
        )
          throw new Error("UPDATE_STAGING_OUTCOME_UNKNOWN");
        if (!(await discardVerifiedStage(update.handle)))
          throw new Error("UPDATE_STAGING_OUTCOME_UNKNOWN");
        const cleanup = await transport.discard(update.handle);
        if (!cleanup.ok) throw new Error("UPDATE_STAGING_OUTCOME_UNKNOWN");
        // The verified stage's extraction was just discarded and its archive
        // released above: this lifetime's own call has settled.
        if (!pending.download)
          throw new Error("UPDATE_STAGING_OUTCOME_UNKNOWN");
        await finishDownloadStage(pending.download, true);
        stagedDownloadHandle = null;
        retained = null;
        return known(
          diskFull(error) ? "UPDATE_DISK_FULL" : "UPDATE_READY_PERSIST_FAILED",
        );
      }
      if (!(await discardVerifiedStage(update.handle)))
        throw new Error("UPDATE_STAGING_OUTCOME_UNKNOWN");
      const pending = DownloadIntent.parse(
        await readRecord(pendingDownloadFile),
      );
      if (
        !pending.download ||
        pending.download.id !== downloadId ||
        !readyDigest
      )
        throw new Error("UPDATE_STAGING_OUTCOME_UNKNOWN");
      await finishDownloadStage(pending.download, true, readyDigest);
      return undefined;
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
      operationActive: !!operation,
      retainedOperation: !!retained?.operation,
      retainedPreparation: !!retained?.preparation,
      packageReady: !!retained && retained.handle === update.handle,
      goCoreRequired: options.goCoreArtifact === undefined,
      supervised: !!supervised,
      lifetimeAvailable: () => !!options.helperLifetime?.available(),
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
    let bindingPublicationUnknown = false;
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
      if (
        imagesUnanswered &&
        delivery &&
        !(await wait(() => delivery.endSweep()))
      )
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
        const processStart =
          supervised?.predecessor.processStart ??
          (await wait(() => captureInstalledProcessStart(process.pid)));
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
        verified = {
          handle: update.handle,
          stagedAppPath: check.stagedAppPath,
        };
        const localBundle =
          !delivery && check.stagedAppPath
            ? await wait(() => fs.lstat(check.stagedAppPath!, { bigint: true }))
            : null;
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
        if (delivery) {
          await wait(() => captureHelperImage(source, ensureActive));
        } else {
          // Only the standalone local archive needs a separate publisher.
          ensureActive();
          await wait(() => fs.mkdir(operationRoot, { mode: 0o700 }));
          keepAdmission = true;
          bindingPublicationUnknown = true;
          await wait(async () =>
            publishInstalledOperationBinding(
              await selectBindingHelper(source, ensureActive),
              preparing,
              installLocation,
              ensureActive,
            ),
          );
          bindingPublicationUnknown = false;
          keepAdmission = priorAdmission;
        }
        // Record allocation before staging. This phase proves no helper was
        // dispatched; startup may reconcile only this exact unfinished copy.
        ensureActive();
        if (quitContext) keepAdmission = true;
        const offeredRecord = readyDigest;
        retained = { ...retained, preparation: preparing };
        if (delivery) {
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
        } else {
          keepAdmission = true;
          if (!offeredRecord) throw new Error("UPDATE_ORIGINAL_READY_CHANGED");
          const metadata = localBundle;
          if (
            !metadata ||
            !metadata.isDirectory() ||
            (metadata.mode & 0o722n) !== 0o700n ||
            Number(metadata.uid) !== process.getuid?.()
          )
            throw new Error("UPDATE_PREPARATION_UNRECONCILED");
          retained = { ...retained, stagedIdentity: stageIdentityOf(metadata) };
          await wait(() => writeReady(ensureActive, offeredRecord));
        }
        // Staging may take long enough for the record to change. Give up
        // only the preparation written above, even after a lost reply.
        const undoPreparation = async () => {
          if (!retained?.preparation)
            throw new Error("UPDATE_PREPARATION_UNRECONCILED");
          if (!delivery) throw new Error("UPDATE_PREPARATION_UNRECONCILED");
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
        if (!delivery) {
          if (quitContext)
            await wait(() =>
              writeRecord(
                cleanupFile,
                cleanupMarkerFor(update.handle, operationRoot),
                ensureActive,
              ),
            );
          const sourcePath = verified?.stagedAppPath;
          if (!sourcePath) throw new Error("UPDATE_PREPARATION_UNRECONCILED");
          const record = readyDigest;
          if (!record || !retained.stagedIdentity)
            throw new Error("UPDATE_PREPARATION_UNRECONCILED");
          preparationUnanswered = true;
          await wait(async () =>
            placeVerifiedUpdate(
              await selectBindingHelper(source, ensureActive),
              preparing,
              installLocation,
              ensureActive,
              sourcePath,
              record,
            ),
          );
          ensureActive();
          preparationUnanswered = false;
          if (
            !(await wait(() =>
              discardVerifiedStage(update.handle, ensureActive),
            ))
          )
            return {
              status: "unknown",
              code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
            };
          // The existing cleanup fence keeps fresh owners from reclaiming a
          // still-running copy after this owner times out. Clear only after its
          // actual completion and staging cleanup are known.
          if (quitContext) await wait(() => fs.unlink(cleanupFile));
        }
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
        // Rechecking the browser may yield long enough for an identical
        // directory to replace the application the engine prepared.
        const proof = retained.stagedIdentity;
        {
          keepAdmission = true;
          const observed = await wait(() =>
            (options.physicalFiles ?? fs).lstat(
              path.join(operationRoot, "staged.app"),
              { bigint: true },
            ),
          );
          if (
            !proof ||
            !observed.isDirectory() ||
            (observed.mode & 0o722n) !== 0o700n ||
            Number(observed.uid) !== process.getuid?.() ||
            downloadStageIdentityChanged(observed, proof)
          )
            return {
              status: "unknown",
              code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
            };
        }
        // A successful browser recheck does not admit a replacement record.
        // Leave the stage intact for its actual owner.
        if (!(await wait(readyUnchanged))) {
          keepAdmission = true;
          return { status: "unknown", code: "UPDATE_STAGING_OUTCOME_UNKNOWN" };
        }
        // Durable dispatch intent precedes launch. A failed commit may already
        // have persisted dispatch, so keep admission even when its sync fails.
        keepAdmission = true;
        // A crash before PID publication must leave recovery the same witness.
        retained = {
          ...retained,
          preparation: undefined,
          operation: preparing,
        };
        if (delivery) {
          const record = readyDigest;
          readyDigest = null;
          preparationUnanswered = true;
          if (!record) throw new Error("UPDATE_ORIGINAL_READY_CHANGED");
          const intent = await wait(() =>
            delivery.dispatchIntent({
              slot,
              version: source.version,
              buildId: source.buildId,
              operationId,
              record,
            }),
          );
          if (!intent.ok) throw new Error(intent.code);
          readyDigest = intent.value.record;
          if (!(await wait(readyUnchanged)))
            throw new Error("UPDATE_ORIGINAL_READY_CHANGED");
          preparationUnanswered = false;
        } else {
          const expected = readyDigest;
          if (!expected) throw new Error("UPDATE_ORIGINAL_READY_CHANGED");
          await wait(() => writeReady(ensureActive, expected));
        }
        let previous = readyDigest;
        const helper = await wait(() =>
          selectUpdateHelper(source, ensureActive),
        );
        if (
          !previous ||
          !(await wait(readyUnchanged)) ||
          previous !== readyDigest
        )
          return { status: "unknown", code: "UPDATE_STAGING_OUTCOME_UNKNOWN" };
        const writeHandoff = async () => {
          const expected = previous;
          if (!expected || expected !== readyDigest)
            throw new Error("UPDATE_ORIGINAL_READY_CHANGED");
          if (delivery) {
            const child = retained?.helper;
            if (!child) throw new Error("UPDATE_HELPER_IDENTITY_UNKNOWN");
            readyDigest = null;
            const result = await wait(() =>
              delivery.recordSpawn({
                slot,
                version: source.version,
                buildId: source.buildId,
                operationId,
                record: expected,
                pid: String(child.pid),
                ...(child.processStart === null
                  ? {}
                  : { processStart: child.processStart }),
              }),
            );
            ensureActive();
            if (!result.ok) throw new Error(result.code);
            previous = readyDigest = result.value.record;
          } else {
            previous = await wait(() => writeReady(ensureActive, expected));
          }
          if (previous !== readyDigest || !(await wait(readyUnchanged)))
            throw new Error("UPDATE_ORIGINAL_READY_CHANGED");
        };
        const handoff = await wait(() =>
          startInstalledUpdateHelper(
            helper,
            applyRequest({
              installLocation,
              operationId,
              ...(proof ? { stagedIdentity: proof } : {}),
              source,
              target,
              ...(supervised
                ? { supervisedPredecessor: supervised.predecessor }
                : {}),
              quitApply: !!quitContext,
              ownPid: process.pid,
              processStart,
              ...(options.relaunchPresentation
                ? { presentation: options.relaunchPresentation }
                : {}),
            }),
            {
              ...(!supervised && options.helperLifetime
                ? { lifetime: options.helperLifetime }
                : {}),
              ...(supervised ? { promotionLease: supervised.transfer } : {}),
              ...(quitContext
                ? {
                    // Native launcher preflight must consume the same absolute
                    // fence; a relative readiness timer starts too late.
                    deadlineAt: quitContext.deadlineAt,
                    canStartEffect: () => {
                      try {
                        ensureActive();
                        return true;
                      } catch {
                        return false;
                      }
                    },
                    readinessTimeoutMs: readinessTimeoutMs(
                      Date.now(),
                      quitContext.deadlineAt,
                    ),
                  }
                : {}),
              beforeRequest: async () => {
                if (
                  !previous ||
                  previous !== readyDigest ||
                  !(await readyUnchanged()) ||
                  previous !== readyDigest
                )
                  throw new Error("UPDATE_ORIGINAL_READY_CHANGED");
                ensureActive();
              },
              recordSpawn: async (spawned) => {
                operation = spawned;
                // The external supervisor must retain this original child even
                // if recording or measuring its identity subsequently fails.
                supervised?.observeHelper(spawned);
                ensureActive();
                if (spawned.pid === null)
                  throw new Error("UPDATE_HELPER_IDENTITY_UNKNOWN");
                // Record before helper code or request bytes are sent, then enrich
                // with start time. A failed observation preserves the actual PID.
                retained = {
                  ...retained!,
                  helper: { pid: spawned.pid, processStart: null },
                };
                await writeHandoff();
                retained = {
                  ...retained,
                  helper: {
                    pid: spawned.pid,
                    processStart: await wait(() =>
                      captureInstalledProcessStart(spawned.pid!),
                    ),
                  },
                };
                await writeHandoff();
              },
            },
          ).then((handoff) => {
            operation = handoff.operation;
            return handoff;
          }),
        );
        operation = handoff.operation;
        if (
          (handoff.status === "not_started" || handoff.status === "refused") &&
          (await wait(() => confirmedNoEffect(handoff)))
        ) {
          if (
            (await wait(() =>
              readRecord(path.join(operationRoot, "journal.json")),
            )) !== null ||
            !sameBuild(await wait(() => readBuild(slot, ensureActive)), source)
          )
            return { status: "unknown", code: "UPDATE_HANDOFF_UNKNOWN" };
          const record = previous;
          if (
            !record ||
            record !== readyDigest ||
            !(await wait(readyUnchanged)) ||
            (delivery &&
              (handoff.status === "refused"
                ? !retained.helper?.processStart ||
                  retained.helper.pid !== handoff.operation.pid ||
                  retained.helper.pid <= 1
                : retained.helper != null))
          )
            return {
              status: "unknown",
              code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
            };
          await wait(() =>
            writeRecord(
              path.join(root, `${operationId}-refusal.json`),
              applyRefusalRecord(preparing, handoff.reason),
              ensureActive,
            ),
          );
          if (delivery) {
            // Only the owner holding the update root may reclaim the witnessed bundle.
            preparationUnanswered = true;
            readyDigest = null;
            const undone = await wait(() =>
              delivery.withdrawRefusal({
                slot,
                version: source.version,
                buildId: source.buildId,
                operationId,
                record,
                status: handoff.status,
                reason: handoff.reason,
              }),
            );
            if (!undone.ok) throw new Error(undone.code);
            readyDigest = undone.value.record;
            if (!(await wait(readyUnchanged)))
              throw new Error("UPDATE_ORIGINAL_READY_CHANGED");
            retained = {
              ...retained,
              operation: null,
              helper: null,
              preparation: undefined,
              stagedIdentity: undefined,
            };
            preparationUnanswered = false;
          } else {
            // No descriptor-backed removal is available until the next engine owner
            // starts, so the copy stays. A named process proves its own end there.
            // One that never started has nothing to name, and as a dispatch would
            // hold the app closed until the Mac restarts: it is a preparation again.
            if (handoff.status === "not_started") {
              retained = {
                ...retained,
                operation: null,
                helper: null,
                preparation: preparing,
              };
              await wait(() => writeReady(ensureActive, record));
            }
            return {
              status: "unknown",
              code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
            };
          }
          operation = null;
          keepAdmission = false;
          return {
            status: "blocked",
            code: helperNoEffectCode(handoff.status),
          };
        }
        // Keep the same operation observable even on an uncertain ACK. No substitute helper.
        void operation.completion.then((result) => {
          process.stderr.write(
            `farol-update-helper ${JSON.stringify({ operationId, code: result.code, phase: result.terminal?.phase ?? "unknown" })}\n`,
          );
        });
        if (!handoffAdmitted(handoff, !!supervised))
          return unadmittedHandoff(handoff.status);
        ensureActive();
        if (!supervised && !quitContext) options.quit();
        return { status: "accepted" };
      } catch {
        if (preparationUnanswered && !delivery && supervised && verified) {
          await verifier.abandon(verified.handle).catch(() => undefined);
          verified = null;
        }
        if (preparationUnanswered && quitContext && expired())
          return quitFailureHandoff(true);
        if (preparationUnanswered)
          return { status: "unknown", code: "UPDATE_STAGING_OUTCOME_UNKNOWN" };
        if (bindingPublicationUnknown)
          return { status: "unknown", code: "UPDATE_SLOT_BINDING_UNCONFIRMED" };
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
