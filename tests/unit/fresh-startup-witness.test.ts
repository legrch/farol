import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { createHash } from "node:crypto";
import { afterEach, expect, it } from "vitest";
import {
  assertFreshReady,
  assertPreservedAcrossStart,
  assertPreservedEntries,
  custodyAfterStart,
  freshChatNamespaces,
  journalSaysNothing,
  selectFreshChatJournal,
} from "../e2e/fixtures/fresh-startup-witness.ts";
const roots: string[] = [];
afterEach(async () => {
  for (const root of roots.splice(0))
    await fs.rm(root, { recursive: true, force: true });
});
async function fixture(generation = "current-backend") {
  const root = await fs.realpath(
    await fs.mkdtemp(path.join(os.tmpdir(), "farol-fresh-witness-")),
  );
  roots.push(root);
  const name = `fresh-${createHash("sha256").update(generation).digest("hex")}`;
  const dir = path.join(root, "go-core/chat", name, "chat");
  await fs.mkdir(dir, { recursive: true });
  const file = path.join(dir, "chat-lifecycle.json");
  await fs.writeFile(
    file,
    JSON.stringify({ scope: { BackendGeneration: generation } }),
  );
  return { root, name, file };
}
it("selects the one actual new namespace and binds its stored generation", async () => {
  const f = await fixture();
  const selected = await selectFreshChatJournal(f.root, []);
  expect(selected.file).toBe(f.file);
  expect(selected.generation).toBe("current-backend");
  await expect(selectFreshChatJournal(f.root, [f.name])).rejects.toThrow(
    "CURRENT_FRESH_CHAT_NAMESPACE_AMBIGUOUS",
  );
});
it("rejects ambiguous or crossed generations rather than choosing by mtime", async () => {
  const f = await fixture();
  await fs.writeFile(
    f.file,
    JSON.stringify({ scope: { BackendGeneration: "other" } }),
  );
  await expect(selectFreshChatJournal(f.root, [])).rejects.toThrow(
    "CURRENT_FRESH_GENERATION_CROSSED",
  );
  await fs.mkdir(path.join(f.root, "go-core/chat", `fresh-${"b".repeat(64)}`));
  await expect(selectFreshChatJournal(f.root, [])).rejects.toThrow(
    "CURRENT_FRESH_CHAT_NAMESPACE_AMBIGUOUS",
  );
});
it("does not mistake the legacy root journal for a current fresh namespace", async () => {
  const f = await fixture();
  await fs.writeFile(
    path.join(f.root, "go-core/chat/chat-lifecycle.json"),
    JSON.stringify({ scope: { BackendGeneration: "old" } }),
  );
  expect(await freshChatNamespaces(f.root)).toEqual([f.name]);
});
it.each([
  "--startup-mode recovery --state-directory /state",
  "--startup-mode fresh",
  "--startup-mode fresh --state-directory /state --previous-host-drain-confirmed",
])("refuses wrong or incomplete launch selection %s", (command) => {
  expect(() =>
    assertFreshReady(
      {
        runtimeState: "ready",
        configuration: { status: "ready" },
        independentSession: false,
      },
      command,
    ),
  ).toThrow();
});
it("does not accept globally limited startup or ready labels alone", () => {
  const command = "serve --state-directory /state --startup-mode fresh";
  expect(() =>
    assertFreshReady(
      {
        runtimeState: "ready",
        configuration: { status: "ready" },
        independentSession: true,
      },
      command,
    ),
  ).toThrow("FRESH_START_GLOBALLY_LIMITED");
  expect(() =>
    assertFreshReady(
      {
        runtimeState: "ready",
        configuration: { status: "ready" },
        independentSession: false,
      },
      command,
    ),
  ).not.toThrow();
});
it("permits only an explicitly selected current journal to advance", () => {
  const before = {
    "chat/old/unknown": { outcome: "unknown" },
    "chat/current": { retired: false },
  };
  const after = {
    ...before,
    "chat/current": { retired: true },
    "chat/next": { retired: false },
  };
  expect(() =>
    assertPreservedEntries(before, after, "chat/current"),
  ).not.toThrow();
  expect(() =>
    assertPreservedEntries(
      before,
      { ...after, "chat/old/unknown": { outcome: "completed" } },
      "chat/current",
    ),
  ).toThrow("ORIGINAL_CHANGED:chat/old/unknown");
});

const digestOf = (text: string) =>
  createHash("sha256").update(text).digest("hex");
const former = `fresh-${digestOf("former")}`;
const record = {
  root: { Device: 1, Inode: 2, OwnerUID: 3 },
  incarnations: ["former"],
  retirement: null as unknown,
  version: 3,
  scope: { ProfileID: "profile", BackendGeneration: "former" },
  writes: [] as unknown[],
};
const says = (value: unknown, name = former) =>
  journalSaysNothing(name, Buffer.from(JSON.stringify(value)));
it("knows the journal of a session in which nothing was said", () => {
  const retirement = { PreviousRevision: 0, Revision: 1, Turns: [] };
  expect(says(record)).toBe(true);
  expect(says({ ...record, retirement })).toBe(true);
  for (const value of [
    { ...record, writes: [{}] },
    { ...record, plans: [{}] },
    { ...record, incarnations: ["before", "former"] },
    { ...record, retirement: { ...retirement, Turns: [{}] } },
    { ...record, version: 2 },
    null,
  ])
    expect(says(value)).toBe(false);
  expect(says(record, `fresh-${digestOf("other")}`)).toBe(false);
  expect(journalSaysNothing(former, Buffer.from('{"root":'))).toBe(false);
});
const session = (journal: object): Record<string, unknown> => ({
  [`chat/${former}`]: { inode: "1" },
  [`chat/${former}/chat`]: { inode: "2" },
  [`chat/${former}/chat/chat-handoff.claim`]: { sha256: digestOf("") },
  [`chat/${former}/chat/chat-lifecycle.claim`]: { sha256: digestOf("") },
  [`chat/${former}/chat/chat-lifecycle.json`]: journal,
  [`chat/${former}/chat/chat-results`]: { inode: "3" },
  [`chat/${former}/chat/chat-results/chat-results.claim`]: {
    sha256: digestOf("binding"),
  },
});
const around = {
  chat: { inode: "4" },
  "chat/fresh-session.claim": { sha256: digestOf("") },
  "workspace/note.md": { sha256: digestOf("note") },
};
const empty = session({ sha256: digestOf("journal"), saysNothing: true });
it("expects a start to remove exactly a session in which nothing was said", () => {
  const before = { ...around, ...empty };
  const next = { "chat/fresh-next": { inode: "5" } };
  expect(custodyAfterStart(before)).toEqual({
    kept: around,
    removed: [`chat/${former}`],
  });
  expect(() =>
    assertPreservedAcrossStart(before, { ...around, ...next }),
  ).not.toThrow();
  expect(() => assertPreservedAcrossStart(before, before)).toThrow(
    "EMPTY_SESSION_STAYED",
  );
  expect(() =>
    assertPreservedAcrossStart(before, {
      ...around,
      [`chat/${former}`]: { inode: "1" },
    }),
  ).toThrow("EMPTY_SESSION_STAYED");
  expect(() =>
    assertPreservedAcrossStart(before, { ...around, chat: { inode: "9" } }),
  ).toThrow("ORIGINAL_CHANGED:chat");
});
it.each([
  ["a write", session({ sha256: digestOf("journal"), saysNothing: false })],
  [
    "another file",
    { ...empty, [`chat/${former}/chat/note`]: { sha256: digestOf("") } },
  ],
  [
    "a claim with a byte",
    {
      ...empty,
      [`chat/${former}/chat/chat-handoff.claim`]: { sha256: digestOf("x") },
    },
  ],
])("still compares all of a session with %s", (_, said) => {
  const before = { ...around, ...said };
  expect(custodyAfterStart(before)).toEqual({ kept: before, removed: [] });
  expect(() => assertPreservedAcrossStart(before, before)).not.toThrow();
  expect(() => assertPreservedAcrossStart(before, around)).toThrow(
    "ORIGINAL_CHANGED:chat/fresh-",
  );
});
