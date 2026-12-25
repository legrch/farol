import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, beforeEach, describe, expect, it } from "vitest";
import { CODEX_TASK_LIFETIME_MS, issuedCodexTasks } from "./journal";

// Disposable folders only. What an update does with the answer is tested in
// tests/integration/installed-computer-drain.test.ts.
const now = 1_800_000_000_000;
const old = (now - CODEX_TASK_LIFETIME_MS) / 1_000;
let root: string;
let journal: string;
beforeEach(async () => {
  root = await fs.realpath(
    await fs.mkdtemp(path.join(os.tmpdir(), "farol-issued-")),
  );
  journal = path.join(root, "codex-task-journal");
  await fs.mkdir(journal, { mode: 0o700 });
});
afterEach(() => fs.rm(root, { recursive: true, force: true }));

/** One task with its records, all written `at` seconds. */
async function task(name: string, records: number, at: number) {
  const held = path.join(journal, name);
  await fs.mkdir(held, { mode: 0o700 });
  for (let index = 0; index < records; index++) {
    const record = path.join(held, `${index}.json`);
    await fs.writeFile(record, "{", { mode: 0o600 });
    await fs.utimes(record, at, at);
  }
  await fs.utimes(held, at, at);
}
const young = () => issuedCodexTasks(journal, CODEX_TASK_LIFETIME_MS, now);

describe("the Codex tasks an earlier release issued", () => {
  it("are none where there is no journal", async () => {
    await fs.rmdir(journal);
    expect(await young()).toEqual([]);
  });

  it("are young until a whole lifetime is over since the newest record", async () => {
    await task("over", 2, old);
    await task("running", 2, old + 1);
    expect(await young()).toEqual(["running"]);
    expect(
      (
        await issuedCodexTasks(journal, Number.POSITIVE_INFINITY, now)
      ).toSorted(),
    ).toEqual(["over", "running"]);
  });

  it("are young where there are more records than are read", async () => {
    await task("full", 80, old);
    await task("overfull", 81, old);
    expect(await young()).toEqual(["overfull"]);
  });

  it("are not listed through a link or a folder that is not private", async () => {
    const link = path.join(root, "link");
    await fs.symlink(journal, link);
    await expect(
      issuedCodexTasks(link, CODEX_TASK_LIFETIME_MS, now),
    ).rejects.toThrow("HANDOFF_JOURNAL_ROOT_UNSAFE");
    await fs.chmod(journal, 0o750);
    await expect(young()).rejects.toThrow("HANDOFF_JOURNAL_ROOT_UNSAFE");
  });
});
