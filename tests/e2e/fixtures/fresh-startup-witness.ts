import assert from "node:assert/strict";
import fs from "node:fs/promises";
import path from "node:path";
import { createHash } from "node:crypto";

const freshName = /^fresh-[a-f0-9]{64}$/u;
export async function freshChatNamespaces(stateRoot: string) {
  try {
    return (await fs.readdir(path.join(stateRoot, "go-core/chat")))
      .filter((name) => freshName.test(name))
      .sort();
  } catch (error) {
    if ((error as NodeJS.ErrnoException).code === "ENOENT") return [];
    throw error;
  }
}
// Select only the new namespace created by this one launch, never latest mtime
// or the old root journal. The actual generation must match its native name.
export async function selectFreshChatJournal(
  stateRoot: string,
  before: readonly string[],
) {
  const created = (await freshChatNamespaces(stateRoot)).filter(
    (name) => !before.includes(name),
  );
  assert.equal(created.length, 1, "CURRENT_FRESH_CHAT_NAMESPACE_AMBIGUOUS");
  const name = created[0];
  assert.ok(name, "CURRENT_FRESH_CHAT_NAMESPACE_MISSING");
  const file = path.join(
    stateRoot,
    "go-core/chat",
    name,
    "chat/chat-lifecycle.json",
  );
  assert.equal(
    await fs.realpath(file),
    file,
    "CURRENT_FRESH_JOURNAL_REDIRECTED",
  );
  const value = JSON.parse(await fs.readFile(file, "utf8"));
  const generation = value.scope?.BackendGeneration;
  assert.equal(typeof generation, "string", "CURRENT_FRESH_GENERATION_MISSING");
  assert.ok(generation.length > 0 && generation.length <= 120);
  assert.equal(
    name,
    `fresh-${createHash("sha256").update(generation).digest("hex")}`,
    "CURRENT_FRESH_GENERATION_CROSSED",
  );
  return {
    file,
    label: `chat/${name}/chat/chat-lifecycle.json`,
    value,
    generation,
  };
}
export function assertFreshReady(
  bootstrap: {
    runtimeState: string;
    configuration: { status: string };
    independentSession?: boolean;
  },
  command: string,
) {
  assert.equal(bootstrap.runtimeState, "ready", "CURRENT_RUNTIME_NOT_READY");
  assert.equal(
    bootstrap.configuration.status,
    "ready",
    "CURRENT_CONFIGURATION_NOT_READY",
  );
  assert.equal(
    bootstrap.independentSession,
    false,
    "FRESH_START_GLOBALLY_LIMITED",
  );
  assert.match(command, /--startup-mode fresh(?:\s|$)/u);
  assert.match(command, /--settings-mutations(?:\s|$)/u);
  assert.doesNotMatch(
    command,
    /--startup-mode recovery|--previous-host-drain-confirmed/u,
  );
}
export function assertPreservedEntries(
  original: Record<string, unknown>,
  current: Record<string, unknown>,
  advancingJournal?: string,
) {
  for (const [name, value] of Object.entries(original)) {
    if (name === advancingJournal) continue;
    assert.deepEqual(current[name], value, `ORIGINAL_CHANGED:${name}`);
  }
}

const formerName = /^(chat\/fresh-[a-f0-9]{64})(?:\/(.+))?$/u;
const emptyDigest = createHash("sha256").update("").digest("hex");
// Whether these bytes are the journal of a session in which nothing was said: a
// first record with no write, also one that a Quit retired without a turn.
export function journalSaysNothing(name: string, bytes: Uint8Array) {
  let value;
  try {
    value = JSON.parse(Buffer.from(bytes).toString("utf8"));
  } catch {
    return false;
  }
  const generation = value?.scope?.BackendGeneration;
  const none = (list: unknown) => Array.isArray(list) && list.length === 0;
  return (
    typeof generation === "string" &&
    name === `fresh-${createHash("sha256").update(generation).digest("hex")}` &&
    Object.keys(value).sort().join() ===
      "incarnations,retirement,root,scope,version,writes" &&
    value.version === 3 &&
    none(value.writes) &&
    Array.isArray(value.incarnations) &&
    value.incarnations.length === 1 &&
    value.incarnations[0] === generation &&
    (value.retirement === null ||
      (value.retirement.PreviousRevision === 0 &&
        value.retirement.Revision === 1 &&
        none(value.retirement.Turns)))
  );
}
// The custody entries of a Chat root that a later start keeps, and the sessions
// it removes: exactly those that hold nothing but what their owners write before
// the first message. A custody entry of a journal says so in saysNothing.
export function custodyAfterStart(original: Record<string, unknown>) {
  const holdsNothing = new Map<string, boolean>();
  for (const [label, value] of Object.entries(original)) {
    const [, session, inside = ""] = formerName.exec(label) ?? [];
    if (!session) continue;
    const { sha256, saysNothing } = value as {
      sha256?: string;
      saysNothing?: boolean;
    };
    const directory = sha256 === undefined;
    const nothing =
      inside === "" || inside === "chat" || inside === "chat/chat-results"
        ? directory
        : inside === "chat/chat-handoff.claim" ||
            inside === "chat/chat-lifecycle.claim"
          ? sha256 === emptyDigest
          : inside === "chat/chat-lifecycle.json"
            ? sha256 === emptyDigest || saysNothing === true
            : inside === "chat/chat-results/chat-results.claim" && !directory;
    holdsNothing.set(session, nothing && (holdsNothing.get(session) ?? true));
  }
  const removed = [...holdsNothing.keys()].filter((s) => holdsNothing.get(s));
  const kept = Object.fromEntries(
    Object.entries(original).filter(
      ([label]) => !removed.includes(formerName.exec(label)?.[1] ?? ""),
    ),
  );
  return { kept, removed };
}
// What a start leaves of the custody before it: every entry unchanged, but for
// the sessions in which nothing was said, of which nothing is left.
export function assertPreservedAcrossStart(
  original: Record<string, unknown>,
  current: Record<string, unknown>,
) {
  const { kept, removed } = custodyAfterStart(original);
  assertPreservedEntries(kept, current);
  for (const label of Object.keys(current))
    assert.ok(
      !removed.includes(formerName.exec(label)?.[1] ?? ""),
      `EMPTY_SESSION_STAYED:${label}`,
    );
}
