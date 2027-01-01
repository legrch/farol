import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, beforeEach, describe, expect, it } from "vitest";

import { privateRoot, snapshot, unchanged } from "./files";

let root = "";
let file = "";

beforeEach(async () => {
  root = await fs.realpath(
    await fs.mkdtemp(path.join(os.tmpdir(), "farol-recovery-files-")),
  );
  await fs.chmod(root, 0o700);
  file = path.join(root, "running.json");
  await fs.writeFile(file, "record", { mode: 0o600 });
  await fs.chmod(file, 0o600);
});
afterEach(async () => {
  await fs.rm(root, { recursive: true, force: true });
});

describe("private recovery reads", () => {
  it("returns the bytes and identity of an owner-only file", async () => {
    const stat = await fs.stat(file);
    expect(await snapshot(file, 6)).toEqual({
      bytes: Buffer.from("record"),
      device: stat.dev,
      inode: stat.ino,
    });
  });

  it("refuses a file that is shared, linked twice, oversized or a symlink", async () => {
    await expect(snapshot(file, 5)).rejects.toThrow(
      "EMPTY_CHAT_RECOVERY_FILE_UNSAFE",
    );
    await fs.chmod(file, 0o640);
    await expect(snapshot(file, 6)).rejects.toThrow(
      "EMPTY_CHAT_RECOVERY_FILE_UNSAFE",
    );
    await fs.chmod(file, 0o600);
    await fs.link(file, path.join(root, "second"));
    await expect(snapshot(file, 6)).rejects.toThrow(
      "EMPTY_CHAT_RECOVERY_FILE_UNSAFE",
    );
    await fs.symlink(file, path.join(root, "alias"));
    await expect(snapshot(path.join(root, "alias"), 6)).rejects.toMatchObject({
      code: "ELOOP",
    });
  });

  it("refuses rewritten bytes and a replacement with the same bytes", async () => {
    const original = await snapshot(file, 6);
    await expect(unchanged(file, original)).resolves.toBeUndefined();
    await fs.writeFile(file, "change");
    await expect(unchanged(file, original)).rejects.toThrow(
      "EMPTY_CHAT_RECOVERY_STATE_CHANGED",
    );
    const next = path.join(root, "next");
    await fs.writeFile(next, "record", { mode: 0o600 });
    await fs.rename(next, file);
    await expect(unchanged(file, original)).rejects.toThrow(
      "EMPTY_CHAT_RECOVERY_STATE_CHANGED",
    );
  });

  it("accepts only an owner-only directory named by its real path", async () => {
    const stat = await fs.stat(root);
    expect(await privateRoot(root)).toEqual({ dev: stat.dev, ino: stat.ino });
    const alias = path.join(root, "alias");
    await fs.symlink(root, alias);
    for (const refused of [alias, file])
      await expect(privateRoot(refused)).rejects.toThrow(
        "EMPTY_CHAT_RECOVERY_ROOT_UNSAFE",
      );
    await fs.chmod(root, 0o750);
    await expect(privateRoot(root)).rejects.toThrow(
      "EMPTY_CHAT_RECOVERY_ROOT_UNSAFE",
    );
  });
});
