import { createHash } from "node:crypto";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { expect, it } from "vitest";
import { productBundleName } from "../../tooling/harness-identity.ts";
import {
  selection,
  journalWitness,
  freshJournal,
  checkRetiredSession,
} from "../e2e/go-core-startup.e2e.mjs";

const packaged = [
  "--packaged",
  `/tmp/${productBundleName}`,
  "--artifact-metadata",
  "/tmp/artifact.json",
  "--artifact-sha",
  "c".repeat(64),
  "--source-sha",
  "a".repeat(40),
  "--build-id",
  "b".repeat(64),
  "--reopen",
];

it.each([
  ["read-discard", ["--read-discard"]],
  ["edit-snapshot", ["--read-discard", "--edit-snapshot"]],
  ["settings-idle-delay", ["--settings-idle-delay"]],
])(
  "observes two fresh sessions for %s without a root journal",
  async (_, flags) => {
    const selected = selection([...packaged, ...flags]);
    const core = await fs.realpath(
      await fs.mkdtemp(path.join(os.tmpdir(), "farol-fresh-")),
    );
    try {
      async function session(generation, writes) {
        const digest = createHash("sha256").update(generation).digest("hex");
        const directory = path.join(core, "chat", `fresh-${digest}`, "chat");
        await fs.mkdir(directory, { recursive: true, mode: 0o700 });
        const file = path.join(directory, "chat-lifecycle.json");
        const scope = { ProfileID: "profile", BackendGeneration: generation };
        const stat = await fs.lstat(directory);
        const root = { Device: stat.dev, Inode: stat.ino, OwnerUID: stat.uid };
        const retirement =
          generation === "first"
            ? {
                Scope: scope,
                Root: root,
                PreviousRevision: writes.length,
                Revision: writes.length + 1,
                Turns: writes,
              }
            : null;
        await fs.writeFile(
          file,
          JSON.stringify({
            version: 3,
            root,
            scope,
            incarnations: [generation],
            writes,
            retirement,
          }),
          { mode: 0o600 },
        );
        return { profileId: "profile", backendGeneration: generation };
      }
      const original = await session(
        "first",
        selected.readDiscard ? [{ Entry: {} }] : [],
      );
      const first = await freshJournal(core, original);
      if (!selected.readDiscard)
        journalWitness(
          first.journal.value,
          original.profileId,
          first.chatRoot,
          true,
        );
      const retained = {
        physical: { chatRoot: first.chatRoot },
        retiredJournal: first.journal,
      };
      await checkRetiredSession(retained);
      const second = await session("second", []);
      const next = await freshJournal(core, second, first.journal.value);
      expect(next.chatRoot.path).not.toBe(first.chatRoot.path);
      journalWitness(next.journal.value, second.profileId, next.chatRoot);
      expect(() =>
        journalWitness(
          { ...next.journal.value, incarnations: ["first", "second"] },
          second.profileId,
          next.chatRoot,
        ),
      ).toThrow(/BACKEND_HISTORY_CHANGED/u);
      await checkRetiredSession(retained, true);
      await expect(
        freshJournal(core, original, first.journal.value),
      ).rejects.toThrow(/BACKEND_GENERATION_REUSED/u);
      await expect(
        freshJournal(core, { ...second, profileId: "wrong" }),
      ).rejects.toThrow(/FRESH_CONTEXT_MISMATCH/u);
      const saved = await fs.readFile(first.file);
      await fs.appendFile(first.file, " ");
      await expect(checkRetiredSession(retained, true)).rejects.toThrow(
        /REOPEN_RETIRED_JOURNAL_CHANGED/u,
      );
      await fs.writeFile(first.file, saved);
      await fs.rm(path.dirname(first.chatRoot.path), { recursive: true });
      if (selected.settingsIdleDelay) await checkRetiredSession(retained, true);
      else await expect(checkRetiredSession(retained, true)).rejects.toThrow();
    } finally {
      await fs.rm(core, { recursive: true, force: true });
    }
  },
);
