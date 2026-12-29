import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it } from "vitest";

import { firstSettings } from "../support/first-run";
import type { ProductSettings } from "../../apps/desktop/ipc/configuration/contract";
import { ProductSettingsStore } from "../support/settings";

// Private fixture folders, inspected by Go between writes.
const UUID = "12345678-1234-4234-8234-123456789abc";
const MAXIMUM_BYTES = 256 * 1024;

const roots: string[] = [];
afterEach(async () => {
  await Promise.all(
    roots
      .splice(0)
      .map((root) => fs.rm(root, { recursive: true, force: true })),
  );
});

const settings = (revision = 1): ProductSettings => ({
  ...firstSettings(UUID),
  revision,
});

async function fixture() {
  // realpath: the reader refuses a root that is reached through a link.
  const parent = await fs.realpath(
    await fs.mkdtemp(path.join(os.tmpdir(), "farol-store-")),
  );
  roots.push(parent);
  const root = path.join(parent, "state");
  const store = new ProductSettingsStore({ root });
  return { parent, root, store, file: path.join(root, "config.json") };
}

// A root that already exists with the modes the reader demands.
async function existing(content?: string, mode = 0o600) {
  const f = await fixture();
  await fs.mkdir(f.root, { mode: 0o700 });
  await fs.chmod(f.root, 0o700);
  if (content !== undefined) {
    await fs.writeFile(f.file, content, { mode });
    await fs.chmod(f.file, mode);
  }
  return f;
}

const entries = async (root: string) => (await fs.readdir(root)).sort();
const statMode = async (target: string) =>
  (await fs.stat(target)).mode & 0o7777;

describe("ProductSettingsStore construction", () => {
  it("refuses a relative state root", () => {
    expect(() => new ProductSettingsStore({ root: "relative/state" })).toThrow(
      "SETTINGS_STATE_ROOT_NOT_ABSOLUTE",
    );
  });
});

describe("ProductSettingsStore.loadExisting", () => {
  it("returns null for a missing root and creates nothing", async () => {
    const f = await fixture();
    await expect(f.store.loadExisting()).resolves.toBeNull();
    await expect(fs.lstat(f.root)).rejects.toMatchObject({ code: "ENOENT" });
  });

  it("returns null for a missing file in a private root", async () => {
    const f = await existing();
    expect(await f.store.loadExisting()).toBeNull();
    expect(await entries(f.root)).toEqual([]);
  });

  it("returns the saved document", async () => {
    const f = await existing(JSON.stringify(settings(7)));
    expect(await f.store.loadExisting()).toEqual(settings(7));
  });

  it("does not repair a root with loose permissions", async () => {
    const f = await existing(JSON.stringify(settings()));
    await fs.chmod(f.root, 0o755);
    await expect(f.store.loadExisting()).rejects.toThrow("SETTINGS_UNSAFE");
    expect(await statMode(f.root)).toBe(0o755);
  });

  it("refuses a root reached through a link", async () => {
    const f = await existing(JSON.stringify(settings()));
    const link = path.join(f.parent, "via-link");
    await fs.symlink(f.root, link);
    const viaLink = new ProductSettingsStore({ root: link });
    await expect(viaLink.loadExisting()).rejects.toThrow("SETTINGS_UNSAFE");
  });

  it("refuses a legacy product-settings.json", async () => {
    const f = await existing(JSON.stringify(settings()));
    await fs.writeFile(path.join(f.root, "product-settings.json"), "{}");
    await expect(f.store.loadExisting()).rejects.toThrow(
      "CONFIG_RENAME_REQUIRED",
    );
  });

  it("refuses a symlinked config", async () => {
    const f = await existing();
    const real = path.join(f.parent, "real.json");
    await fs.writeFile(real, JSON.stringify(settings()), { mode: 0o600 });
    await fs.symlink(real, f.file);
    await expect(f.store.loadExisting()).rejects.toThrow("SETTINGS_UNSAFE");
  });

  it("refuses a config that is not exactly 0600 with one link", async () => {
    const loose = await existing(JSON.stringify(settings()), 0o644);
    await expect(loose.store.loadExisting()).rejects.toThrow("SETTINGS_UNSAFE");
    const linked = await existing(JSON.stringify(settings()));
    await fs.link(linked.file, path.join(linked.parent, "alias.json"));
    await expect(linked.store.loadExisting()).rejects.toThrow(
      "SETTINGS_UNSAFE",
    );
  });

  it("refuses a directory in place of the config", async () => {
    const f = await existing();
    await fs.mkdir(f.file, { mode: 0o700 });
    await expect(f.store.loadExisting()).rejects.toThrow("SETTINGS_UNSAFE");
  });

  it("refuses an oversized config as corrupt without reading it", async () => {
    const f = await existing(" ".repeat(MAXIMUM_BYTES + 1));
    await expect(f.store.loadExisting()).rejects.toThrow("SETTINGS_CORRUPT");
  });

  it("refuses malformed JSON, invalid UTF-8 and a schema mismatch", async () => {
    const malformed = await existing("{ not json");
    await expect(malformed.store.loadExisting()).rejects.toThrow(
      "SETTINGS_CORRUPT",
    );
    const binary = await existing("");
    await fs.writeFile(binary.file, Buffer.from([0xff, 0xfe, 0xfd]), {
      mode: 0o600,
    });
    await expect(binary.store.loadExisting()).rejects.toThrow(
      "SETTINGS_CORRUPT",
    );
    const wrong = await existing(JSON.stringify({ schema: 1 }));
    await expect(wrong.store.loadExisting()).rejects.toThrow(
      "SETTINGS_CORRUPT",
    );
  });
});
