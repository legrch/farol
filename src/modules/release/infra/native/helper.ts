import { spawn, execFile } from "node:child_process";
import { constants } from "node:fs";
import fs from "node:fs/promises";
import os from "node:os";
import type { Readable, Writable } from "node:stream";
import path from "node:path";
import { promisify } from "node:util";
import { atDeadline, wallClock } from "../../../../pkg/deadline/deadline";
import {
  CONTINUE_SCHEMA,
  MAX_CHANNEL_BYTES,
  correlation,
  parseHandoff,
  parseTerminal,
  type InstalledUpdateCompletion,
  type InstalledUpdateHandoff,
} from "./handoff";
import {
  assertInput,
  sha,
  validInode,
  type InstalledAppLocation,
  type InstalledUpdateFields,
  type InstalledUpdateRequest,
  type PromotionLeaseTransfer,
} from "./request";
import {
  installedSlotBindingBytes,
  type InstalledBoundOperation,
} from "./binding";

export type {
  AcceptedInstalledBuild,
  ConfirmedClosedPredecessor,
  InstalledAppLocation,
  InstalledUpdateInode,
  InstalledUpdateRequest,
  PromotionLeaseTransfer,
} from "./request";
export type {
  InstalledUpdateCompletion,
  InstalledUpdateHandoff,
} from "./handoff";
export {
  INSTALLED_SLOT_BINDING_FILE,
  installedSlotBindingBytes,
  type InstalledBoundOperation,
} from "./binding";

const APP_NAME = "Farol.app";
const execFileAsync = promisify(execFile);

/** Private host custody; no updater lease, authority or renderer input. */
export interface InstalledHelperLifetime {
  available(): boolean;
  retain(
    request: InstalledUpdateRequest,
    helper: Readonly<{ pid: number; processStart: string }>,
    deadlineAt: number,
  ): Promise<void>;
}

/** Capture once while the exact installed app process is still alive. */
export async function captureInstalledProcessStart(
  pid: number,
): Promise<string> {
  if (!Number.isSafeInteger(pid) || pid <= 1)
    throw new Error("INSTALLED_UPDATE_PID_INVALID");
  const { stdout, stderr } = await execFileAsync(
    "/bin/ps",
    ["-p", String(pid), "-o", "lstart="],
    {
      timeout: 3000,
      maxBuffer: 4096,
      env: { PATH: "/usr/bin:/bin", LC_ALL: "C" },
    },
  );
  if (stderr || !stdout.trim()) throw new Error("INSTALLED_UPDATE_PID_UNKNOWN");
  return stdout.trim();
}

export interface InstalledUpdateOperation {
  readonly operationId: string;
  readonly pid: number | null;
  readonly completion: Promise<InstalledUpdateCompletion>;
  observe(): Readonly<{
    handoff: InstalledUpdateHandoff | null;
    exit: InstalledUpdateCompletion | null;
    protocolError: string | null;
  }>;
}

type QuitEffectRefusal = "quit_deadline_expired" | "quit_effect_not_allowed";

/**
 * The attested Go release helper: `farol-backend` from an immutable execution
 * image. `qualify` re-measures the executable against the build's compiled
 * declaration inside the caller's effect fence and returns its absolute path.
 * `remeasure` repeats only the image and executable measurement, without the
 * fence, for the check after the child has closed: by then a normal-Quit
 * fence has ended, and its refusal is not evidence of drift. It is the trusted
 * host's adapter, never renderer data. There is no interpreter alternative.
 */
export interface InstalledGoUpdateHelper {
  readonly buildId: string;
  qualify(): Promise<string>;
  remeasure(): Promise<string>;
}

/**
 * Closed outcome of selecting the update helper. A build without a compiled Go
 * core no longer updates, and a Go capability that cannot be selected refuses;
 * neither ever falls back to the retired Python helper.
 */
export type InstalledUpdateHelperSelection =
  | Readonly<{ kind: "go"; helper: InstalledGoUpdateHelper }>
  | Readonly<{
      kind: "refused";
      reason: "helper_go_core_required" | "helper_preflight_failed";
    }>;

const GO_LIVE_HELPER_MODE = "run-live-release-helper";
const GO_CLOSED_HELPER_MODE = "run-closed-release-helper";

export type InstalledUpdateLaunch =
  | Readonly<{
      status: "not_started";
      reason:
        | "helper_spawn_failed"
        | "helper_preflight_failed"
        | "helper_go_core_required"
        | "owner_home_invalid"
        | "promotion_lease_unconfirmed"
        | "spawn_record_required"
        | "helper_lifetime_unavailable"
        | QuitEffectRefusal;
      operation: InstalledUpdateOperation;
    }>
  | Readonly<{ status: "ready"; operation: InstalledUpdateOperation }>
  // The transfer was released and one continue frame was written. Completion,
  // not this result, reports whether the closed apply actually finished.
  | Readonly<{ status: "continued"; operation: InstalledUpdateOperation }>
  | Readonly<{
      status: "refused";
      reason: string;
      operation: InstalledUpdateOperation;
    }>
  | Readonly<{
      status: "outcome_unknown";
      reason: string;
      operation: InstalledUpdateOperation;
    }>
  | Readonly<{
      status: "terminal";
      operation: InstalledUpdateOperation;
      result: InstalledUpdateCompletion;
    }>;

/**
 * Spawns the attested Go release helper: `run-closed-release-helper` when a
 * promotion lease is transferred, otherwise `run-live-release-helper`.
 * Only `ready` authorizes normal Quit for apply or live recover. Every post-spawn
 * outcome retains the same child via its observation/completion handle.
 * A closed apply uses its explicit transfer barrier and never grants live-app Quit.
 * The Go live helper relaunches after a recover and has no offline recover mode,
 * so an offline recover is refused by the helper, not simulated here.
 */
export async function startInstalledUpdateHelper(
  selection: InstalledUpdateHelperSelection,
  input: InstalledUpdateRequest,
  options: Readonly<{
    readinessTimeoutMs?: number;
    /** Original normal-Quit budget; both options are required together. */
    deadlineAt?: number;
    canStartEffect?(): boolean;
    promotionLease?: PromotionLeaseTransfer;
    lifetime?: InstalledHelperLifetime;
    // The application records this actual handle before any helper program or
    // operation bytes are sent. Failure remains an observed, unknown launch.
    recordSpawn?(operation: InstalledUpdateOperation): Promise<void>;
    // Retention and lease verification can outlive the recorded dispatch.
    beforeRequest?(): Promise<void>;
  }> = {},
): Promise<InstalledUpdateLaunch> {
  assertInput(input);
  const deadlineAt = options.deadlineAt;
  const selectedCanStartEffect = options.canStartEffect;
  if (
    (deadlineAt !== undefined) !== (selectedCanStartEffect !== undefined) ||
    (deadlineAt !== undefined &&
      (!Number.isSafeInteger(deadlineAt) ||
        deadlineAt <= 0 ||
        typeof selectedCanStartEffect !== "function" ||
        input.relaunch))
  )
    throw new Error("INSTALLED_UPDATE_QUIT_CONTEXT_INVALID");
  const canStartEffect = selectedCanStartEffect?.bind(options);
  const readinessTimeoutMs = options.readinessTimeoutMs ?? 180_000;
  if (
    !Number.isSafeInteger(readinessTimeoutMs) ||
    readinessTimeoutMs < 1 ||
    readinessTimeoutMs > 300_000
  ) {
    throw new Error("INSTALLED_UPDATE_READINESS_DEADLINE_INVALID");
  }
  const readinessDeadlineAt =
    deadlineAt === undefined
      ? undefined
      : Math.min(deadlineAt, Date.now() + readinessTimeoutMs);
  const lifetimeDeadlineAt =
    readinessDeadlineAt ?? Date.now() + readinessTimeoutMs;
  // A wait bounded by the Quit's deadline ends once the clock is there, not
  // when a timer says so: what then asks the clock gets the same answer.
  const afterWaitBudget = (end: () => void): (() => void) =>
    readinessDeadlineAt === undefined
      ? wallClock.after(end, readinessTimeoutMs)
      : atDeadline(readinessDeadlineAt, wallClock, end);
  const effectRefusal = (): QuitEffectRefusal | null => {
    if (deadlineAt === undefined || !canStartEffect) return null;
    if (Date.now() >= deadlineAt) return "quit_deadline_expired";
    try {
      if (canStartEffect() !== true) return "quit_effect_not_allowed";
    } catch {
      return "quit_effect_not_allowed";
    }
    return Date.now() >= deadlineAt ? "quit_deadline_expired" : null;
  };
  let preflightRefusal: QuitEffectRefusal | null = null;
  const checkPreflight = (): void => {
    const reason = effectRefusal();
    if (reason) {
      preflightRefusal = reason;
      throw new Error(reason);
    }
  };
  // Pin the request before asynchronous preflight; later caller mutation cannot
  // change either the bytes sent or the identity expected in the acknowledgment.
  const fields: InstalledUpdateFields = {
    ...(input.stagedIdentity
      ? { stagedIdentity: { ...input.stagedIdentity } }
      : {}),
    ...(input.relaunchPresentation !== undefined
      ? { relaunchPresentation: input.relaunchPresentation }
      : {}),
    ...(input.installLocation !== undefined
      ? { installLocation: input.installLocation }
      : {}),
    operationId: input.operationId,
    source: { ...input.source },
    target: { ...input.target },
    drain: { ...input.drain },
    pid: input.pid,
    processStart: input.processStart,
    waitSeconds: input.waitSeconds,
    relaunch: input.relaunch,
  };
  const pinned: InstalledUpdateRequest = input.predecessor
    ? {
        ...fields,
        action: "apply",
        predecessor: {
          ...input.predecessor,
          stateIdentity: { ...input.predecessor.stateIdentity },
        },
      }
    : { ...fields, action: input.action };
  const selectedLease = options.promotionLease;
  const lease = selectedLease
    ? {
        descriptor: selectedLease.descriptor,
        identity: { ...selectedLease.identity },
        verify: selectedLease.verify.bind(selectedLease),
        release: selectedLease.release.bind(selectedLease),
      }
    : null;
  const beforeSpawn = (
    reason:
      | "helper_preflight_failed"
      | "helper_go_core_required"
      | "owner_home_invalid"
      | "promotion_lease_unconfirmed"
      | "spawn_record_required"
      | "helper_lifetime_unavailable"
      | QuitEffectRefusal,
  ): InstalledUpdateLaunch => {
    // This receipt explicitly has no process and no process exit code. It is
    // created only on the preflight side of the spawn boundary.
    const result: InstalledUpdateCompletion = {
      code: null,
      signal: null,
      terminal: null,
      protocolError: reason,
    };
    return {
      status: "not_started",
      reason,
      operation: {
        operationId: pinned.operationId,
        pid: null,
        completion: Promise.resolve(result),
        observe: () => ({ handoff: null, exit: result, protocolError: reason }),
      },
    };
  };
  const initialRefusal = effectRefusal();
  if (initialRefusal) return beforeSpawn(initialRefusal);
  if (options.lifetime && !options.lifetime.available())
    return beforeSpawn("helper_lifetime_unavailable");
  if (options.lifetime && !options.recordSpawn)
    return beforeSpawn("spawn_record_required");
  // A legacy build, or a Go capability the host could not select, starts no
  // process at all. The retired interpreter is never an alternative.
  if (selection.kind === "refused") return beforeSpawn(selection.reason);
  const goHelper = selection.helper;
  if (
    Boolean(pinned.predecessor) !== Boolean(lease) ||
    (lease &&
      (!Number.isSafeInteger(lease.descriptor) ||
        lease.descriptor < 3 ||
        !validInode(lease.identity)))
  )
    return beforeSpawn("promotion_lease_unconfirmed");
  if (lease && !options.recordSpawn)
    return beforeSpawn("spawn_record_required");
  if (lease) {
    // This read-only preflight may itself lose its reply. No child exists yet.
    let cancelBudget: (() => void) | undefined;
    try {
      const verified = await Promise.race([
        lease.verify(),
        new Promise<false>((resolve) => {
          cancelBudget = afterWaitBudget(() => resolve(false));
        }),
      ]);
      checkPreflight();
      if (verified !== true) return beforeSpawn("promotion_lease_unconfirmed");
    } catch {
      return beforeSpawn(preflightRefusal ?? "promotion_lease_unconfirmed");
    } finally {
      cancelBudget?.();
    }
  }
  let executable: string;
  try {
    checkPreflight();
    executable = await goHelper.qualify();
    checkPreflight();
    if (
      typeof executable !== "string" ||
      !path.isAbsolute(executable) ||
      path.normalize(executable) !== executable ||
      !sha.test(goHelper.buildId)
    )
      throw new Error("INSTALLED_UPDATE_HELPER_INVALID");
  } catch {
    return beforeSpawn(preflightRefusal ?? "helper_preflight_failed");
  }
  let user: os.UserInfo<string>;
  try {
    user = os.userInfo();
    if (
      user.uid !== process.geteuid?.() ||
      !path.isAbsolute(user.homedir) ||
      path.normalize(user.homedir) !== user.homedir
    )
      return beforeSpawn("owner_home_invalid");
  } catch {
    return beforeSpawn("owner_home_invalid");
  }
  const request = {
    schema: "farol.installed-update/1",
    ...pinned,
    home: user.homedir,
    ...(lease ? { leaseIdentity: lease.identity } : {}),
  };
  const spawnRefusal = effectRefusal();
  if (spawnRefusal) return beforeSpawn(spawnRefusal);
  // fd3 request, fd4 ACK, fd5 borrowed promotion lease, fd6 continuation; fd1
  // carries the one terminal line. Stdin and stderr carry nothing.
  const child = spawn(
    executable,
    [lease ? GO_CLOSED_HELPER_MODE : GO_LIVE_HELPER_MODE],
    {
      cwd: "/",
      env: { LANG: "C.UTF-8", PATH: "/usr/bin:/bin" },
      detached: true,
      stdio: lease
        ? ["ignore", "pipe", "ignore", "pipe", "pipe", lease.descriptor, "pipe"]
        : ["ignore", "pipe", "ignore", "pipe", "pipe"],
    },
  );
  let handoff: InstalledUpdateHandoff | null = null;
  let exit: InstalledUpdateCompletion | null = null;
  let protocolError: string | null = null;
  let resolveCompletion!: (result: InstalledUpdateCompletion) => void;
  const completion = new Promise<InstalledUpdateCompletion>((resolve) => {
    resolveCompletion = resolve;
  });
  const operation: InstalledUpdateOperation = {
    operationId: pinned.operationId,
    get pid() {
      return child.pid ?? null;
    },
    completion,
    observe: () => ({ handoff, exit, protocolError }),
  };
  let resolveLaunch!: (result: InstalledUpdateLaunch) => void;
  const launched = new Promise<InstalledUpdateLaunch>((resolve) => {
    resolveLaunch = resolve;
  });
  let settled = false;
  let spawned = false;
  let spawnFailed = false;
  let requestSent = false;
  let transferStarted = false;
  let continueSent = false;
  let continueWritten = false;
  const continuePipe = lease
    ? (child.stdio.at(6) as Writable | null | undefined)
    : null;
  const detach = (): void => {
    child.unref();
    for (const pipe of child.stdio)
      (pipe as { unref?: () => void } | null)?.unref?.();
  };
  const finish = (result: InstalledUpdateLaunch): void => {
    if (settled) return;
    settled = true;
    if (!requestSent) {
      // The helper has received no request. Closing only our pipe lets it exit
      // without executing an install; retain its handle for terminal readback.
      (child.stdio[3] as Writable | null)?.destroy();
    }
    if (lease && result.status !== "continued" && result.status !== "terminal")
      continuePipe?.destroy();
    cancelBudget();
    detach();
    resolveLaunch(result);
  };
  const unknown = (reason: string): void => {
    protocolError ??= reason;
    finish({ status: "outcome_unknown", reason, operation });
  };
  const canSendEffect = (): boolean => {
    if (settled) return false;
    if (options.lifetime && Date.now() >= lifetimeDeadlineAt) {
      unknown("helper_lifetime_deadline_expired");
      return false;
    }
    const reason = effectRefusal();
    if (reason) {
      unknown(reason);
      return false;
    }
    return true;
  };
  const finishClosedTransfer = (): void => {
    if (!continueWritten || settled) return;
    if (exit) {
      if (
        exit.code === 0 &&
        !exit.signal &&
        !exit.protocolError &&
        exit.terminal &&
        exit.terminal.error === null &&
        ["verified", "completed"].includes(exit.terminal.phase)
      )
        finish({ status: "terminal", operation, result: exit });
      else unknown("closed_apply_terminal_unconfirmed");
    } else finish({ status: "continued", operation });
  };
  const transfer = async (): Promise<void> => {
    if (settled || transferStarted || !lease) return;
    if (!canSendEffect()) return;
    if (!requestSent) {
      unknown("readiness_before_request");
      return;
    }
    transferStarted = true;
    try {
      const verified = await lease.verify();
      if (!canSendEffect()) return;
      if (verified !== true) {
        unknown("promotion_lease_unconfirmed");
        return;
      }
    } catch {
      unknown("promotion_lease_unconfirmed");
      return;
    }
    if (!canSendEffect()) return;
    try {
      await lease.release();
    } catch {
      unknown("promotion_lease_release_unknown");
      return;
    }
    // A late release reply after timeout never opens the mutation barrier.
    if (!canSendEffect()) return;
    if (!continuePipe) {
      unknown("continue_channel_missing");
      return;
    }
    const frame =
      JSON.stringify({
        schema: CONTINUE_SCHEMA,
        ...correlation(pinned, lease.identity),
      }) + "\n";
    if (Buffer.byteLength(frame) > MAX_CHANNEL_BYTES) {
      unknown("continue_oversized");
      return;
    }
    if (!canSendEffect()) return;
    continueSent = true;
    try {
      continuePipe.end(frame, (error?: Error | null) => {
        if (settled) return;
        if (error) {
          unknown("continue_write_unknown");
          return;
        }
        continueWritten = true;
        finishClosedTransfer();
      });
    } catch {
      unknown("continue_write_unknown");
    }
  };
  const cancelBudget = afterWaitBudget(() =>
    unknown(effectRefusal() ?? "readiness_timeout"),
  );
  const ack = child.stdio[4] as Readable | null;
  const ackChunks: Buffer[] = [];
  const outputChunks: Buffer[] = [];
  let ackBytes = 0;
  let outputBytes = 0;
  let ackEnded = false;
  let ackInvalid = false;
  child.stdout?.on("data", (chunk: Buffer) => {
    outputBytes += chunk.length;
    if (outputBytes > MAX_CHANNEL_BYTES) {
      unknown("terminal_output_oversized");
      return;
    }
    outputChunks.push(chunk);
  });
  child.stdout?.on("error", () => unknown("terminal_channel_error"));
  ack?.on("data", (chunk: Buffer) => {
    ackBytes += chunk.length;
    if (ackBytes > MAX_CHANNEL_BYTES) {
      ackInvalid = true;
      unknown("readiness_oversized");
      return;
    }
    ackChunks.push(chunk);
  });
  ack?.on("error", () => {
    ackInvalid = true;
    unknown("readiness_channel_error");
  });
  ack?.on("end", () => {
    ackEnded = true;
    if (ackInvalid || ackBytes === 0) return;
    handoff = parseHandoff(Buffer.concat(ackChunks), pinned, lease?.identity);
    if (!handoff) {
      unknown("readiness_malformed");
      return;
    }
    if (handoff.phase === "refused")
      finish({ status: "refused", reason: handoff.error, operation });
    else if (handoff.phase === "closed_predecessor_ready") void transfer();
    else if (canSendEffect()) finish({ status: "ready", operation });
  });
  ack?.on("close", () => {
    if (!ackEnded && !spawnFailed) unknown("readiness_channel_closed");
  });
  child.once("error", (error: NodeJS.ErrnoException) => {
    if (
      !spawned &&
      child.pid === undefined &&
      error.syscall === `spawn ${executable}` &&
      [
        "ENOENT",
        "EACCES",
        "EPERM",
        "ENOEXEC",
        "ENOMEM",
        "EAGAIN",
        "EMFILE",
        "ENFILE",
      ].includes(error.code ?? "")
    ) {
      // Node emitted an exec failure before the spawn event. No request bytes
      // have been written. Still require terminal channel closure.
      spawnFailed = true;
    } else unknown("helper_process_error");
  });
  const handleClose = (
    code: number | null,
    signal: NodeJS.Signals | null,
  ): void => {
    if (
      spawnFailed &&
      !spawned &&
      child.pid === undefined &&
      code !== null &&
      code < 0 &&
      signal === null &&
      ackBytes === 0 &&
      outputBytes === 0 &&
      !handoff &&
      !protocolError
    ) {
      exit = {
        code,
        signal,
        terminal: null,
        protocolError: "helper_spawn_failed",
      };
      resolveCompletion(exit);
      finish({
        status: "not_started",
        reason: "helper_spawn_failed",
        operation,
      });
      return;
    }
    const terminal =
      outputBytes <= MAX_CHANNEL_BYTES
        ? parseTerminal(Buffer.concat(outputChunks), pinned.operationId)
        : null;
    exit = {
      code,
      signal,
      terminal,
      protocolError:
        protocolError ?? (terminal ? null : "terminal_output_invalid"),
    };
    resolveCompletion(exit);
    if (lease) {
      if (continueWritten) finishClosedTransfer();
      else if (!continueSent && !settled)
        unknown("helper_exited_before_continue");
      // An immediate terminal can race the stream's write callback. That
      // callback or the original deadline settles the same transfer once.
    } else if (
      pinned.action === "recover" &&
      !pinned.relaunch &&
      code === 0 &&
      !signal &&
      terminal &&
      terminal.error === null &&
      !protocolError
    ) {
      finish({ status: "terminal", operation, result: exit });
    } else if (!settled) unknown("helper_exited_before_readiness");
  };
  child.once("close", (code, signal) => {
    void (async () => {
      // The image the child ran must still be the attested one after its exit,
      // or its terminal line cannot be trusted. An exec that never started has
      // nothing to re-measure. This is a measurement, not an effect, so it
      // runs outside the effect fence that may have ended with the Quit.
      if (spawned) {
        let unchanged = false;
        try {
          unchanged = (await goHelper.remeasure()) === executable;
        } catch {
          unchanged = false;
        }
        if (!unchanged) protocolError ??= "helper_executable_changed";
      }
      handleClose(code, signal);
    })();
  });
  const write = (stream: Writable | null, data: Buffer | string): boolean => {
    if (!canSendEffect()) return false;
    if (!stream) {
      unknown("request_channel_missing");
      return false;
    }
    stream.once("error", () => unknown("request_channel_error"));
    stream.end(data);
    return true;
  };
  const sendRequest = () => {
    if (!canSendEffect()) return;
    requestSent = write(
      child.stdio[3] as Writable | null,
      JSON.stringify(request),
    );
  };
  child.once("spawn", () => {
    spawned = true;
    if (
      !options.recordSpawn &&
      !options.beforeRequest &&
      !lease &&
      !options.lifetime
    ) {
      sendRequest();
      return;
    }
    void (async () => {
      try {
        if (options.recordSpawn) await options.recordSpawn(operation);
      } catch {
        unknown("spawn_record_failed");
        return;
      }
      try {
        if (options.lifetime) {
          if (!canSendEffect() || child.pid === undefined) return;
          const processStart = await captureInstalledProcessStart(child.pid);
          if (!canSendEffect()) return;
          await options.lifetime.retain(
            pinned,
            { pid: child.pid, processStart },
            lifetimeDeadlineAt,
          );
        }
      } catch {
        unknown(effectRefusal() ?? "helper_lifetime_unknown");
        return;
      }
      if (!canSendEffect()) return;
      if (lease) {
        try {
          const verified = await lease.verify();
          if (!canSendEffect()) return;
          if (verified !== true) {
            unknown("promotion_lease_unconfirmed");
            return;
          }
        } catch {
          unknown("promotion_lease_unconfirmed");
          return;
        }
      }
      if (options.beforeRequest) {
        try {
          await options.beforeRequest();
        } catch {
          unknown("spawn_record_failed");
          return;
        }
      }
      sendRequest();
    })();
  });
  continuePipe?.on("error", () => unknown("continue_write_unknown"));
  continuePipe?.on("close", () => {
    if (!continueWritten && !settled) unknown("continue_channel_closed");
  });
  if (lease && !continuePipe) unknown("continue_channel_missing");
  if (!ack || !child.stdout) unknown("readiness_channel_missing");
  return launched;
}

/** Select only the trusted running resources directory, without filesystem guessing. */
export function installedFarolSlot(resourcesDirectory?: string): string {
  const user = os.userInfo();
  if (
    user.uid !== process.geteuid?.() ||
    !path.isAbsolute(user.homedir) ||
    path.normalize(user.homedir) !== user.homedir ||
    user.homedir === "/"
  )
    throw new Error("INSTALLED_UPDATE_SLOT_INVALID");
  const legacy = path.join(user.homedir, "Applications", APP_NAME);
  if (resourcesDirectory === undefined) return legacy;
  for (const slot of ["/Applications/Farol.app", legacy])
    if (resourcesDirectory === path.join(slot, "Contents/Resources/app"))
      return slot;
  throw new Error("INSTALLED_UPDATE_SLOT_INVALID");
}

export interface InstalledGoSlotBindingHelper {
  readonly buildId: string;
  // Trusted host resource attestation, never a renderer path or fresh hash.
  // Caller retains the accepted immutable image through original-child close.
  qualify(): Promise<string>;
}

export async function publishInstalledOperationBinding(
  go: InstalledGoSlotBindingHelper,
  operation: InstalledBoundOperation,
  installLocation: InstalledAppLocation,
  beforeEffect: () => void = () => undefined,
): Promise<void> {
  return withOperationDirectory(go, operation, installLocation, beforeEffect);
}

export async function placeVerifiedUpdate(
  go: InstalledGoSlotBindingHelper,
  operation: InstalledBoundOperation,
  installLocation: InstalledAppLocation,
  beforeEffect: () => void,
  source: string,
  record: string,
): Promise<void> {
  const name = path.basename(path.dirname(source));
  if (
    path.basename(source) !== "Farol.app" ||
    !/^farol-update-verify-[a-zA-Z0-9]{6}$/u.test(name) ||
    !sha.test(record)
  )
    throw new Error("UPDATE_STAGING_OUTCOME_UNKNOWN");
  return withOperationDirectory(go, operation, installLocation, beforeEffect, {
    name,
    record,
  });
}

async function withOperationDirectory(
  go: InstalledGoSlotBindingHelper,
  operation: InstalledBoundOperation,
  installLocation: InstalledAppLocation,
  beforeEffect: () => void,
  placement?: Readonly<{ name: string; record: string }>,
): Promise<void> {
  const binding = installedSlotBindingBytes(operation, installLocation);
  const bytes = placement
    ? Buffer.concat([Buffer.from(placement.name + "\n", "ascii"), binding])
    : binding;
  const home = os.userInfo();
  if (
    home.uid !== process.geteuid?.() ||
    !path.isAbsolute(home.homedir) ||
    path.normalize(home.homedir) !== home.homedir
  )
    throw new Error("UPDATE_SLOT_BINDING_INVALID");
  const root = path.join(
    home.homedir,
    "Library/Application Support/io.github.legrch.farol/installed-updates",
  );
  const directory = path.join(root, operation.operationId);
  const safeDirectory = async (file: string) => {
    const info = await fs.lstat(file, { bigint: true });
    if (
      !info.isDirectory() ||
      info.uid !== BigInt(home.uid) ||
      (info.mode & 0o077n) !== 0n ||
      (await fs.realpath(file)) !== file
    )
      throw new Error("UPDATE_SLOT_BINDING_INVALID");
    return info;
  };
  beforeEffect();
  const parent = await safeDirectory(root);
  const before = await safeDirectory(directory);
  const fd = await fs.open(
    directory,
    constants.O_RDONLY |
      constants.O_DIRECTORY |
      constants.O_NOFOLLOW |
      constants.O_NONBLOCK,
  );
  try {
    const opened = await fd.stat({ bigint: true });
    if (
      opened.dev !== before.dev ||
      opened.ino !== before.ino ||
      opened.mode !== before.mode ||
      opened.uid !== before.uid
    )
      throw new Error("UPDATE_SLOT_BINDING_INVALID");
    const recheck = async () => {
      const named = await safeDirectory(directory);
      const liveParent = await safeDirectory(root);
      if (
        named.dev !== opened.dev ||
        named.ino !== opened.ino ||
        named.mode !== opened.mode ||
        liveParent.dev !== parent.dev ||
        liveParent.ino !== parent.ino ||
        liveParent.mode !== parent.mode
      )
        throw new Error("UPDATE_SLOT_BINDING_CHANGED");
    };
    await runSlotCommand(
      go,
      fd,
      bytes,
      beforeEffect,
      recheck,
      placement
        ? { kind: "place", record: placement.record }
        : { kind: "bind" },
    );
  } finally {
    await fd.close();
  }
}

// The supervisor must retain the original descriptor from creation until close.
export async function discardVerifiedExtraction(
  go: InstalledGoSlotBindingHelper,
  fd: Readonly<{ fd: number }>,
  directory: string,
  handle: string,
): Promise<void> {
  const name = path.basename(directory);
  if (
    !/^farol-update-verify-[a-zA-Z0-9]{6}$/u.test(name) ||
    !path.isAbsolute(handle)
  )
    throw new Error("UPDATE_STAGING_OUTCOME_UNKNOWN");
  return runSlotCommand(
    go,
    fd,
    Buffer.from(name + "\n" + handle),
    () => undefined,
    async () => undefined,
    { kind: "clean" },
  );
}

// The caller retains the original download directory descriptor until return.
export async function retireLocalDownload(
  go: InstalledGoSlotBindingHelper,
  fd: Readonly<{ fd: number }>,
  directory: string,
  digest: string,
): Promise<void> {
  const name = path.basename(directory);
  if (!/^download-[a-f0-9]{32}$/u.test(name) || !sha.test(digest))
    throw new Error("UPDATE_STAGING_OUTCOME_UNKNOWN");
  return runSlotCommand(
    go,
    fd,
    Buffer.from(name + "\n" + digest),
    () => undefined,
    async () => undefined,
    { kind: "retire" },
  );
}

// Settle the same held download only for the exact published ready record.
export async function settleLocalDownload(
  go: InstalledGoSlotBindingHelper,
  fd: Readonly<{ fd: number }>,
  directory: string,
  digest: string,
  readyDigest: string,
): Promise<void> {
  const name = path.basename(directory);
  if (
    !/^download-[a-f0-9]{32}$/u.test(name) ||
    !sha.test(digest) ||
    !sha.test(readyDigest)
  )
    throw new Error("UPDATE_STAGING_OUTCOME_UNKNOWN");
  return runSlotCommand(
    go,
    fd,
    Buffer.from(name + "\n" + digest),
    () => undefined,
    async () => undefined,
    { kind: "settle", record: readyDigest },
  );
}

export async function retireInterruptedDownload(
  go: InstalledGoSlotBindingHelper,
  fd: Readonly<{ fd: number }>,
  pending: string,
  receipt: string,
): Promise<void> {
  if (!sha.test(pending) || !sha.test(receipt))
    throw new Error("UPDATE_STAGING_OUTCOME_UNKNOWN");
  return runSlotCommand(
    go,
    fd,
    Buffer.from([pending, receipt].join("\n")),
    () => undefined,
    async () => undefined,
    { kind: "interrupted" },
  );
}

// Publish a temporary local record through the held updates directory.
export async function publishLocalRecord(
  go: InstalledGoSlotBindingHelper,
  fd: Readonly<{ fd: number }>,
  temporary: string,
  digest: string,
  pending: string,
  previous: string,
): Promise<void> {
  const match = /^(ready|download-pending)\.json\.[a-f0-9]{24}$/u.exec(
    temporary,
  );
  if (
    !match ||
    !sha.test(digest) ||
    !(pending === "-" || sha.test(pending)) ||
    !(previous === "-" || sha.test(previous)) ||
    (match[1] === "download-pending" &&
      (pending !== "-" || previous !== "-")) ||
    (match[1] === "ready" && !sha.test(pending))
  )
    throw new Error("UPDATE_STAGING_OUTCOME_UNKNOWN");
  return runSlotCommand(
    go,
    fd,
    Buffer.from([temporary, digest, pending, previous].join("\n")),
    () => undefined,
    async () => undefined,
    { kind: "publish" },
  );
}

async function runSlotCommand(
  go: InstalledGoSlotBindingHelper,
  fd: Readonly<{ fd: number }>,
  bytes: Buffer,
  beforeEffect: () => void,
  recheck: () => Promise<void>,
  command: Readonly<
    | { kind: "bind" | "clean" | "retire" | "publish" | "interrupted" }
    | { kind: "place" | "settle"; record: string }
  >,
): Promise<void> {
  const executable = await go.qualify();
  if (
    !path.isAbsolute(executable) ||
    path.normalize(executable) !== executable ||
    !sha.test(go.buildId)
  )
    throw new Error("UPDATE_SLOT_BINDING_INVALID");
  await recheck();
  beforeEffect();
  // Pass the original directory on fd4 for the command's ownership check.
  const child = spawn(
    executable,
    command.kind === "interrupted"
      ? ["retire-interrupted-download", "--build-id", go.buildId]
      : command.kind === "publish"
        ? ["publish-local-record", "--build-id", go.buildId]
        : command.kind === "settle"
          ? [
              "settle-local-download",
              "--build-id",
              go.buildId,
              "--ready-sha256",
              command.record,
            ]
          : command.kind === "retire"
            ? ["retire-local-download", "--build-id", go.buildId]
            : command.kind === "clean"
              ? ["discard-verified-extraction", "--build-id", go.buildId]
              : command.kind === "place"
                ? [
                    "place-verified-update",
                    "--build-id",
                    go.buildId,
                    "--ready-sha256",
                    command.record,
                  ]
                : ["publish-installed-slot-binding", "--build-id", go.buildId],
    {
      cwd: "/",
      env: { LANG: "C.UTF-8", PATH: "/usr/bin:/bin" },
      stdio: ["pipe", "pipe", "pipe", "pipe", fd.fd],
    },
  );
  const stdout: Buffer[] = [];
  const stderr: Buffer[] = [];
  let failure: unknown;
  let outputBytes = 0;
  const closed = new Promise<{
    code: number | null;
    signal: NodeJS.Signals | null;
  }>((resolve) => {
    child.once("close", (code, signal) => resolve({ code, signal }));
  });
  let stopRequested = false;
  const stop = (error: unknown) => {
    failure ??= error;
    if (stopRequested) return;
    stopRequested = true;
    try {
      child.kill("SIGKILL");
    } catch {
      /* retain original close */
    }
  };
  child.once("error", stop);
  for (const stream of [
    child.stdin,
    child.stdout,
    child.stderr,
    child.stdio[3],
  ])
    stream?.on("error", stop);
  for (const [stream, chunks] of [
    [child.stdout, stdout],
    [child.stderr, stderr],
  ] as const)
    stream?.on("data", (chunk: Buffer) => {
      outputBytes += chunk.length;
      if (outputBytes > 4096)
        stop(new Error("UPDATE_SLOT_BINDING_UNCONFIRMED"));
      else chunks.push(chunk);
    });
  const deadline = setTimeout(
    () => stop(new Error("UPDATE_SLOT_BINDING_UNCONFIRMED")),
    command.kind !== "bind" ? 605000 : 5000,
  );
  try {
    beforeEffect();
    child.stdin!.end();
    (child.stdio[3] as Writable).end(bytes);
  } catch (error) {
    stop(error);
  }
  // A timeout/kill request never substitutes for this exact child's terminal proof.
  const result = await closed.finally(() => clearTimeout(deadline));
  if (
    failure ||
    result.code !== 0 ||
    result.signal !== null ||
    Buffer.concat(stderr).length !== 0 ||
    Buffer.concat(stdout).toString() !==
      (command.kind === "interrupted"
        ? "INTERRUPTED_DOWNLOAD_RETIRED\n"
        : command.kind === "publish"
          ? "LOCAL_RECORD_PUBLISHED\n"
          : command.kind === "settle"
            ? "DOWNLOAD_SETTLED\n"
            : command.kind === "retire"
              ? "DOWNLOAD_RETIRED\n"
              : command.kind === "clean"
                ? "EXTRACTION_CLEARED\n"
                : command.kind === "place"
                  ? "UPDATE_PLACED\n"
                  : "SLOT_BINDING_OK\n")
  )
    throw new Error("UPDATE_SLOT_BINDING_UNCONFIRMED");
  if ((await go.qualify()) !== executable)
    throw new Error("UPDATE_SLOT_BINDING_UNCONFIRMED");
  await recheck();
  beforeEffect();
}
