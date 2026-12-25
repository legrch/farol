import { randomUUID } from "node:crypto";
import fs from "node:fs/promises";
import path from "node:path";

// The files an atomic write renames into place. One that a dead write left holds
// what its target was to hold, a secret among it.

const UUID =
  /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/u;
// The temporaries this process is writing now: they are no leftovers.
const writing = new Set<string>();
// Another Farol may write beside the same Codex config. No write takes this long.
const IN_USE_MILLISECONDS = 60_000;

/** A fresh name beside `target` for the bytes of one atomic write. */
export function claimTemporary(target: string): string {
  const temporary = path.join(
    path.dirname(target),
    `.${path.basename(target)}.${randomUUID()}.tmp`,
  );
  writing.add(temporary);
  return temporary;
}

/** Removes such a file, if the write did not already rename it away. */
export async function releaseTemporary(temporary: string): Promise<void> {
  await fs.rm(temporary, { force: true }).catch(() => undefined);
  writing.delete(temporary);
}

/** Takes every step, whatever became of the others, then throws the first failure. */
export async function takeEach(
  steps: readonly (() => Promise<void>)[],
): Promise<void> {
  const failures: unknown[] = [];
  for (const step of steps)
    await step().catch((error: unknown) => failures.push(error));
  if (failures.length > 0) throw failures[0];
}

/**
 * Removes the temporaries that writes of `target` left when their process died:
 * they hold the secret `target` was to hold. Only regular files of this user
 * under exactly the names above; a link is neither followed nor removed. A young
 * one may be the write of another process and is left to a later look. Throws
 * when one stays for either reason, so that nobody says the secret is gone.
 */
export async function sweepTemporaries(target: string): Promise<void> {
  const directory = path.dirname(target);
  const prefix = `.${path.basename(target)}.`;
  const names = await fs.readdir(directory).catch((error: unknown) => {
    if ((error as NodeJS.ErrnoException).code === "ENOENT") return [];
    throw error;
  });
  const left = names
    .filter(
      (name) =>
        name.startsWith(prefix) &&
        name.endsWith(".tmp") &&
        UUID.test(name.slice(prefix.length, -".tmp".length)),
    )
    .map((name) => path.join(directory, name))
    .filter((temporary) => !writing.has(temporary));
  await takeEach(left.map((temporary) => () => sweepTemporary(temporary)));
}

async function sweepTemporary(temporary: string): Promise<void> {
  const info = await fs.lstat(temporary).catch((error: unknown) => {
    if ((error as NodeJS.ErrnoException).code === "ENOENT") return undefined;
    throw error;
  });
  if (!info?.isFile() || info.uid !== (process.geteuid?.() ?? info.uid)) return;
  const age = Date.now() - info.mtimeMs;
  if (age >= 0 && age < IN_USE_MILLISECONDS)
    throw new Error("A temporary file here may still be in use.");
  await fs.rm(temporary, { force: true });
}
