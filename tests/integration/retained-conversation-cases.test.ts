// Golden rows for the one saved ChatGPT conversation: its file and the policy
// over it. This test asks the TypeScript owners and compares with two fixtures
// that the Go tests replay:
// tests/fixtures/retained-conversation-records.json by
// modules/chat/infra/repos/conversation, and
// tests/fixtures/retained-conversation-policy.json by
// modules/chat/domain/conversation. The fixtures are written from here, never
// by hand:
// FAROL_WRITE_GOLDEN=1 npx vitest run tests/integration/retained-conversation-cases.test.ts
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it } from "vitest";

import {
  PrivateChatGptConversationStore,
  type ChatGptConversationRecord,
} from "../../src/apps/desktop/chatgpt/conversations";
import { canonicalChatGptConversationUrl } from "../../src/apps/desktop/chatgpt/policy";
import { recoverChatGptConversation } from "../../apps/desktop/chat/recover";
import {
  createChatGptSession,
  type ChatGptSessionPorts,
} from "../../apps/desktop/chat/session";

const FIXTURES = path.join(import.meta.dirname, "../fixtures");
const FILE = "chatgpt-conversation.json";
const OPERATION = "7d9a9a52-5d7c-4d6b-9d1e-0c9c5a0f4a11";
const AT = "2026-11-24T10:00:00.123Z";
const ADDRESS = "https://chatgpt.com/c/12345678-abcd-4abc-8abc-123456789012";
const ORIGIN = "http://127.0.0.1:4173";

const roots: string[] = [];
afterEach(async () => {
  await Promise.all(
    roots
      .splice(0)
      .map((root) => fs.rm(root, { recursive: true, force: true })),
  );
});

async function temporaryRoot(): Promise<string> {
  const root = await fs.mkdtemp(
    path.join(os.tmpdir(), "farol-retained-conversation-"),
  );
  roots.push(root);
  return root;
}

async function compare(name: string, value: unknown): Promise<void> {
  const file = path.join(FIXTURES, name);
  if (process.env.FAROL_WRITE_GOLDEN === "1") {
    await fs.writeFile(file, `${JSON.stringify(value, null, 2)}\n`);
  }
  expect(JSON.parse(await fs.readFile(file, "utf8"))).toEqual(value);
}

// What the store writes ------------------------------------------------------

// A null address marks the conversation unresolved.
const SAVES: readonly Readonly<{
  name: string;
  address: string | null;
  at?: string;
}>[] = [
  { name: "retained", address: ADDRESS },
  { name: "unresolved", address: null },
  { name: "address with blanks around it", address: ` \u00a0${ADDRESS}\t\n` },
  {
    name: "address with a tab inside",
    address: "https://chatgpt.com/c/ab\tcd",
  },
  {
    name: "address that needs escapes",
    address: 'https://chatgpt.com/c/"q"\\b\u0001\u007f<&>\u2028é🌊',
  },
  { name: "whole second", address: ADDRESS, at: "2000-01-01T00:00:00.000Z" },
  {
    name: "longest address",
    address: `https://chatgpt.com/c/${"a".repeat(2_026)}`,
  },
  {
    name: "address one too long",
    address: `https://chatgpt.com/c/${"a".repeat(2_027)}`,
  },
  { name: "not an address", address: "not a url" },
  { name: "empty address", address: "" },
  { name: "highest port", address: "https://chatgpt.com:65535/c/12345678" },
  { name: "address in brackets", address: "https://[::1]:8080/c/12345678" },
  { name: "escaped host", address: "https://chat%67pt.com/c/12345678" },
  { name: "address without a host part", address: "mailto:a b" },
  { name: "port beyond 65535", address: "https://chatgpt.com:65536/c/1" },
  { name: "port that is no number", address: "https://chatgpt.com:44a/c/1" },
  { name: "port without a host", address: "https://:443/c/1" },
  { name: "credentials without a host", address: "https://user@/c/1" },
  { name: "host with a blank", address: "https://chat gpt.com/c/1" },
  { name: "host with a bare percent", address: "https://chat%gpt.com/c/1" },
  { name: "host with a less-than sign", address: "https://chat<gpt.com/c/1" },
  { name: "unclosed bracket", address: "https://[::1/c/1" },
  { name: "brackets around a name", address: "https://[chatgpt.com]/c/1" },
  { name: "IPv4 out of range", address: "https://256.0.0.1/c/1" },
  { name: "bad port on another scheme", address: "foo://host:99999/x" },
  { name: "colon in a file host", address: "file://a:1/x" },
];

async function saved(row: (typeof SAVES)[number]) {
  const root = await temporaryRoot();
  const at = row.at ?? AT;
  const store = new PrivateChatGptConversationStore(
    { root },
    { now: () => Date.parse(at) },
  );
  let written = true;
  try {
    if (row.address === null) await store.markUnresolved(OPERATION);
    else
      await store.retain({
        operationId: OPERATION,
        conversationUrl: row.address,
      });
  } catch {
    written = false;
  }
  const bytes = written
    ? await fs.readFile(path.join(root, FILE), "utf8")
    : null;
  return { ...row, at, operationId: OPERATION, file: bytes };
}

// What the store reads -------------------------------------------------------

const retained: Record<string, unknown> = {
  schema: 1,
  state: "retained",
  operationId: OPERATION,
  conversationUrl: ADDRESS,
  reason: null,
  updatedAt: AT,
};
const unresolved: Record<string, unknown> = {
  ...retained,
  state: "unresolved",
  conversationUrl: null,
  reason: "CHATGPT_CONVERSATION_URL_UNAVAILABLE",
};
const text = (change: Record<string, unknown> = {}, base = retained): string =>
  `${JSON.stringify({ ...base, ...change }, null, 2)}\n`;
const without = (key: string): string => {
  const copy = { ...retained };
  delete copy[key];
  return JSON.stringify(copy);
};
const padded = (bytes: number): string =>
  `${text()}${" ".repeat(bytes - Buffer.byteLength(text()))}`;

type Load = Readonly<{
  name: string;
  text: string;
  mode?: string;
  kind?: "link" | "hardlink" | "directory";
}>;

const LOADS: readonly Load[] = [
  { name: "retained", text: text() },
  { name: "unresolved", text: text({}, unresolved) },
  { name: "compact", text: JSON.stringify(retained) },
  {
    name: "schema written as 1.0",
    text: text().replace('"schema": 1', '"schema": 1.0'),
  },
  {
    name: "repeated key takes the last",
    text: text().replace('"state"', '"state": "gone",\n  "state"'),
  },
  {
    name: "address with blanks",
    text: text({ conversationUrl: ` ${ADDRESS}\n` }),
  },
  {
    name: "address that is not canonical",
    text: text({ conversationUrl: "https://example.com/elsewhere" }),
  },
  { name: "file of exactly 16 KiB", text: padded(16 * 1_024) },
  { name: "file one byte over 16 KiB", text: padded(16 * 1_024 + 1) },
  { name: "readable by its owner only", text: text(), mode: "400" },
  { name: "readable by the group", text: text(), mode: "640" },
  { name: "writable by others", text: text(), mode: "602" },
  { name: "a link", text: text(), kind: "link" },
  { name: "a file with a second name", text: text(), kind: "hardlink" },
  { name: "a directory", text: "", kind: "directory" },
  { name: "empty", text: "" },
  { name: "not JSON", text: "{" },
  { name: "null", text: "null" },
  { name: "a list", text: "[]" },
  { name: "behind a byte order mark", text: `\ufeff${text()}` },
  { name: "with trailing text", text: `${text()}x` },
  { name: "unknown key", text: text({ extra: true }) },
  { name: "key in another case", text: text({ State: "retained" }) },
  { name: "missing schema", text: without("schema") },
  { name: "missing reason", text: without("reason") },
  { name: "missing address", text: without("conversationUrl") },
  { name: "schema 2", text: text({ schema: 2 }) },
  { name: "schema as text", text: text({ schema: "1" }) },
  { name: "unknown state", text: text({ state: "cleared" }) },
  { name: "retained without address", text: text({ conversationUrl: null }) },
  {
    name: "retained with reason",
    text: text({ reason: "CHATGPT_CONVERSATION_URL_UNAVAILABLE" }),
  },
  {
    name: "unresolved with address",
    text: text({ conversationUrl: ADDRESS }, unresolved),
  },
  {
    name: "unresolved without reason",
    text: text({ reason: null }, unresolved),
  },
  { name: "unknown reason", text: text({ reason: "LOST" }, unresolved) },
  {
    name: "operation of another version",
    text: text({ operationId: "7d9a9a52-5d7c-1d6b-9d1e-0c9c5a0f4a11" }),
  },
  {
    name: "operation in capitals",
    text: text({ operationId: OPERATION.toUpperCase() }),
  },
  { name: "operation as a number", text: text({ operationId: 1 }) },
  {
    name: "time without milliseconds",
    text: text({ updatedAt: "2026-11-24T10:00:00Z" }),
  },
  {
    name: "time with an offset",
    text: text({ updatedAt: "2026-11-24T10:00:00.123+00:00" }),
  },
  {
    name: "day that does not exist",
    text: text({ updatedAt: "2026-02-30T10:00:00.000Z" }),
  },
  { name: "address as a number", text: text({ conversationUrl: 1 }) },
  { name: "address empty", text: text({ conversationUrl: "" }) },
  { name: "address relative", text: text({ conversationUrl: "/c/12345678" }) },
  { name: "address without host", text: text({ conversationUrl: "https://" }) },
  ...[
    ["address with the highest port", "https://chatgpt.com:65535/c/12345678"],
    ["address with a port too high", "https://chatgpt.com:65536/c/12345678"],
    ["address with a blank in the host", "https://chat gpt.com/c/12345678"],
    ["address with an unclosed bracket", "https://[::1/c/12345678"],
    ["address with a number too high", "https://256.0.0.1/c/12345678"],
    ["address of another scheme, bad port", "foo://host:99999/x"],
  ].map(([name, conversationUrl]) => ({
    name: name!,
    text: text({ conversationUrl }),
  })),
];

async function loaded(row: Load) {
  const root = await temporaryRoot();
  const target = path.join(root, FILE);
  if (row.kind === "directory") {
    await fs.mkdir(target, { mode: 0o700 });
  } else if (row.kind === "link" || row.kind === "hardlink") {
    const other = path.join(root, "other.json");
    await fs.writeFile(other, row.text, { mode: 0o600 });
    await (row.kind === "link" ? fs.symlink : fs.link)(other, target);
  } else {
    await fs.writeFile(target, row.text, { mode: 0o600 });
    if (row.mode) await fs.chmod(target, Number.parseInt(row.mode, 8));
  }
  try {
    const record = await new PrivateChatGptConversationStore({ root }).load();
    return { ...row, record, code: null };
  } catch (error) {
    return { ...row, record: null, code: (error as Error).message };
  }
}

// The session over the record ------------------------------------------------

type Kind = "none" | "retained" | "unresolved";
type View =
  "new" | "retained" | "review_required" | "unavailable" | "not_observed";
type Outcome =
  | "completed"
  | "not_authenticated"
  | "failed_before_submit"
  | "outcome_unknown";

const KINDS = ["none", "retained", "unresolved"] as const;
const OUTCOMES = [
  "completed",
  "not_authenticated",
  "failed_before_submit",
  "outcome_unknown",
] as const satisfies readonly Outcome[];
const VIEWS: Record<View, true> = {
  new: true,
  retained: true,
  review_required: true,
  unavailable: true,
  not_observed: true,
};
const REFUSALS = [
  "CHATGPT_TASK_IN_PROGRESS",
  "CHATGPT_CONVERSATION_STATE_FAILED",
  "CHATGPT_CONVERSATION_REVIEW_REQUIRED",
];

const recordOf = (kind: Kind): ChatGptConversationRecord | null =>
  kind === "none"
    ? null
    : ((kind === "retained"
        ? retained
        : unresolved) as ChatGptConversationRecord);

function session(
  available: boolean,
  kind: Kind,
  more: Readonly<{
    busy?: "conversation" | "start";
    route?: { address: string | null } | null;
    fails?: boolean;
  }> = {},
) {
  const writes: string[] = [];
  let next: Kind = kind;
  const state = {
    store: available
      ? {
          load: async () => recordOf(next),
          retain: async (input: { conversationUrl: string }) => {
            writes.push(`retain ${input.conversationUrl}`);
            if (more.fails) throw new Error("disk");
            next = "retained";
          },
          markUnresolved: async () => {
            writes.push("unresolved");
            if (more.fails) throw new Error("disk");
            next = "unresolved";
          },
        }
      : null,
    record: recordOf(kind),
  };
  const { route } = more;
  const subject = createChatGptSession<string>({
    chatGptConversationStore: () => state.store,
    setChatGptConversationStore: (value: null) => {
      state.store = value;
    },
    chatGptConversation: () => state.record,
    setChatGptConversation: (value: ChatGptConversationRecord | null) => {
      state.record = value;
    },
    chatGptRoute: () =>
      route === null
        ? null
        : {
            currentConversationUrl: () =>
              route === undefined ? ADDRESS : route.address,
          },
    goReadonlyConversation: () => (more.busy === "conversation" ? {} : null),
    directChatStart: () => (more.busy === "start" ? {} : null),
    configurationFailure: (error: string) => error,
  } as unknown as ChatGptSessionPorts<string>);
  return { subject, state, writes };
}

function views() {
  return [true, false].flatMap((available) =>
    KINDS.flatMap((record) =>
      [false, true].map((busy) => {
        const { subject } = session(available, record, {
          ...(busy ? { busy: "conversation" as const } : {}),
        });
        const started = session(available, record, {
          ...(busy ? { busy: "start" as const } : {}),
        }).subject.admissionFailure();
        expect(started).toBe(subject.admissionFailure());
        return {
          available,
          record,
          busy,
          state: subject.conversationState(),
          continuity: subject.continuity(),
          refusal: subject.admissionFailure(),
        };
      }),
    ),
  );
}

async function retentions() {
  const rows = [];
  const routes = [
    { routed: true, address: ADDRESS },
    { routed: true, address: null },
    { routed: false, address: null },
  ];
  for (const available of [true, false])
    for (const record of KINDS)
      for (const outcome of OUTCOMES)
        for (const route of routes)
          for (const fails of [false, true]) {
            const { subject, state, writes } = session(available, record, {
              route: route.routed ? { address: route.address } : null,
              fails,
            });
            const answer = await subject.retain(OPERATION, outcome);
            rows.push({
              available,
              record,
              outcome,
              ...route,
              fails,
              answer,
              writes,
              after: {
                available: state.store !== null,
                record: (state.record?.state ?? "none") as Kind,
              },
            });
          }
  return rows;
}

// Startup recovery and the canonical address ---------------------------------

const ADDRESSES: readonly Readonly<{
  url: string;
  origin: string | null;
}>[] = [
  ...[
    ADDRESS,
    "https://chatgpt.com/c/12345678",
    `https://chatgpt.com/c/${"a".repeat(128)}`,
    "https://chatgpt.com/c/1234567",
    `https://chatgpt.com/c/${"a".repeat(129)}`,
    "https://chatgpt.com/c/1234_5678",
    "https://chatgpt.com/c/12345678/",
    "https://chatgpt.com/c/12345678?x=1",
    "https://chatgpt.com/c/12345678#x",
    "https://chatgpt.com/c/12345678?",
    "https://chatgpt.com/g/12345678",
    "https://chatgpt.com/c/12345678/share",
    "https://chatgpt.com//c/12345678",
    "https://chatgpt.com/c/../c/12345678",
    "https://chatgpt.com\\c\\12345678",
    "https://CHATGPT.com/c/12345678",
    "HTTPS://chatgpt.com/c/12345678",
    "https://chatgpt.com:443/c/12345678",
    "http://chatgpt.com/c/12345678",
    "https://user@chatgpt.com/c/12345678",
    "https://www.chatgpt.com/c/12345678",
    "https://chatgpt.com.example/c/12345678",
    " https://chatgpt.com/c/12345678",
    "https://chatgpt.com/",
    "not a url",
    `${ORIGIN}/chatgpt/c/12345678`,
    // Hosts outside ASCII: a parser reads them, and they are not ChatGPT's.
    "https://\u0447\u0430\u0442\u0433\u043f\u0442.com/c/12345678",
    "https://ch\u0430tgpt.com/c/12345678",
    "https://chatgpt.com.xn--p1ai/c/12345678",
  ].map((url) => ({ url, origin: null })),
  ...[
    [`${ORIGIN}/chatgpt/c/12345678`, ORIGIN],
    [`${ORIGIN}/chatgpt/c/12345678`, `${ORIGIN}/some/page?x=1`],
    [`${ORIGIN}/chatgpt/c/12345678/`, ORIGIN],
    [`${ORIGIN}/c/12345678`, ORIGIN],
    [ADDRESS, ORIGIN],
    ["http://127.0.0.1/chatgpt/c/12345678", "http://127.0.0.1:80"],
    ["http://127.0.0.1:80/chatgpt/c/12345678", "http://127.0.0.1:80"],
    ["http://127.0.0.1:4174/chatgpt/c/12345678", ORIGIN],
    ["https://127.0.0.1:4173/chatgpt/c/12345678", "https://127.0.0.1:4173"],
    ["http://localhost:4173/chatgpt/c/12345678", "http://localhost:4173"],
    [`${ORIGIN}/chatgpt/c/12345678`, "http://user@127.0.0.1:4173"],
    [`${ORIGIN}/chatgpt/c/12345678`, "not a url"],
  ].map(([url, origin]) => ({ url: url!, origin: origin! })),
];

async function recovery(
  loadedRecord: "failed" | Kind,
  address: string,
  origin: string | null,
) {
  const record =
    loadedRecord === "failed"
      ? null
      : loadedRecord === "retained"
        ? ({
            ...retained,
            conversationUrl: address,
          } as ChatGptConversationRecord)
        : recordOf(loadedRecord);
  let store: unknown = null;
  let published: ChatGptConversationRecord | null = null;
  const result = await recoverChatGptConversation<
    { load(): Promise<ChatGptConversationRecord | null> },
    ChatGptConversationRecord
  >({
    create: () => ({
      load: async () => {
        if (loadedRecord === "failed") throw new Error("unreadable");
        return record;
      },
    }),
    canonicalUrl: (url) => canonicalChatGptConversationUrl(url, origin),
    setStore: (value) => {
      store = value;
    },
    setConversation: (value) => {
      published = value;
    },
  });
  return {
    loaded: loadedRecord,
    address: loadedRecord === "retained" ? address : null,
    origin,
    after: {
      available: store !== null,
      record: ((published as ChatGptConversationRecord | null)?.state ??
        "none") as Kind,
    },
    retainedUrl: result.retainedUrl,
  };
}

describe("saved conversation golden rows", () => {
  it("writes and reads the file as the fixture records it", async () => {
    const saves = [];
    for (const row of SAVES) saves.push(await saved(row));
    const loads = [];
    for (const row of LOADS) loads.push(await loaded(row));
    await compare("retained-conversation-records.json", { saves, loads });
  });

  it("reports a record with a host outside ASCII as unavailable and keeps it", async () => {
    const root = await temporaryRoot();
    const bytes = text({
      conversationUrl: "https://ch\u0430tgpt.com/c/12345678",
    });
    const target = path.join(root, FILE);
    await fs.writeFile(target, bytes, { mode: 0o600 });
    let store: unknown = null;
    const result = await recoverChatGptConversation<
      PrivateChatGptConversationStore,
      ChatGptConversationRecord
    >({
      create: () => new PrivateChatGptConversationStore({ root }),
      canonicalUrl: (url) => canonicalChatGptConversationUrl(url, null),
      setStore: (value) => {
        store = value;
      },
      setConversation: () => undefined,
    });
    expect(result).toEqual({ retainedUrl: null });
    expect(store).toBeNull();
    expect(await fs.readFile(target, "utf8")).toBe(bytes);
  });

  it("decides over the record as the fixture records it", async () => {
    const addresses = ADDRESSES.map(({ url, origin }) => ({
      url,
      origin,
      canonical: canonicalChatGptConversationUrl(url, origin) === url,
    }));
    const recoveries = [
      await recovery("none", ADDRESS, null),
      await recovery("failed", ADDRESS, null),
      await recovery("unresolved", ADDRESS, null),
    ];
    for (const { url, origin } of ADDRESSES) {
      recoveries.push(await recovery("retained", url, origin));
    }
    const sessions = views();
    const retain = await retentions();
    const seen = new Set<string>(
      [...sessions.flatMap((row) => [row.state, row.continuity])].concat(
        retain.map((row) => row.answer),
      ),
    );
    expect([...seen].sort()).toEqual(Object.keys(VIEWS).sort());
    expect(
      [...new Set(sessions.flatMap((row) => row.refusal ?? []))].sort(),
    ).toEqual([...REFUSALS].sort());
    await compare("retained-conversation-policy.json", {
      addresses,
      sessions,
      retentions: retain,
      recoveries,
    });
  });
});
