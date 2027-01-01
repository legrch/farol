import { createHash } from "node:crypto";
import { lstat, unlink } from "node:fs/promises";
import path from "node:path";

// An earlier version kept what it asked of a task's Agent in a private file
// under the task's digest. Nothing reads it any more; it goes with its task. The
// task is already gone by then, so nothing here fails the close: a file that
// cannot be removed, or that is not the plain one that version wrote, is left.
export async function removeAgentInput(
  directory: string,
  taskId: string,
): Promise<void> {
  const name = createHash("sha256").update(taskId).digest("hex");
  const target = path.join(directory, `${name}.json`);
  try {
    if (!(await lstat(directory)).isDirectory()) return;
    const file = await lstat(target);
    if (file.isFile() && file.nlink === 1) await unlink(target);
  } catch {
    // Not there, or not ours to remove.
  }
}
