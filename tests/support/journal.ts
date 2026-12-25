// The turn records of the stand-in owner below the tests that run no Go core:
// one durable file per admitted request. The product's records are Go's
// (apps/engine/modules/chat/infra/repos/admission), which holds the format, retention and
// every failure; this keeps only what a test of the provider observes.
import { createHash } from "node:crypto";
import fs from "node:fs/promises";
import path from "node:path";

// The same identity with the same intent is a replay, with another intent a
// conflict. "unknown" is a record that exists but cannot be read back.
export type ProviderTurnAdmission =
  "admitted" | "replayed" | "conflict" | "unknown";

export type ProviderTurnJournal = Readonly<{
  admit(key: string, intentSha256: string): Promise<ProviderTurnAdmission>;
  // Forgets a request that provably never reached ChatGPT.
  release(key: string): Promise<void>;
}>;

export function fileJournal(root: string): ProviderTurnJournal {
  const fileOf = (key: string) =>
    path.join(root, `${createHash("sha256").update(key).digest("hex")}.json`);
  const syncRoot = async () => {
    const directory = await fs.open(root, "r");
    try {
      await directory.sync();
    } finally {
      await directory.close();
    }
  };
  return {
    admit: async (key, intentSha256) => {
      await fs.mkdir(root, { recursive: true, mode: 0o700 });
      let handle: fs.FileHandle;
      try {
        handle = await fs.open(fileOf(key), "wx", 0o600);
      } catch (error) {
        if ((error as NodeJS.ErrnoException).code !== "EEXIST") throw error;
        try {
          const record = JSON.parse(await fs.readFile(fileOf(key), "utf8")) as {
            intentSha256?: unknown;
          };
          if (typeof record.intentSha256 !== "string") return "unknown";
          return record.intentSha256 === intentSha256 ? "replayed" : "conflict";
        } catch {
          return "unknown";
        }
      }
      try {
        await handle.writeFile(JSON.stringify({ schema: 1, intentSha256 }));
        await handle.sync();
      } finally {
        await handle.close();
      }
      await syncRoot();
      return "admitted";
    },
    release: async (key) => {
      try {
        await fs.unlink(fileOf(key));
      } catch (error) {
        if ((error as NodeJS.ErrnoException).code !== "ENOENT") throw error;
        return;
      }
      await syncRoot();
    },
  };
}
