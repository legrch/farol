import type { Stats } from "node:fs";
import fs from "node:fs/promises";
import path from "node:path";

// What an earlier release recorded of the Codex tasks it issued. Nothing writes
// these records any more and nothing reads what is in them: only their age says
// whether such a task may still be under a grant.

/** How long the grant of one task could last. */
export const CODEX_TASK_LIFETIME_MS = 12 * 60 * 60 * 1_000;
/** Entries that hold a project preference, not a task. */
const PREFERENCE =
  /^project-preference-(?:[a-f0-9-]{36}\.json|selections-[a-f0-9]{64})$/u;
const MAX_TASKS = 4096;
const MAX_RECORDS = 80;

/** A private directory of the owner that is no link. */
function safe(stat: Stats): boolean {
  const euid = process.geteuid?.();
  return (
    stat.isDirectory() &&
    (stat.mode & 0o077) === 0 &&
    (euid === undefined || stat.uid === euid)
  );
}

/** When a task, or any record of it, was last written. */
async function lastWritten(task: string): Promise<number> {
  const stat = await fs.lstat(task);
  if (stat.isSymbolicLink()) throw new Error("HANDOFF_JOURNAL_UNSAFE");
  let newest = stat.mtimeMs;
  if (!stat.isDirectory()) return newest;
  let records = 0;
  for await (const record of await fs.opendir(task)) {
    if (++records > MAX_RECORDS) throw new Error("HANDOFF_JOURNAL_SCAN_LIMIT");
    const { mtimeMs } = await fs.lstat(path.join(task, record.name));
    newest = Math.max(newest, mtimeMs);
  }
  return newest;
}

/**
 * Read only, under the caller's exclusive fence: every task whose newest record is
 * younger than `lifetimeMs`, and with no end to it every task there is. Only times
 * are read, so a damaged record ages like any other. A time that cannot be read, or
 * lies in the future, counts as young.
 */
export async function issuedCodexTasks(
  root: string,
  lifetimeMs: number,
  now: number,
): Promise<readonly string[]> {
  const held = await fs.lstat(root).catch((error: NodeJS.ErrnoException) => {
    if (error.code === "ENOENT") return null;
    throw error;
  });
  if (!held) return [];
  if (!safe(held)) throw new Error("HANDOFF_JOURNAL_ROOT_UNSAFE");
  const tasks: string[] = [];
  let entries = 0;
  for await (const { name } of await fs.opendir(root)) {
    if (++entries > MAX_TASKS) throw new Error("HANDOFF_JOURNAL_SCAN_LIMIT");
    if (PREFERENCE.test(name)) continue;
    const newest = await lastWritten(path.join(root, name)).catch(
      () => Number.POSITIVE_INFINITY,
    );
    if (!(now - newest >= lifetimeMs)) tasks.push(name);
  }
  return tasks;
}
