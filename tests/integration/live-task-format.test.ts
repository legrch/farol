import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it } from "vitest";
import { createTaskPersist } from "../../apps/desktop/task/persist";
import { PrivateLiveTaskStore } from "../../apps/desktop/task/store";
import { activationObligations } from "../../apps/desktop/update/obligations";
import { MAX_LIVE_TASK_BYTES } from "../../apps/desktop/task/record";
import { LiveTaskRegistry } from "../../src/apps/desktop/live-task-registry";
import type {
  ProductTask,
  ProductTaskAgent,
  ProductTaskContext,
} from "../../src/modules/chat/contract/product-task";

// The bytes of `live-tasks.json` and what each TypeScript reader says about
// them, pinned for the Go codec that takes the file over. The corpus is plain
// JSON so that Go reads the same cases; it describes its own fields. An
// expectation in it changes only when the format or a reader is meant to.

type Verdict = Readonly<{
  store: Readonly<{ canonical: string }> | Readonly<{ refused: string }>;
  obligations: Readonly<{ owes: string[] }> | Readonly<{ refused: string }>;
  restore?: "refused";
}>;
// What a run found. The canonical file stays in bytes: decoding it would turn
// bytes that are not UTF-8 into U+FFFD and match them against the expectation.
type Found = Readonly<{
  store: Readonly<{ canonical: Buffer }> | Readonly<{ refused: string }>;
  obligations: Verdict["obligations"];
  restore?: "refused";
}>;
type Case = Verdict &
  Readonly<{
    name: string;
    text?: string;
    base64?: string;
    padTo?: number;
  }>;

const corpus = JSON.parse(
  await fs.readFile(
    new URL("../fixtures/live-task-registry-corpus.json", import.meta.url),
    "utf8",
  ),
) as { cases: Case[] };

const stamp = "2026-09-18T16:00:00.000Z";
const roots: string[] = [];

afterEach(async () => {
  await Promise.all(
    roots
      .splice(0)
      .map((root) => fs.rm(root, { recursive: true, force: true })),
  );
});

async function profile() {
  const userData = await fs.mkdtemp(path.join(os.tmpdir(), "farol-format-"));
  roots.push(userData);
  const root = path.join(userData, "farol-state", "live-tasks");
  await fs.mkdir(root, { recursive: true, mode: 0o700 });
  return { userData, root, file: path.join(root, "live-tasks.json") };
}

// The persistence the app composes, over a registry and a store on `root`.
function persistence(root: string) {
  const registry = new LiveTaskRegistry(5);
  const urls = new Map<string, string | null>();
  let store: PrivateLiveTaskStore | null = new PrivateLiveTaskStore(
    { root },
    { now: () => Date.parse(stamp) },
  );
  let chain = Promise.resolve();
  const subject = createTaskPersist({
    liveTaskStore: () => store,
    setLiveTaskStore: (value) => {
      store = value;
    },
    liveTaskPersistence: () => chain,
    setLiveTaskPersistence: (value) => {
      chain = value;
    },
    setLiveTaskRegistryRestored: () => undefined,
    setSelectedTaskId: () => undefined,
    chatGptHomeUrl: () => "https://chatgpt.com/",
    liveTaskRegistry: registry,
    liveTaskRoutes: new Map(),
    liveTaskConversationUrls: urls,
    statePaths: () => ({ liveTasks: root }),
    createLiveChatGptRoute: () => ({ dispose: () => undefined }),
    openStore: (at) => new PrivateLiveTaskStore({ root: at }),
    publishTasksState: () => undefined,
    surfaceLiveTaskPersistenceFailure: () => undefined,
    env: {},
  });
  return { registry, urls, subject, opened: () => store !== null };
}

function input(value: Case): Buffer {
  const bytes =
    value.base64 === undefined
      ? Buffer.from(value.text!, "utf8")
      : Buffer.from(value.base64, "base64");
  return value.padTo === undefined
    ? bytes
    : Buffer.concat([Buffer.alloc(value.padTo - bytes.length, " "), bytes]);
}

async function read(value: Case): Promise<Found> {
  const { userData, root, file } = await profile();
  const bytes = input(value);
  await fs.writeFile(file, bytes, { mode: 0o600 });

  const report = await activationObligations(userData);
  const [unreadable] = report.unreadable;
  if (unreadable !== undefined) expect(report.drained).toBe(false);
  const obligations =
    unreadable === undefined
      ? { owes: [...report.obligations] }
      : { refused: unreadable.replace("live-tasks:", "") };

  let loaded;
  try {
    loaded = (await new PrivateLiveTaskStore({ root }).load())!;
  } catch (error) {
    return { store: { refused: (error as Error).message }, obligations };
  }
  const at = Date.parse(loaded.updatedAt);
  await new PrivateLiveTaskStore({ root }, { now: () => at }).save(loaded);
  const store = { canonical: await fs.readFile(file) };

  await fs.writeFile(file, bytes, { mode: 0o600 });
  const app = persistence(root);
  await app.subject.initialize();
  return app.opened()
    ? { store, obligations }
    : { store, obligations, restore: "refused" };
}

describe("live-tasks.json corpus", () => {
  it("holds every case, in strings a reader in any language can decode", () => {
    expect(corpus.cases).toHaveLength(167);
    expect(new Set(corpus.cases.map(({ name }) => name)).size).toBe(167);
    expect(JSON.stringify(corpus)).not.toMatch(
      /(?<!\\)\\ud[89a-f][0-9a-f]{2}/u,
    );
  });

  it.each(corpus.cases.map((value) => [value.name, value] as const))(
    "%s",
    async (_name, value) => {
      const { store, obligations, restore } = value;
      expect(await read(value)).toEqual({
        store:
          "canonical" in store
            ? { canonical: Buffer.from(store.canonical, "utf8") }
            : store,
        obligations,
        ...(restore === undefined ? {} : { restore }),
      });
    },
  );
});

// Every object with its keys reversed: the order in the file comes from the
// schema, never from the object a caller built.
function reversed<T>(value: T): T {
  if (Array.isArray(value)) return value.map(reversed) as T;
  if (typeof value !== "object" || value === null) return value;
  return Object.fromEntries(
    Object.entries(value)
      .reverse()
      .map(([key, member]) => [key, reversed(member)]),
  ) as T;
}

type Entry = Readonly<{ task: ProductTask; url: string | null }>;

function entry(
  overrides: Partial<ProductTask> = {},
  url: string | null = null,
): Entry {
  return {
    task: {
      taskId: "task-a",
      sessionId: "session-a",
      turnId: "turn-a",
      label: "Task",
      provider: "chatgpt",
      requestedModel: null,
      observedModel: null,
      requestedMode: null,
      observedMode: null,
      hasComputer: false,
      pinned: false,
      lifecycle: "idle",
      ...overrides,
    },
    url,
  };
}
const second = { taskId: "task-b", sessionId: "session-b", turnId: "turn-b" };
const agent = (
  overrides: Partial<ProductTaskAgent> = {},
): ProductTaskAgent => ({
  phase: "completed",
  workspaceId: "workspace-a",
  parentDelivery: "acknowledged",
  workspaceEnforcement: "verified",
  resultAvailable: true,
  ...overrides,
});
const context = (
  overrides: Partial<ProductTaskContext> = {},
): ProductTaskContext => ({
  epoch: 1,
  phase: "active",
  source: null,
  code: null,
  ...overrides,
});
const emoji = (count: number) => "\ud83d\ude00".repeat(count);

async function written(revision: number, entries: Entry[]) {
  const { root, file } = await profile();
  const app = persistence(root);
  if (revision > 0 || entries.length > 0) {
    app.registry.restore(
      reversed({ revision, tasks: entries.map(({ task }) => task) }),
    );
  }
  for (const { task, url } of entries) app.urls.set(task.taskId, url);
  await app.subject.persist();
  return fs.readFile(file);
}

function golden(name: string): Buffer {
  const value = corpus.cases.find((each) => each.name === `golden-${name}`)!;
  expect(value.store).toEqual({ canonical: value.text });
  return Buffer.from(value.text!, "utf8");
}

describe("the bytes the store writes", () => {
  it("writes the empty registry", async () => {
    expect(await written(0, [])).toEqual(golden("empty"));
  });

  it("writes every field, in schema order, without the runtime mark", async () => {
    const pinned = entry(
      {
        label: "Pinned Codex task 1",
        requestedModel: "Account default",
        observedModel: "Observed model",
        requestedMode: "Account default",
        observedMode: "Observed mode",
        hasComputer: true,
        pinned: true,
        lifecycle: "completed",
        turnInFlight: true,
        agent: agent({
          assignmentBindingSha256: "0123456789abcdef".repeat(4),
          observation: "unavailable",
        }),
        context: context({
          epoch: 3,
          phase: "host_context_confirmed",
          source: "retained_agent",
          code: "CONTEXT_CODE",
        }),
      },
      "https://chatgpt.com/c/0123",
    );
    const unknown = entry({
      ...second,
      label: "ChatGPT task 2",
      lifecycle: "outcome_unknown",
      agent: agent({
        phase: "outcome_unknown",
        parentDelivery: "pending",
        workspaceEnforcement: "not_applicable",
        resultAvailable: false,
      }),
      context: context({ source: "canonical_history" }),
    });
    expect(await written(42, [pinned, unknown])).toEqual(golden("full"));
  });

  it("writes a null agent and context as null and omits absent ones", async () => {
    const bytes = await written(2, [
      entry({ agent: null, context: null }),
      entry(second),
    ]);
    expect(bytes).toEqual(golden("optional"));
    const text = bytes.toString("utf8");
    expect(text.match(/"agent": null/gu)).toHaveLength(1);
    expect(text.match(/"context": null/gu)).toHaveLength(1);
  });

  it("escapes only what JSON.stringify escapes", async () => {
    const bytes = await written(3, [
      entry(
        {
          taskId: "<&>\u2028\u2029\ud800",
          sessionId: "\udc00 \ud83d\ude00 \u0000\u0001\b\f\n\r\t\u001f\u007f",
          turnId: '"\\/\ufeff\uffff\u0085',
          label: "a <b> & c \u2028 \u2029 \ud800 \ud83d\ude00 d",
          requestedModel: "<model>&\u2028\ud83d\ude00",
        },
        "https://chatgpt.com/c/<a>&b=\u00e9\u2028\ud83d\ude00#'\"",
      ),
    ]);
    expect(bytes).toEqual(golden("escapes"));
    // HTML characters and the line separators stay raw; only a lone
    // surrogate and the C0 controls are escaped.
    expect(bytes.toString("utf8")).toContain(
      '"taskId": "<&>\u2028\u2029\\ud800"',
    );
  });

  it("writes the longest legal values, counted in code points", async () => {
    const bytes = await written(Number.MAX_SAFE_INTEGER, [
      entry(
        {
          taskId: emoji(120),
          sessionId: "s".repeat(120),
          turnId: "\u00e9".repeat(120),
          label: emoji(80),
          requestedModel: "m".repeat(120),
          observedModel: emoji(120),
          requestedMode: "\u4efb".repeat(120),
          observedMode: "o".repeat(120),
          agent: agent({
            assignmentBindingSha256: "f".repeat(64),
            workspaceId: "w".repeat(120),
            observation: "current",
          }),
          context: context({
            epoch: Number.MAX_SAFE_INTEGER,
            code: emoji(160),
          }),
        },
        "https://chatgpt.com/c/" + emoji(2048 - 22),
      ),
    ]);
    expect(bytes).toEqual(golden("longest"));
  });

  it("keeps the largest legal record under the read bound it never checks on write", async () => {
    // Six bytes for each code point is the most a string can cost.
    const widest = (count: number) => "\ud800".repeat(count);
    const id = (index: number) => widest(119) + String(index);
    const entries = [0, 1, 2, 3, 4].map((index) =>
      entry(
        {
          taskId: id(index),
          sessionId: id(index),
          turnId: id(index),
          label: widest(80),
          requestedModel: widest(120),
          observedModel: widest(120),
          requestedMode: widest(120),
          observedMode: widest(120),
          lifecycle: "outcome_unknown",
          agent: agent({
            assignmentBindingSha256: "f".repeat(64),
            workspaceId: widest(120),
            phase: "outcome_unknown",
            workspaceEnforcement: "not_applicable",
            observation: "unavailable",
          }),
          context: context({
            epoch: Number.MAX_SAFE_INTEGER,
            phase: "host_context_confirmed",
            source: "canonical_history",
            code: widest(160),
          }),
        },
        "https://chatgpt.com/c/" + widest(2048 - 22),
      ),
    );
    const bytes = await written(Number.MAX_SAFE_INTEGER, entries);
    expect(bytes.length).toBeGreaterThan(90_000);
    expect(bytes.length).toBeLessThan(MAX_LIVE_TASK_BYTES);
  });
});
