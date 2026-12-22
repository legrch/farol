// Existing legacy Desktop record projection shared by startup and Release CLI.
// Canonical schemas stay with their original writers; Go owns native profile
// recovery, effect classification and admission. This reader grants none.
import type { FileHandle } from "node:fs/promises";
import { createHash } from "node:crypto";
import { constants as fsConstants } from "node:fs";
import fs from "node:fs/promises";
import path from "node:path";
import { promotionStateDirectory } from "../../../apps/desktop/update/lease.ts";
import { ProductTaskSchema } from "../../modules/chat/contract/product-task.ts";
import { ProductSettingsSchema } from "../../pkg/product-settings/contract.ts";
import {
  CHATGPT_TASK_JOURNAL_FILE_NAME,
  ChatGptTaskJournalRecordSchema,
  ChatGptTaskJournalOperationIdSchema,
  DEEP_TEST_JOURNAL_PREFIX,
  MAX_CHATGPT_TASK_JOURNAL_BYTES,
  MAX_DEEP_TEST_HISTORY_BYTES,
  MAX_DEEP_TEST_HISTORY_RECORDS,
  type ChatGptTaskJournalRecord,
} from "./chatgpt-task-journal-record.ts";
import {
  LIVE_TASK_FILE_NAME,
  MAX_LIVE_TASK_BYTES,
  liveTaskRecordSchemas,
} from "./live-task-record.ts";
import {
  MAX_QUIT_RECEIPT_BYTES,
  QUIT_RECEIPT_FILE_NAME,
  QuitReceiptSchema,
} from "../../../apps/desktop/quit/receipt.ts";
import {
  MAX_RUN_MARKER_BYTES,
  RUN_MARKER_FILE_NAME,
  RunMarkerSchema,
  classifyRunMarker,
  currentBootTimeMs,
  readProcessStart,
  processAlive,
} from "./run-marker.ts";

// What a Farol generation under one user-data root still owes before another
// generation may take its place: a task that is running or whose outcome is
// unknown, a native Agent that is running or whose result the parent has not
// acknowledged, a ChatGPT turn dispatched but not delivered, a guarded edit
// recorded before it ran and not yet acknowledged, a quit whose owned
// children did not confirm they stopped, and — through the run marker — an
// app that is still running or that stopped without confirming its drain
// at all. Promotion is only a copy into an empty destination, never a
// switch of the running generation, but it is the one activation step this
// product has, so it refuses while any of these is open. Only identities
// and phases are read, never content.
//
// Each present record must have the shape ITS OWNER writes, and is read
// under ITS OWNER's byte bound. A record the owning store would refuse
// (missing `revision`, missing `updatedAt`, an extra field, a file past the
// store's decode limit, …) must be unreadable here too, never folded into
// "nothing is running" — a reduced record is exactly what a partial write,
// a truncated crash, or a forged file looks like. Nothing is mirrored by
// hand any more: the schemas and bounds are imported from the plain modules
// the owners themselves parse and write with —
// `src/apps/desktop/live-task-record.ts` (built from the same shared
// `ProductTaskSchema` the store passes in, see that module for why the task
// schema is a parameter), `src/apps/desktop/chatgpt-task-journal-record.ts`,
// `src/pkg/product-settings/contract.ts`, `apps/desktop/quit/receipt.ts`
// and `src/apps/desktop/run-marker.ts`. All of them are class-free and
// enum-free so Node's unflagged type stripping, the runtime this CLI ships
// on, can load them. `tests/integration/promotion-schema-parity.test.mjs`
// drives one corpus through the owning stores and through this reader and
// holds both to the same accept/reject decision.

export const PROMOTION_OBLIGATIONS_SCHEMA = "farol.promotion-obligations/1";

// `config.json`'s decode bound. `ProductSettingsStore`
// (`apps/desktop/configuration/product.ts`) keeps its `MAXIMUM_BYTES`
// private and that file is not this change's to edit, so the bound is
// restated here — the one bound in this file that is not imported from its
// owner. The parity test holds the store and this reader to the same
// refusal on a padded record, which is how a private constant is kept
// honest from outside until the store exports it.
export const PRODUCT_SETTINGS_MAX_BYTES = 256 * 1024;

const NO_FOLLOW = fsConstants.O_NOFOLLOW ?? 0;
const CLOSE_ON_EXEC =
  (fsConstants as typeof fsConstants & { readonly O_CLOEXEC?: number })
    .O_CLOEXEC ?? 0;

type Shape<T> = { ok: true; value: T } | { ok: false; reason: string };
type ReadState<T> =
  | { status: "absent"; digest: null }
  | { status: "unreadable"; digest: string | null; reason: string }
  | { status: "read"; digest: string; value: T };
export type ActivationObligationsReport = Readonly<{
  schema: typeof PROMOTION_OBLIGATIONS_SCHEMA;
  userData: string;
  obligations: readonly string[];
  unreadable: readonly string[];
  changed: readonly string[];
  drained: boolean;
}>;
type ActivationObligationsOptions = Readonly<{
  beforeConfirmation?: () => void | Promise<void>;
  bootTime?: number | null;
  isAlive?: typeof processAlive;
  processStart?: typeof readProcessStart;
  // Only the installed updater, which separately drains real Computer work,
  // may leave a known terminal manual diagnostic result in retained history.
  allowSettledDeepTestResults?: boolean;
}>;

function record(value: unknown): Record<string, unknown> | null {
  return typeof value === "object" && value !== null && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : null;
}

const ok = <T>(value: T): Shape<T> => ({ ok: true, value });
const malformed = (): Shape<never> => ({ ok: false, reason: "MALFORMED" });
const unknownVersion = (): Shape<never> => ({
  ok: false,
  reason: "UNKNOWN_VERSION",
});

// A schema-literal mismatch on an otherwise plain-object record is always a
// future or older version, never merely malformed; everything else zod
// refuses (missing field, wrong type, unknown key on a strict object, wrong
// array length, …) is malformed. This is the one rule every shape below
// shares, so it lives once instead of being re-decided per store.
function classify<T>(
  parsed: { success: true; data: T } | { success: false },
  raw: unknown,
): Shape<T> {
  if (parsed.success) return ok(parsed.data);
  const top = record(raw);
  if (top && top.schema !== undefined && top.schema !== 1) {
    return unknownVersion();
  }
  return malformed();
}

// The exact record schema `PrivateLiveTaskStore` parses with, built from the
// same factory and the same shared task schema the store passes in.
const liveTasksRecordSchema = liveTaskRecordSchemas(ProductTaskSchema).record;

function liveTasks(value: unknown) {
  return classify(liveTasksRecordSchema.safeParse(value), value);
}

function taskJournal(value: unknown) {
  return classify(ChatGptTaskJournalRecordSchema.safeParse(value), value);
}

function productSettings(value: unknown) {
  return classify(ProductSettingsSchema.safeParse(value), value);
}

function quitReceipt(value: unknown) {
  return classify(QuitReceiptSchema.safeParse(value), value);
}

function runMarker(value: unknown) {
  return classify(RunMarkerSchema.safeParse(value), value);
}

// A private regular file only: no symlink (O_NOFOLLOW refuses to open one),
// no directory or other non-regular node, no extra hard link, owned by this
// process's own user, closed to every other user's read or write, and no
// larger than its owner is willing to decode. Any state that is not exactly
// that is unsafe, whatever bytes it might hold.
async function openPrivateStateFile(
  file: string,
  maxBytes: number,
): Promise<
  | { status: "absent" }
  | { status: "unsafe"; reason: string }
  | { status: "open"; handle: FileHandle }
> {
  let handle;
  try {
    handle = await fs.open(
      file,
      fsConstants.O_RDONLY | fsConstants.O_NONBLOCK | NO_FOLLOW | CLOSE_ON_EXEC,
    );
  } catch (error) {
    if ((error as NodeJS.ErrnoException)?.code === "ENOENT")
      return { status: "absent" };
    if ((error as NodeJS.ErrnoException)?.code === "ELOOP")
      return { status: "unsafe", reason: "SYMLINK" };
    return { status: "unsafe", reason: "UNSAFE" };
  }
  const info = await handle.stat();
  const effectiveUser = process.geteuid?.();
  if (
    !info.isFile() ||
    info.nlink !== 1 ||
    (effectiveUser !== undefined && info.uid !== effectiveUser) ||
    (info.mode & 0o077) !== 0
  ) {
    await handle.close();
    return { status: "unsafe", reason: "UNSAFE" };
  }
  if (info.size > maxBytes) {
    await handle.close();
    return { status: "unsafe", reason: "OVERSIZED" };
  }
  return { status: "open", handle };
}

// Every read carries the digest of the bytes it saw, so two reads of the same
// state can be compared without keeping the content.
async function readState<T>(
  file: string,
  shape: (value: unknown) => Shape<T>,
  maxBytes: number,
): Promise<ReadState<T>> {
  const opened = await openPrivateStateFile(file, maxBytes);
  if (opened.status === "absent") return { status: "absent", digest: null };
  if (opened.status === "unsafe") {
    return { status: "unreadable", digest: null, reason: opened.reason };
  }
  let text;
  try {
    text = await opened.handle.readFile("utf8");
  } finally {
    await opened.handle.close();
  }
  const digest = createHash("sha256").update(text).digest("hex");
  let parsed: unknown;
  try {
    parsed = JSON.parse(text);
  } catch {
    return { status: "unreadable", digest, reason: "CORRUPT" };
  }
  const outcome = shape(parsed);
  return outcome.ok
    ? { status: "read", value: outcome.value, digest }
    : { status: "unreadable", digest, reason: outcome.reason };
}

const STATE_FILES = [
  "live-tasks",
  "chatgpt-task-journal",
  "deep-test-records",
  "product-settings",
  "legacy-config",
  "last-quit",
  "running",
] as const;

// Flat attempt files preserve the legacy journal and each attempt's bytes.
// This inherits the private farol-state owner boundary used by the existing
// journal: child opens are path-based, not openat. The held root descriptor,
// identity checks and two scans detect ordinary displacement, but do not claim
// confinement against a same-UID process that can swap and restore the root
// entirely between checks. Such a process can already rewrite private state.

type FlatDeepTestRead =
  | Exclude<ReadState<readonly ChatGptTaskJournalRecord[]>, { status: "read" }>
  | {
      status: "read";
      digest: string;
      value: readonly ChatGptTaskJournalRecord[];
      totalBytes: number;
    };

export async function readFlatDeepTestRecords(
  state: string,
): Promise<FlatDeepTestRead> {
  let handle: FileHandle | undefined;
  let rootSeen = false;
  try {
    const before = await fs.lstat(state, { bigint: true });
    rootSeen = true;
    if (
      !before.isDirectory() ||
      (process.geteuid?.() !== undefined &&
        before.uid !== BigInt(process.geteuid!())) ||
      (before.mode & 0o077n) !== 0n
    )
      return { status: "unreadable", digest: null, reason: "UNSAFE" };
    const key = (info: import("node:fs").BigIntStats) =>
      [info.dev, info.ino, info.mode, info.uid, info.gid, info.ctimeNs].join(
        ":",
      );
    handle = await fs.open(
      state,
      fsConstants.O_RDONLY |
        (fsConstants.O_DIRECTORY ?? 0) |
        NO_FOLLOW |
        CLOSE_ON_EXEC,
    );
    const rootIdentity = key(before);
    if (key(await handle.stat({ bigint: true })) !== rootIdentity)
      throw new Error("CHANGED");
    const names = (await fs.readdir(state))
      .filter((name) => name.startsWith(DEEP_TEST_JOURNAL_PREFIX))
      .sort();
    if (
      names.some(
        (name) =>
          !name.endsWith(".json") ||
          !ChatGptTaskJournalOperationIdSchema.safeParse(
            name.slice(DEEP_TEST_JOURNAL_PREFIX.length, -5),
          ).success,
      )
    )
      return { status: "unreadable", digest: null, reason: "MALFORMED" };
    if (names.length > MAX_DEEP_TEST_HISTORY_RECORDS)
      return { status: "unreadable", digest: null, reason: "OVERSIZED" };
    const records: ChatGptTaskJournalRecord[] = [];
    let totalBytes = 0n;
    const digest = createHash("sha256")
      .update(
        [before.dev, before.ino, before.mode, before.uid, before.gid].join(":"),
      )
      .update("\0");
    for (const name of names) {
      const id = name.slice(DEEP_TEST_JOURNAL_PREFIX.length, -5);
      const file = path.join(state, name);
      const fileBefore = await fs.lstat(file, { bigint: true });
      totalBytes += fileBefore.size;
      if (totalBytes > BigInt(MAX_DEEP_TEST_HISTORY_BYTES))
        return { status: "unreadable", digest: null, reason: "OVERSIZED" };
      const fileIdentity = [
        fileBefore.dev,
        fileBefore.ino,
        fileBefore.mode,
        fileBefore.uid,
        fileBefore.gid,
        fileBefore.ctimeNs,
      ].join(":");
      const entry = await readState(
        file,
        taskJournal,
        MAX_CHATGPT_TASK_JOURNAL_BYTES,
      );
      if (entry.status !== "read")
        return {
          status: "unreadable",
          digest: null,
          reason: entry.status === "absent" ? "INCOMPLETE" : entry.reason,
        };
      if (entry.value.operationId !== id || entry.value.kind !== "readonly")
        return { status: "unreadable", digest: null, reason: "MALFORMED" };
      const fileAfter = await fs.lstat(file, { bigint: true });
      if (
        [
          fileAfter.dev,
          fileAfter.ino,
          fileAfter.mode,
          fileAfter.uid,
          fileAfter.gid,
          fileAfter.ctimeNs,
        ].join(":") !== fileIdentity
      )
        throw new Error("CHANGED");
      digest
        .update(name)
        .update("\0")
        .update(fileIdentity)
        .update("\0")
        .update(entry.digest)
        .update("\0");
      records.push(entry.value);
    }
    if (
      key(await handle.stat({ bigint: true })) !== rootIdentity ||
      key(await fs.lstat(state, { bigint: true })) !== rootIdentity
    )
      throw new Error("CHANGED");
    return {
      status: "read",
      digest: digest.digest("hex"),
      value: records,
      totalBytes: Number(totalBytes),
    };
  } catch (error) {
    return (error as NodeJS.ErrnoException).code === "ENOENT" && !rootSeen
      ? { status: "absent", digest: null }
      : { status: "unreadable", digest: null, reason: "UNSAFE" };
  } finally {
    await handle?.close();
  }
}

async function readLegacyConfig(state: string): Promise<ReadState<never>> {
  // Presence only: never open a legacy FIFO or decode a legacy config.
  try {
    await fs.lstat(path.join(state, "product-settings.json"));
    return {
      status: "unreadable",
      digest: "legacy-config-present",
      reason: "CONFIG_RENAME_REQUIRED",
    };
  } catch (error) {
    return (error as NodeJS.ErrnoException)?.code === "ENOENT"
      ? { status: "absent", digest: null }
      : { status: "unreadable", digest: null, reason: "UNSAFE" };
  }
}

async function readStateFiles(state: string) {
  // Keep the original sequential order and per-writer decode limits.
  return {
    "live-tasks": await readState(
      path.join(state, "live-tasks", LIVE_TASK_FILE_NAME),
      liveTasks,
      MAX_LIVE_TASK_BYTES,
    ),
    "chatgpt-task-journal": await readState(
      path.join(state, "chatgpt-task-journal", CHATGPT_TASK_JOURNAL_FILE_NAME),
      taskJournal,
      MAX_CHATGPT_TASK_JOURNAL_BYTES,
    ),
    "deep-test-records": await readFlatDeepTestRecords(state),
    "product-settings": await readState(
      path.join(state, "config.json"),
      productSettings,
      PRODUCT_SETTINGS_MAX_BYTES,
    ),
    "legacy-config": await readLegacyConfig(state),
    "last-quit": await readState(
      path.join(state, QUIT_RECEIPT_FILE_NAME),
      quitReceipt,
      MAX_QUIT_RECEIPT_BYTES,
    ),
    running: await readState(
      path.join(state, RUN_MARKER_FILE_NAME),
      runMarker,
      MAX_RUN_MARKER_BYTES,
    ),
  };
}

// The state files are read one after another, so a generation that admits a
// turn between two of those reads could be classified from a mix of its
// before and after. The files are therefore read twice and the decision is
// taken only on a state whose bytes did not change between the two reads;
// `options.beforeConfirmation` is the seam between them, used by tests to
// change the state meanwhile.
//
// `options.bootTime` (this machine's boot time as `currentBootTimeMs`
// reports it, or null when it cannot be read), `options.isAlive` and
// `options.processStart` (one pid's `ps -o lstart=` reading) are the run
// marker's probes; a caller that leaves them out gets the real machine.
export async function activationObligations(
  userData: string,
  options: ActivationObligationsOptions = {},
): Promise<ActivationObligationsReport> {
  if (!path.isAbsolute(userData)) {
    throw new Error("PROMOTION_USER_DATA_NOT_ABSOLUTE");
  }
  const state = path.join(userData, promotionStateDirectory(userData));
  const obligations: string[] = [];
  const unreadable: string[] = [];

  const first = await readStateFiles(state);
  await options.beforeConfirmation?.();
  const confirmed = await readStateFiles(state);
  const changed = STATE_FILES.filter(
    (name) =>
      first[name].status !== confirmed[name].status ||
      first[name].digest !== confirmed[name].digest,
  );

  const tasks = confirmed["live-tasks"];
  if (tasks.status === "unreadable")
    unreadable.push(`live-tasks:${tasks.reason}`);
  else if (tasks.status === "read") {
    const list = tasks.value.tasks;
    const running = list.filter((task) => task.lifecycle === "running").length;
    const unknown = list.filter(
      (task) => task.lifecycle === "outcome_unknown",
    ).length;
    const agentRunning = list.filter(
      (task) => task.agent?.phase === "running",
    ).length;
    const agentUndelivered = list.filter(
      (task) =>
        task.agent?.phase === "completed" &&
        task.agent.parentDelivery !== "acknowledged",
    ).length;
    if (running > 0) obligations.push(`TASK_RUNNING:${running}`);
    if (unknown > 0) obligations.push(`TASK_OUTCOME_UNKNOWN:${unknown}`);
    if (agentRunning > 0) obligations.push(`AGENT_RUNNING:${agentRunning}`);
    if (agentUndelivered > 0) {
      obligations.push(`AGENT_RESULT_UNDELIVERED:${agentUndelivered}`);
    }
  }

  const journal = confirmed["chatgpt-task-journal"];
  if (journal.status === "unreadable")
    unreadable.push(`chatgpt-task-journal:${journal.reason}`);
  else if (journal.status === "read") {
    const phase = journal.value.phase;
    if (phase === "dispatch_intent" || phase === "result_retained") {
      obligations.push(`CHATGPT_DELIVERY_PENDING:${phase}`);
    } else if (phase === "prepared") {
      obligations.push("CHATGPT_DISPATCH_PREPARED");
    }
  }

  const flatDeepTests = confirmed["deep-test-records"];
  if (flatDeepTests.status === "unreadable")
    unreadable.push(`deep-test-records:${flatDeepTests.reason}`);
  else if (flatDeepTests.status === "read") {
    const outstanding = flatDeepTests.value.filter(
      (entry) =>
        entry.phase !== "delivery_acknowledged" &&
        !(
          options.allowSettledDeepTestResults === true &&
          entry.kind === "readonly" &&
          entry.phase === "result_retained" &&
          entry.result !== null &&
          entry.result.attachmentCount === 0 &&
          entry.result.totalBytes === 0 &&
          entry.result.stagingCleanup === null &&
          ["completed", "failed_before_submit", "not_authenticated"].includes(
            entry.result.state,
          )
        ),
    ).length;
    if (outstanding > 0) obligations.push(`DEEP_TEST_PENDING:${outstanding}`);
  }

  if (confirmed["legacy-config"].status !== "absent")
    unreadable.push("legacy-config:CONFIG_RENAME_REQUIRED");
  const settings = confirmed["product-settings"];
  if (settings.status === "unreadable")
    unreadable.push(`product-settings:${settings.reason}`);
  else if (settings.status === "read" && settings.value.computer.pendingEdit) {
    obligations.push(
      `EDIT_DELIVERY_PENDING:${settings.value.computer.pendingEdit.operationId}`,
    );
  }

  const quit = confirmed["last-quit"];
  if (quit.status === "unreadable") unreadable.push(`last-quit:${quit.reason}`);
  else if (quit.status === "read" && !quit.value.drained) {
    obligations.push(
      `QUIT_UNCONFIRMED:${quit.value.unconfirmed.join(",") || "unknown"}`,
    );
  }

  // The run marker is written at app start and removed only after a
  // confirmed drain (see `run-marker.ts`). Present, it means the app is
  // still running (a live pid, written on this boot, whose process start
  // time still matches the marker's) or it stopped without confirming its
  // drain (a dead pid, a pid from another boot, or a pid reused within this
  // boot by another process). A marker whose boot or whose process start
  // time cannot be established on either side is not classified at all: it
  // is reported unreadable rather than guessed at.
  const marker = confirmed["running"];
  if (marker.status === "unreadable") {
    unreadable.push(`running:${marker.reason}`);
  } else if (marker.status === "read") {
    const verdict = classifyRunMarker(marker.value, {
      bootTime:
        options.bootTime === undefined ? currentBootTimeMs() : options.bootTime,
      isAlive: options.isAlive ?? processAlive,
      processStart: options.processStart ?? readProcessStart,
    });
    if (verdict === "running") {
      obligations.push(`APP_RUNNING:${marker.value.pid}`);
    } else if (verdict === "crashed") {
      obligations.push("QUIT_UNCONFIRMED:crash");
    } else {
      unreadable.push("running:BOOT_UNKNOWN");
    }
  }

  return {
    schema: PROMOTION_OBLIGATIONS_SCHEMA,
    userData,
    obligations,
    unreadable,
    changed,
    // Only a state that could be read in full, held still while it was read,
    // and owes nothing is drained.
    drained:
      obligations.length === 0 &&
      unreadable.length === 0 &&
      changed.length === 0,
  };
}

// Where the product keeps its state for an owner home: Electron's default
// user-data directory for the app name the desktop sets.
export function promotionUserData(home: string): string {
  if (!path.isAbsolute(home)) throw new Error("PROMOTION_HOME_NOT_ABSOLUTE");
  return path.join(
    home,
    "Library",
    "Application Support",
    "io.github.legrch.farol",
  );
}

export function assertActivationDrained(
  report: Pick<ActivationObligationsReport, "unreadable" | "obligations"> & {
    changed?: readonly string[];
  },
): void {
  if (report.unreadable.length > 0) {
    throw new Error(
      `PROMOTION_STATE_UNREADABLE:${report.unreadable.join(",")}`,
    );
  }
  const changed = report.changed ?? [];
  if (changed.length > 0) {
    throw new Error(`PROMOTION_STATE_CHANGED:${changed.join(",")}`);
  }
  if (report.obligations.length > 0) {
    throw new Error(`PROMOTION_DRAIN_REQUIRED:${report.obligations.join(",")}`);
  }
}
