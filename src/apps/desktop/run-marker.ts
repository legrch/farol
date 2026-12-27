import { execFileSync } from "node:child_process";
import { randomUUID } from "node:crypto";
import { constants as fsConstants, type Stats } from "node:fs";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { z } from "zod";

// The run marker: `farol-state/running.json`, written by the desktop
// as the first thing it does once Electron is ready and removed only after a
// quit whose drain was confirmed (`QuitDrainReceipt.drained === true`). Its
// presence therefore means one of two things and nothing else: this
// generation is still running, or it stopped without confirming its drain —
// a crash, a kill, a power loss, or a quit whose receipt could not be
// written. A clean `last-quit.json` on its own cannot tell those apart: a
// crash leaves the previous quit's clean receipt exactly where it was, and
// a promotion that trusted it would place a new generation over state the
// old one may still be writing.
//
// The reader (`tooling/promotion-obligations.mjs`) decides between the two
// with the pid and the boot time recorded here:
//
// - `pid` liveness is `process.kill(pid, 0)`. ESRCH means no such process:
//   the writer is gone and its quit was never confirmed. Any other error —
//   in practice EPERM, a process this user may not signal — counts as
//   alive: the process exists, and refusing a promotion because a process
//   might be the app is the closed outcome; treating it as dead would be the
//   one that places over a running generation.
// - `bootTime` protects the pid check against pid reuse across reboots. A
//   pid is only unique within one boot: after a restart the kernel hands
//   the same numbers out again, so a marker left by a crash could name a
//   pid that is now, say, a shell or a daemon, and liveness alone would call
//   the crashed generation "running" for as long as that unrelated process
//   lives. A marker whose boot time is not this boot's is a crash, whatever
//   its pid is doing now.
// - `processStart` helps detect pid reuse *within* one boot (S35-H1-3).
//   It is the exact `ps -o lstart= -p <pid>` string kept verbatim. A match
//   on a live pid is `running`. `ps` prints it in the machine's zone, so
//   after the owner changes zone the writer reads differently; it is then
//   recognised by the instant it started at (`sameInstant`). Any other
//   mismatch is `boot_unknown`: older builds inherited locale and timezone,
//   so even a canonical-looking timestamp can differ for the same live
//   process. This may refuse promotion for a
//   reused pid until its marker is reconciled, but cannot admit a second
//   generation over a live writer. Unreadable `ps` is also `boot_unknown`.
//
// What `processStart` does NOT close, and why that is accepted (S35-H1R).
// `ps -o lstart=` prints whole seconds ("Sun Sep 20 14:42:06 2026"), so two
// processes that started inside the same wall-clock second read identically.
// A pid reused within that one second by a process that also happens to
// wear the crashed writer's number is therefore indistinguishable from the
// writer, and the marker is classified `running`. Both halves of that are
// deliberate:
//
// - The direction is fail-closed. The wrong answer this residual can
//   produce is `running` for a generation that crashed — a promotion
//   refused. It cannot produce `crashed` for a generation that is running,
//   which is the outcome that would place over a live app's state. The
//   owner clears a false `running` by starting the app and quitting it
//   normally, which removes the marker on a confirmed drain.
// - There is no cheaper exact identity available here. A process's real
//   unique identity on macOS is its kernel start timestamp at microsecond
//   resolution (`proc_pidinfo`/`KERN_PROC`), reachable only from native
//   code; this module is plain TypeScript that Node's unflagged type
//   stripping must be able to load from a `.mjs` CLI, and it deliberately
//   shells out to nothing but `/bin/ps` with fixed arguments. Adding
//   another `ps` column (`command=`, `etime=`) would narrow the window
//   without closing it — still whole seconds, still not an identity — while
//   changing the recorded string shape that older markers are compared
//   against. The residual is left documented rather than half-closed.
//
// Boot time is `Date.now() - os.uptime() * 1000`, rounded to whole seconds
// because `os.uptime()` itself is whole seconds, and compared with a small
// tolerance because the two readings are taken at different instants and
// the wall clock may be stepped between them. A writer that cannot read
// the uptime (a sandbox that denies the sysctl behind it) records `null`;
// the reader then cannot prove the boot and reports the marker unreadable
// rather than guessing.
//
// Plain module by design: no class, no parameter properties, no enum, no
// relative import, so Node's unflagged type stripping can load it from the
// `.mjs` CLI.

export const RUN_MARKER_FILE_NAME = "running.json";
export const MAX_RUN_MARKER_BYTES = 4 * 1_024;
export const SAME_BOOT_TOLERANCE_MS = 5_000;
const BOOT_TIME_GRANULARITY_MS = 1_000;
const NO_FOLLOW = fsConstants.O_NOFOLLOW ?? 0;
const CLOSE_ON_EXEC =
  (fsConstants as typeof fsConstants & { O_CLOEXEC?: number }).O_CLOEXEC ?? 0;

const canonicalTimestampSchema = z
  .string()
  .max(64)
  .refine((value) => {
    const parsed = new Date(value);
    return !Number.isNaN(parsed.valueOf()) && parsed.toISOString() === value;
  });

export const RunMarkerSchema = z.strictObject({
  schema: z.literal(1),
  pid: z
    .number()
    .int()
    .positive()
    .max(2 ** 31 - 1),
  startedAt: canonicalTimestampSchema,
  // Milliseconds since the epoch at which the writer's machine booted,
  // rounded to whole seconds; null when the writer could not read it.
  bootTime: z.number().int().nonnegative().nullable(),
  // The writer's own `ps -o lstart= -p <pid>` line, trimmed, or null when
  // that reading could not be taken. A marker written by a build that did
  // not record it does not parse, and is therefore reported unreadable
  // rather than classified: the closed outcome, and the one that keeps this
  // field from silently degrading back into a pid-only check.
  processStart: z.string().min(1).max(128).nullable(),
});

export type RunMarker = z.infer<typeof RunMarkerSchema>;

// Kept only by the generation that wrote running.json. The exact bytes
// and identities are never reconstructed from the file seen at Quit.
export type RunWitness = Readonly<{
  marker: string;
  stateDevice: string;
  stateInode: string;
  fileDevice: string;
  fileInode: string;
}>;

export type RunMarkerVerdict = "running" | "crashed" | "boot_unknown";

export type RunMarkerProbe = Readonly<{
  // This machine's boot time as `currentBootTimeMs` reports it, or null
  // when it cannot be read.
  bootTime: number | null;
  isAlive: (pid: number) => boolean;
  // This machine's `ps -o lstart= -p <pid>` reading for one pid right now,
  // or null when `ps` is unavailable or answers nothing for it. Injected so
  // a test can drive every branch without a real process of its own. With
  // "UTC0" it is the same reading in that zone.
  processStart: (pid: number, zone?: "UTC0") => string | null;
}>;

export type RunMarkerUnreadableReason =
  | "SYMLINK"
  | "UNSAFE"
  | "OVERSIZED"
  | "CORRUPT"
  | "UNKNOWN_VERSION"
  | "MALFORMED";

export type RunMarkerRead =
  | Readonly<{ status: "absent" }>
  | Readonly<{ status: "unreadable"; reason: RunMarkerUnreadableReason }>
  | Readonly<{ status: "read"; marker: RunMarker }>;

export type RunMarkerRemoval =
  | Readonly<{ removed: true }>
  | Readonly<{
      removed: false;
      reason: "ABSENT" | "OTHER_PID" | RunMarkerUnreadableReason;
    }>;

function markerError(code: string): never {
  throw new Error(code);
}

function isPlainObject(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

function isPrivateFile(info: Stats): boolean {
  const effectiveUser = process.geteuid?.();
  return (
    info.isFile() &&
    info.nlink === 1 &&
    (effectiveUser === undefined || info.uid === effectiveUser) &&
    (info.mode & 0o077) === 0
  );
}

export function currentBootTimeMs(
  now: number = Date.now(),
  uptimeSeconds: () => number = os.uptime,
): number | null {
  let uptime: number;
  try {
    uptime = uptimeSeconds();
  } catch {
    return null;
  }
  if (!Number.isFinite(uptime) || uptime < 0) return null;
  const boot = now - uptime * 1_000;
  if (boot < 0) return null;
  return Math.round(boot / BOOT_TIME_GRANULARITY_MS) * BOOT_TIME_GRANULARITY_MS;
}

export function processAlive(pid: number): boolean {
  try {
    process.kill(pid, 0);
    return true;
  } catch (error) {
    return (error as NodeJS.ErrnoException).code !== "ESRCH";
  }
}

/**
 * One pid's start time as `ps` prints it (`-o lstart=`), trimmed, or null
 * when `ps` cannot be run, exits non-zero, or prints nothing. The string is
 * a token compared for equality with the one the marker recorded; only when
 * that fails is it read as a wall clock, against the UTC reading (`zone`), to
 * tell a changed time zone from another process. `execFileSync` with a
 * fixed absolute path and fixed arguments: nothing here takes a caller's
 * command.
 *
 * Its resolution is one second, which leaves the residual the module
 * comment above describes: two processes started inside the same second
 * read identically. That can only over-report `running`, never
 * `crashed`, so it refuses a promotion rather than placing over a live
 * generation.
 */
export function readProcessStart(pid: number, zone?: "UTC0"): string | null {
  if (!Number.isSafeInteger(pid) || pid <= 0) return null;
  let printed: string;
  try {
    printed = execFileSync("/bin/ps", ["-o", "lstart=", "-p", String(pid)], {
      encoding: "utf8",
      stdio: ["ignore", "pipe", "ignore"],
      timeout: 5_000,
      // The writer and the independent updater reader must use identical ps output.
      env: {
        PATH: "/usr/bin:/bin",
        LC_ALL: "C",
        ...(zone ? { TZ: zone } : {}),
      },
    });
  } catch {
    return null;
  }
  const trimmed = printed.trim();
  return trimmed.length === 0 || trimmed.length > 128 ? null : trimmed;
}

const PS_START =
  /^\w{3} (Jan|Feb|Mar|Apr|May|Jun|Jul|Aug|Sep|Oct|Nov|Dec) {1,2}(\d{1,2}) (\d\d):(\d\d):(\d\d) (\d{4})$/u;
const MONTHS = "JanFebMarAprMayJunJulAugSepOctNovDec";
// Every zone is a whole number of quarter hours from UTC, at most fourteen
// hours ahead and twelve behind.
const ZONE_STEP_S = 15 * 60;

/** The wall clock a `ps` start names, in seconds as if it were UTC. */
function wallSeconds(token: string): number | null {
  const match = PS_START.exec(token);
  if (!match) return null;
  const [, month, day, hour, minute, second, year] = match;
  return (
    Date.UTC(
      Number(year),
      MONTHS.indexOf(month!) / 3,
      Number(day),
      Number(hour),
      Number(minute),
      Number(second),
    ) / 1_000
  );
}

/**
 * Whether the marker's start, written in a zone the machine may have left,
 * names the instant `utc` names. The writer wrote the marker within a quarter
 * hour of starting, so one instant at or before `startedAt` fits its wall clock
 * in some zone; no process that took the pid later started at it. A marker
 * written more than a quarter hour after the start (admission took longer than
 * 900 s) recovers the wrong instant and stays unconfirmed.
 */
function sameInstant(marker: RunMarker, utc: string): boolean {
  const local = wallSeconds(marker.processStart ?? "");
  const current = wallSeconds(utc);
  if (local === null || current === null) return false;
  const written = Math.floor(Date.parse(marker.startedAt) / 1_000);
  const since = (((written - local) % ZONE_STEP_S) + ZONE_STEP_S) % ZONE_STEP_S;
  const started = written - since;
  const offset = local - started;
  return current === started && offset <= 14 * 3600 && offset >= -12 * 3600;
}

export function sameBoot(
  markerBootTime: number | null,
  currentBootTime: number | null,
): boolean {
  return (
    markerBootTime !== null &&
    currentBootTime !== null &&
    Math.abs(markerBootTime - currentBootTime) <= SAME_BOOT_TOLERANCE_MS
  );
}

/**
 * What a present marker means. A dead pid is a crash on any boot: the
 * writer stopped without confirming its drain. A live pid is the running
 * app only when the marker was written on this boot AND the process
 * wearing that number now is the one that wrote it; on another boot the
 * writer crashed. A same-boot token mismatch is unknown because legacy
 * locale/timezone presentation can differ. When either side's boot time, or either side's
 * process start time, cannot be read, a live pid cannot be attributed at
 * all, and the reader must say so instead of guessing.
 */
export function classifyRunMarker(
  marker: RunMarker,
  probe: RunMarkerProbe,
): RunMarkerVerdict {
  if (!probe.isAlive(marker.pid)) return "crashed";
  if (marker.bootTime === null || probe.bootTime === null) {
    return "boot_unknown";
  }
  if (!sameBoot(marker.bootTime, probe.bootTime)) return "crashed";
  // S35-H1-3: same boot and a live pid is not yet the app. Pids are reused
  // within one boot, so the process now holding this number must be shown
  // to be the one that wrote the marker. `ps` resolves to one second, so a
  // reuse inside that second reads as the writer and is reported `running`
  // — the fail-closed side of the residual documented at the top of this
  // module.
  const current = probe.processStart(marker.pid);
  if (marker.processStart === null || current === null) return "boot_unknown";
  if (current === marker.processStart) return "running";
  const utc = probe.processStart(marker.pid, "UTC0");
  if (utc !== null && sameInstant(marker, utc)) return "running";
  // Older builds inherited locale and timezone. A different presentation can
  // look canonical, so a live pid with a mismatched token remains unconfirmed.
  // A clean Quit removes its marker; no concurrent generation is admitted.
  return "boot_unknown";
}

async function ensureRoot(stateRoot: string): Promise<void> {
  await fs.mkdir(stateRoot, { recursive: true, mode: 0o700 });
  const info = await fs.lstat(stateRoot);
  const effectiveUser = process.geteuid?.();
  if (
    !info.isDirectory() ||
    info.isSymbolicLink() ||
    (effectiveUser !== undefined && info.uid !== effectiveUser)
  ) {
    markerError("RUN_MARKER_ROOT_UNSAFE");
  }
  if ((info.mode & 0o077) !== 0) await fs.chmod(stateRoot, 0o700);
}

async function syncRoot(stateRoot: string): Promise<void> {
  const directory = await fs.open(
    stateRoot,
    fsConstants.O_RDONLY |
      (fsConstants.O_DIRECTORY ?? 0) |
      NO_FOLLOW |
      CLOSE_ON_EXEC,
  );
  try {
    await directory.sync();
  } finally {
    await directory.close();
  }
}

export function runMarkerPath(stateRoot: string): string {
  if (!path.isAbsolute(stateRoot)) markerError("RUN_MARKER_ROOT_NOT_ABSOLUTE");
  return path.join(stateRoot, RUN_MARKER_FILE_NAME);
}

/**
 * Writes the marker the way every private state file here is written: a
 * private temporary file created next to the target, synced, renamed over
 * it, never a direct write a concurrent reader could see half-written or a
 * symlinked target could redirect. Replaces a marker a previous run left
 * behind; refuses to replace anything that is not a private regular file.
 */
export async function writeRunMarker(
  stateRoot: string,
  input: Parameters<typeof writeOwnedRunMarker>[1],
): Promise<RunMarker> {
  return (await writeOwnedRunMarker(stateRoot, input)).marker;
}

export async function writeOwnedRunMarker(
  stateRoot: string,
  input: Readonly<{
    pid: number;
    now: number;
    bootTime: number | null;
    // The writer's own start time as `readProcessStart` reads it. Recorded
    // at write so the reader can prove the pid still names this process.
    processStart: string | null;
  }>,
): Promise<Readonly<{ marker: RunMarker; witness: RunWitness }>> {
  const target = runMarkerPath(stateRoot);
  // Every desktop generation publishes this obligation, including historical
  // coreless builds. A retained maintenance intent fences all of them before
  // creating or replacing runtime state; unreadable is never absent.
  const recoveryPending = await fs
    .lstat(path.join(stateRoot, "go-core.empty-recovery.pending"))
    .then(
      () => true,
      (error: unknown) => {
        if ((error as NodeJS.ErrnoException).code === "ENOENT") return false;
        throw error;
      },
    );
  if (recoveryPending) markerError("DESKTOP_EMPTY_RECOVERY_PENDING");
  const marker = RunMarkerSchema.parse({
    schema: 1,
    pid: input.pid,
    startedAt: new Date(input.now).toISOString(),
    bootTime: input.bootTime,
    processStart: input.processStart,
  });
  await ensureRoot(stateRoot);
  const state = await fs.lstat(stateRoot, { bigint: true });
  try {
    if (!isPrivateFile(await fs.lstat(target)))
      markerError("RUN_MARKER_UNSAFE");
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code !== "ENOENT") throw error;
  }
  const serialized = `${JSON.stringify(marker)}\n`;
  const temporary = path.join(
    stateRoot,
    `.${RUN_MARKER_FILE_NAME}.${randomUUID()}.tmp`,
  );
  let handle;
  let temporaryOwned = false;
  try {
    handle = await fs.open(
      temporary,
      fsConstants.O_WRONLY |
        fsConstants.O_CREAT |
        fsConstants.O_EXCL |
        NO_FOLLOW |
        CLOSE_ON_EXEC,
      0o600,
    );
    temporaryOwned = true;
    await handle.chmod(0o600);
    await handle.writeFile(serialized, "utf8");
    await handle.sync();
    const file = await handle.stat({ bigint: true });
    await handle.close();
    handle = undefined;
    await fs.rename(temporary, target);
    temporaryOwned = false;
    await syncRoot(stateRoot);
    const witness = Object.freeze({
      marker: serialized,
      stateDevice: String(state.dev),
      stateInode: String(state.ino),
      fileDevice: String(file.dev),
      fileInode: String(file.ino),
    });
    await requireRunMarker(stateRoot, witness);
    return { marker, witness };
  } finally {
    await handle?.close().catch(() => undefined);
    if (temporaryOwned)
      await fs.rm(temporary, { force: true }).catch(() => undefined);
  }
}

export async function requireRunMarker(
  stateRoot: string,
  witness: RunWitness,
): Promise<void> {
  const target = runMarkerPath(stateRoot);
  const state = await fs.lstat(stateRoot, { bigint: true });
  if (
    !state.isDirectory() ||
    (state.mode & 0o077n) !== 0n ||
    String(state.dev) !== witness.stateDevice ||
    String(state.ino) !== witness.stateInode
  )
    markerError("RUN_MARKER_ROOT_CHANGED");
  const handle = await fs.open(
    target,
    fsConstants.O_RDONLY | NO_FOLLOW | CLOSE_ON_EXEC | fsConstants.O_NONBLOCK,
  );
  try {
    const file = await handle.stat({ bigint: true });
    const exact = Buffer.from(witness.marker, "utf8");
    if (
      !isPrivateFile(await handle.stat()) ||
      file.size !== BigInt(exact.length) ||
      exact.length > MAX_RUN_MARKER_BYTES ||
      String(file.dev) !== witness.fileDevice ||
      String(file.ino) !== witness.fileInode
    )
      markerError("RUN_MARKER_CHANGED");
    const buffer = Buffer.alloc(exact.length + 1);
    const { bytesRead } = await handle.read(buffer, 0, buffer.length, 0);
    const named = await fs.lstat(target, { bigint: true });
    if (
      bytesRead !== exact.length ||
      !buffer.subarray(0, bytesRead).equals(exact) ||
      file.dev !== named.dev ||
      file.ino !== named.ino ||
      file.ctimeNs !== named.ctimeNs ||
      file.mtimeNs !== named.mtimeNs ||
      file.size !== named.size
    )
      markerError("RUN_MARKER_CHANGED");
  } finally {
    await handle.close();
  }
}

/**
 * Reads the marker with the same private-file discipline the promotion
 * reader applies, so the app and the CLI agree on what counts as a marker.
 */
export async function readRunMarker(stateRoot: string): Promise<RunMarkerRead> {
  const target = runMarkerPath(stateRoot);
  let handle;
  try {
    handle = await fs.open(
      target,
      fsConstants.O_RDONLY | NO_FOLLOW | CLOSE_ON_EXEC,
    );
  } catch (error) {
    const code = (error as NodeJS.ErrnoException).code;
    if (code === "ENOENT") return { status: "absent" };
    if (code === "ELOOP") return { status: "unreadable", reason: "SYMLINK" };
    return { status: "unreadable", reason: "UNSAFE" };
  }
  let text: string;
  try {
    const info = await handle.stat();
    if (!isPrivateFile(info)) return { status: "unreadable", reason: "UNSAFE" };
    if (info.size > MAX_RUN_MARKER_BYTES) {
      return { status: "unreadable", reason: "OVERSIZED" };
    }
    text = await handle.readFile("utf8");
  } finally {
    await handle.close();
  }
  let value: unknown;
  try {
    value = JSON.parse(text);
  } catch {
    return { status: "unreadable", reason: "CORRUPT" };
  }
  const parsed = RunMarkerSchema.safeParse(value);
  if (parsed.success) return { status: "read", marker: parsed.data };
  if (
    isPlainObject(value) &&
    value["schema"] !== undefined &&
    value["schema"] !== 1
  ) {
    return { status: "unreadable", reason: "UNKNOWN_VERSION" };
  }
  return { status: "unreadable", reason: "MALFORMED" };
}

/**
 * Removes the marker this process wrote, and only that one: a marker that
 * names another pid, or that is not a private regular marker any more, is
 * left in place so a promotion refuses on it instead of trusting a receipt.
 * Called after a confirmed drain only; an unconfirmed quit never calls it.
 */
export async function removeRunMarker(
  stateRoot: string,
  pid: number,
  witness?: RunWitness,
  permitRemoval?: () => boolean,
): Promise<RunMarkerRemoval> {
  const target = runMarkerPath(stateRoot);
  const current = await readRunMarker(stateRoot);
  if (current.status === "absent") return { removed: false, reason: "ABSENT" };
  if (current.status === "unreadable") {
    return { removed: false, reason: current.reason };
  }
  if (current.marker.pid !== pid)
    return { removed: false, reason: "OTHER_PID" };
  if (witness) await requireRunMarker(stateRoot, witness);
  if (permitRemoval && !permitRemoval())
    return { removed: false, reason: "UNSAFE" };
  try {
    await fs.unlink(target);
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code === "ENOENT") {
      return { removed: false, reason: "ABSENT" };
    }
    throw error;
  }
  await syncRoot(stateRoot);
  return { removed: true };
}
