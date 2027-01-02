import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";

import { removeRunMarker, writeOwnedRunMarker } from "../../recovery/marker";
import { parseQuitReceipt, QUIT_RECEIPT_FILE_NAME } from "./receipt";
import { writeQuitReceipt } from "./store";

const AT = "2026-09-20T18:00:00.000Z";
const started = {
  pid: 42,
  now: Date.parse(AT) - 1000,
  bootTime: null,
  processStart: "Sun Sep 20 17:59:59 2026",
};

const roots: string[] = [];

afterEach(async () => {
  await Promise.all(
    roots.splice(0).map(async (root) => {
      await fs.chmod(root, 0o700).catch(() => undefined);
      await fs.rm(root, { recursive: true, force: true });
    }),
  );
});

async function stateRoot(): Promise<string> {
  const base = await fs.realpath(
    await fs.mkdtemp(path.join(os.tmpdir(), "farol-quit-receipt-")),
  );
  roots.push(base);
  return path.join(base, "farol-state");
}

async function ownedRoot() {
  const root = await stateRoot();
  const { witness } = await writeOwnedRunMarker(root, started);
  return { root, witness };
}

const RECEIPT = { drained: true, unconfirmed: [] as readonly string[] };

describe("quit receipt store", () => {
  it("S35-TA-8 writes a private regular file the promotion reader parses, and leaves no temporary behind", async () => {
    const { root, witness } = await ownedRoot();
    await writeQuitReceipt(root, RECEIPT, AT, witness);

    const target = path.join(root, QUIT_RECEIPT_FILE_NAME);
    const info = await fs.lstat(target);
    expect(info.isFile()).toBe(true);
    expect(info.nlink).toBe(1);
    expect(info.mode & 0o777).toBe(0o600);

    // The bytes are the contract's, and the reader agrees with the writer.
    const parsed = parseQuitReceipt(await fs.readFile(target, "utf8"));
    expect(parsed).toEqual({
      ok: true,
      receipt: { schema: 1, at: AT, drained: true, unconfirmed: [] },
    });

    // Only the marker and receipt should remain.
    expect((await fs.readdir(root)).sort()).toEqual(
      [QUIT_RECEIPT_FILE_NAME, "running.json"].sort(),
    );
  });

  it("S35-TA-8 replaces its own previous receipt in place", async () => {
    const { root, witness } = await ownedRoot();
    await writeQuitReceipt(
      root,
      { drained: false, unconfirmed: ["b"] },
      AT,
      witness,
    );
    await writeQuitReceipt(root, RECEIPT, "2026-09-20T18:05:00.000Z", witness);

    const parsed = parseQuitReceipt(
      await fs.readFile(path.join(root, QUIT_RECEIPT_FILE_NAME), "utf8"),
    );
    expect(parsed.ok && parsed.receipt.at).toBe("2026-09-20T18:05:00.000Z");
    expect(parsed.ok && parsed.receipt.drained).toBe(true);
    expect((await fs.readdir(root)).sort()).toEqual(
      [QUIT_RECEIPT_FILE_NAME, "running.json"].sort(),
    );
  });

  // An unsafe target must survive the refused write intact.
  it("S35-TA-8 refuses when the target is a symlink instead of this app's own file", async () => {
    const { root, witness } = await ownedRoot();
    const elsewhere = path.join(root, "elsewhere.json");
    await fs.writeFile(elsewhere, "{}\n", { mode: 0o600 });
    await fs.symlink(elsewhere, path.join(root, QUIT_RECEIPT_FILE_NAME));

    await expect(writeQuitReceipt(root, RECEIPT, AT, witness)).rejects.toThrow(
      "QUIT_RECEIPT_STATE_UNSAFE",
    );
    // The symlink is still a symlink and its target is untouched: the write
    // refused rather than replacing somebody else's arrangement.
    expect(
      (
        await fs.lstat(path.join(root, QUIT_RECEIPT_FILE_NAME))
      ).isSymbolicLink(),
    ).toBe(true);
    expect(await fs.readFile(elsewhere, "utf8")).toBe("{}\n");
  });

  it("S35-TA-8 refuses when the target has a second hard link, so something else still holds it", async () => {
    const { root, witness } = await ownedRoot();
    const target = path.join(root, QUIT_RECEIPT_FILE_NAME);
    await fs.writeFile(target, "{}\n", { mode: 0o600 });
    await fs.link(target, path.join(root, "second-link.json"));

    await expect(writeQuitReceipt(root, RECEIPT, AT, witness)).rejects.toThrow(
      "QUIT_RECEIPT_STATE_UNSAFE",
    );
    expect(await fs.readFile(target, "utf8")).toBe("{}\n");
  });

  it("S35-TA-8 refuses when the target is group- or other-readable", async () => {
    const { root, witness } = await ownedRoot();
    const target = path.join(root, QUIT_RECEIPT_FILE_NAME);
    await fs.writeFile(target, "{}\n", { mode: 0o644 });

    await expect(writeQuitReceipt(root, RECEIPT, AT, witness)).rejects.toThrow(
      "QUIT_RECEIPT_STATE_UNSAFE",
    );
  });

  it("S35-TA-8 refuses when the state directory itself is a symlink", async () => {
    const { root, witness } = await ownedRoot();
    const real = root + ".real";
    await fs.rename(root, real);
    await fs.symlink(real, root);

    await expect(writeQuitReceipt(root, RECEIPT, AT, witness)).rejects.toThrow(
      "RUN_MARKER_ROOT_CHANGED",
    );
    // Nothing was written through the link.
    expect(await fs.readdir(real)).toEqual(["running.json"]);
  });

  it("refuses a state directory made public after startup", async () => {
    const { root, witness } = await ownedRoot();
    await fs.chmod(root, 0o755);
    await expect(writeQuitReceipt(root, RECEIPT, AT, witness)).rejects.toThrow(
      "RUN_MARKER_ROOT_CHANGED",
    );
  });

  it("S35-TA-8 refuses a receipt the reader could not read back, before writing a receipt", async () => {
    const { root, witness } = await ownedRoot();
    const tooMany = Array.from({ length: 64 }, (_, index) => `child-${index}`);

    await expect(
      writeQuitReceipt(
        root,
        { drained: false, unconfirmed: tooMany },
        AT,
        witness,
      ),
    ).rejects.toThrow();
    expect(await fs.readdir(root)).toEqual(["running.json"]);
  });

  it("S35-TA-8 writes the receipt beside an unrelated file already in the state directory, and leaves that file untouched", async () => {
    const { root, witness } = await ownedRoot();
    const sibling = path.join(root, "live-tasks.json");
    await fs.writeFile(sibling, '{"unrelated":true}\n', { mode: 0o600 });

    await writeQuitReceipt(root, RECEIPT, AT, witness);

    expect((await fs.readdir(root)).sort()).toEqual(
      [QUIT_RECEIPT_FILE_NAME, "running.json", "live-tasks.json"].sort(),
    );
    expect(await fs.readFile(sibling, "utf8")).toBe('{"unrelated":true}\n');
    expect(
      parseQuitReceipt(
        await fs.readFile(path.join(root, QUIT_RECEIPT_FILE_NAME), "utf8"),
      ).ok,
    ).toBe(true);
  });

  it("S35-TA-8 leaves the previous receipt intact and parseable when the rename fails after the temporary file already exists", async () => {
    const { root, witness } = await ownedRoot();
    const previousAt = "2026-09-20T17:00:00.000Z";
    await writeQuitReceipt(
      root,
      { drained: true, unconfirmed: [] },
      previousAt,
      witness,
    );
    const target = path.join(root, QUIT_RECEIPT_FILE_NAME);
    const before = await fs.readFile(target, "utf8");

    // Fail the write exactly between "the temporary file exists" and
    // "the rename lands": chmod the directory read-only from inside the
    // real `rename` call, immediately before letting that same real call
    // run, so the rename itself is what the OS refuses (EACCES) instead of a
    // fabricated error standing in for one.
    const originalRename = fs.rename.bind(fs);
    const renameSpy = vi
      .spyOn(fs, "rename")
      .mockImplementationOnce(async (oldPath, newPath) => {
        await fs.chmod(root, 0o500);
        return originalRename(oldPath, newPath);
      });

    try {
      await expect(
        writeQuitReceipt(
          root,
          { drained: false, unconfirmed: ["route-b"] },
          "2026-09-20T17:05:00.000Z",
          witness,
        ),
      ).rejects.toThrow();
    } finally {
      renameSpy.mockRestore();
      await fs.chmod(root, 0o700).catch(() => undefined);
    }

    // The last good receipt must still be there, byte for byte.
    expect(await fs.readFile(target, "utf8")).toBe(before);
    const parsedBefore = parseQuitReceipt(before);
    expect(parsedBefore.ok && parsedBefore.receipt.drained).toBe(true);
    expect(parsedBefore.ok && parsedBefore.receipt.at).toBe(previousAt);
  }, 60_000);

  it("S35-TA-8 a fresh read of the bytes agrees with the writer: parseQuitReceipt sees a drained quit", async () => {
    const { root, witness } = await ownedRoot();
    await writeQuitReceipt(root, RECEIPT, AT, witness);

    // "Restart" means reading the bytes fresh, through the exact readers
    // the rest of the app uses, not through anything this test kept warm.
    const bytes = await fs.readFile(
      path.join(root, QUIT_RECEIPT_FILE_NAME),
      "utf8",
    );
    expect(parseQuitReceipt(bytes)).toEqual({
      ok: true,
      receipt: { schema: 1, at: AT, drained: true, unconfirmed: [] },
    });
  });

  it("S35-TA-8 reads an undrained quit, from the same bytes writeQuitReceipt produced", async () => {
    const { root, witness } = await ownedRoot();
    await writeQuitReceipt(
      root,
      { drained: false, unconfirmed: ["route-b"] },
      AT,
      witness,
    );

    const bytes = await fs.readFile(
      path.join(root, QUIT_RECEIPT_FILE_NAME),
      "utf8",
    );
    expect(parseQuitReceipt(bytes)).toEqual({
      ok: true,
      receipt: { schema: 1, at: AT, drained: false, unconfirmed: ["route-b"] },
    });
  });

  it("S35-TA-8 three sequential quits leave only the third receipt, with no scratch accumulated across the cycles", async () => {
    const { root, witness } = await ownedRoot();
    await writeQuitReceipt(
      root,
      { drained: false, unconfirmed: ["a"] },
      "2026-09-20T18:00:00.000Z",
      witness,
    );
    await writeQuitReceipt(
      root,
      { drained: false, unconfirmed: ["b"] },
      "2026-09-20T18:01:00.000Z",
      witness,
    );
    await writeQuitReceipt(
      root,
      { drained: true, unconfirmed: [] },
      "2026-09-20T18:02:00.000Z",
      witness,
    );

    expect((await fs.readdir(root)).sort()).toEqual(
      [QUIT_RECEIPT_FILE_NAME, "running.json"].sort(),
    );
    const parsed = parseQuitReceipt(
      await fs.readFile(path.join(root, QUIT_RECEIPT_FILE_NAME), "utf8"),
    );
    expect(parsed).toEqual({
      ok: true,
      receipt: {
        schema: 1,
        at: "2026-09-20T18:02:00.000Z",
        drained: true,
        unconfirmed: [],
      },
    });
  });
});

describe("quit receipt with an owned run marker", () => {
  it("leaves only the v1 receipt after marker removal", async () => {
    const { root, witness } = await ownedRoot();
    await writeQuitReceipt(root, RECEIPT, AT, witness);
    const raw = await fs.readFile(path.join(root, QUIT_RECEIPT_FILE_NAME));
    expect(parseQuitReceipt(raw.toString())).toEqual({
      ok: true,
      receipt: { schema: 1, at: AT, ...RECEIPT },
    });
    expect(await removeRunMarker(root, 42, witness, () => true)).toEqual({
      removed: true,
    });
    expect(await fs.readdir(root)).toEqual([QUIT_RECEIPT_FILE_NAME]);
  });
  it.each(["inode", "content", "successor"])(
    "keeps a substituted %s before recording and before removal",
    async (change) => {
      const { root, witness } = await ownedRoot();
      const name = path.join(root, "running.json");
      if (change === "inode") {
        await fs.rename(name, name + ".first");
        await fs.writeFile(name, witness.marker, { mode: 0o600 });
      } else if (change === "successor") {
        await writeOwnedRunMarker(root, { ...started, now: started.now + 100 });
      } else {
        await fs.writeFile(
          name,
          witness.marker.replace("17:59:59", "17:59:58"),
        );
      }
      const before = await fs.readFile(name);
      await expect(
        writeQuitReceipt(root, RECEIPT, AT, witness),
      ).rejects.toThrow("RUN_MARKER_CHANGED");
      await expect(removeRunMarker(root, 42, witness)).rejects.toThrow(
        "RUN_MARKER_CHANGED",
      );
      expect(await fs.readFile(name)).toEqual(before);
      await expect(
        fs.stat(path.join(root, QUIT_RECEIPT_FILE_NAME)),
      ).rejects.toMatchObject({
        code: "ENOENT",
      });
    },
  );
  it("keeps the marker after receipt publication if Force Quit takes over", async () => {
    const { root, witness } = await ownedRoot();
    await writeQuitReceipt(root, RECEIPT, AT, witness);
    expect(
      (await removeRunMarker(root, 42, witness, () => false)).removed,
    ).toBe(false);
    expect(await fs.readFile(path.join(root, "running.json"), "utf8")).toBe(
      witness.marker,
    );
  });
});
