import { constants as fsConstants } from "node:fs";
import fs from "node:fs/promises";
import path from "node:path";
import {
  ProductSettingsSchema,
  type ProductSettings,
} from "../../ipc/configuration/contract";
import type { ProductSettingsStoreOptions } from "./input";

// The one reading of `config.json` this process still makes: what is needed
// before the core runs. Go is the only writer. The reading creates, repairs and
// migrates nothing, and refuses to run beside a legacy `product-settings.json`
// (CONFIG_RENAME_REQUIRED) rather than treating an older preview's settings as
// a fresh install.

const FILE_NAME = "config.json";
const LEGACY_FILE_NAME = "product-settings.json";
const MAXIMUM_BYTES = 256 * 1024;
const NO_FOLLOW = fsConstants.O_NOFOLLOW ?? 0;
const CLOSE_ON_EXEC =
  (fsConstants as typeof fsConstants & { O_CLOEXEC?: number }).O_CLOEXEC ?? 0;

const isMissing = (error: unknown): boolean =>
  (error as NodeJS.ErrnoException).code === "ENOENT";

// What was there and is gone in the middle of a reading was never absent.
function vanished(error: unknown): never {
  throw isMissing(error) ? new Error("SETTINGS_UNSAFE") : error;
}

export class ProductSettingsStore {
  constructor(private readonly options: ProductSettingsStoreOptions) {
    if (!path.isAbsolute(options.root)) {
      throw new Error("SETTINGS_STATE_ROOT_NOT_ABSOLUTE");
    }
  }

  // Recovery consumes only an existing stable private document. It must not
  // create defaults, normalize permissions, migrate, save, or install writers.
  // Physical checks retain descriptor/name identity around one bounded read;
  // they do not establish predecessor retirement or current Go authority.
  async loadExisting(): Promise<ProductSettings | null> {
    const root = this.options.root;
    const uid = process.geteuid?.();
    const qualifyRoot = async () => {
      const info = await fs.lstat(root, { bigint: true });
      if (
        uid === undefined ||
        !info.isDirectory() ||
        info.isSymbolicLink() ||
        info.uid !== BigInt(uid) ||
        (info.mode & 0o7777n) !== 0o700n ||
        (await fs.realpath(root).catch(vanished)) !== root
      )
        throw new Error("SETTINGS_UNSAFE");
      return info;
    };
    let beforeRoot;
    try {
      beforeRoot = await qualifyRoot();
    } catch (error) {
      // No state directory yet: nothing was ever saved here.
      if (isMissing(error)) return null;
      throw error;
    }
    const { dev, ino } = beforeRoot;
    const sameRoot = async () => {
      const after = await qualifyRoot().catch(vanished);
      if (after.dev !== dev || after.ino !== ino)
        throw new Error("SETTINGS_UNSAFE");
    };
    await this.assertConfigName();
    const target = path.join(root, FILE_NAME);
    let handle;
    try {
      handle = await fs.open(
        target,
        fsConstants.O_RDONLY |
          NO_FOLLOW |
          CLOSE_ON_EXEC |
          fsConstants.O_NONBLOCK,
      );
    } catch (error) {
      if (isMissing(error)) {
        await sameRoot();
        return null;
      }
      if ((error as NodeJS.ErrnoException).code === "ELOOP")
        throw new Error("SETTINGS_UNSAFE");
      throw error;
    }
    try {
      const before = await handle.stat({ bigint: true });
      if (
        !before.isFile() ||
        before.uid !== BigInt(uid!) ||
        before.nlink !== 1n ||
        (before.mode & 0o7777n) !== 0o600n
      )
        throw new Error("SETTINGS_UNSAFE");
      if (before.size > BigInt(MAXIMUM_BYTES))
        throw new Error("SETTINGS_CORRUPT");
      const bytes = Buffer.alloc(MAXIMUM_BYTES + 1);
      const { bytesRead } = await handle.read(bytes, 0, bytes.length, 0);
      const after = await handle.stat({ bigint: true });
      const named = await fs.lstat(target, { bigint: true });
      const fields = [
        "dev",
        "ino",
        "mode",
        "uid",
        "gid",
        "nlink",
        "size",
        "mtimeNs",
        "ctimeNs",
      ] as const;
      if (
        BigInt(bytesRead) !== before.size ||
        fields.some(
          (field) =>
            before[field] !== after[field] || before[field] !== named[field],
        )
      )
        throw new Error("SETTINGS_UNSAFE");
      await sameRoot();
      await this.assertConfigName();
      const parsed = ProductSettingsSchema.safeParse(
        JSON.parse(
          new TextDecoder("utf-8", { fatal: true }).decode(
            bytes.subarray(0, bytesRead),
          ),
        ) as unknown,
      );
      if (!parsed.success) throw new Error("SETTINGS_CORRUPT");
      return parsed.data;
    } catch (error) {
      if (error instanceof SyntaxError || error instanceof TypeError)
        throw new Error("SETTINGS_CORRUPT");
      return vanished(error);
    } finally {
      await handle.close();
    }
  }

  private async assertConfigName(): Promise<void> {
    // Never interpret an older preview's existing config as a fresh install.
    // No dual readers, automatic reset, overwrite or live profile migration.
    try {
      await fs.lstat(path.join(this.options.root, LEGACY_FILE_NAME));
    } catch (error) {
      if (isMissing(error)) return;
      throw error;
    }
    throw new Error("CONFIG_RENAME_REQUIRED");
  }
}
