// Replays tests/fixtures/route-turn-cases.json, with the stricter answers of
// route-turn-stricter.json, against the provider over the turn owner that asks
// Go: the real turn service, its records and the real task registry, as the
// tests/fixtures/route-turn command serves them. What the table calls a task
// write is read from that registry. The page, the caller relay and context
// preparation are stand-ins; the desktop app does not use this owner yet.
import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { mkdtempSync, realpathSync, rmSync } from "node:fs";
import fs from "node:fs/promises";
import { ServerResponse } from "node:http";
import { tmpdir } from "node:os";
import path from "node:path";
import {
  afterAll,
  afterEach,
  beforeAll,
  describe,
  expect,
  it,
  vi,
} from "vitest";

import { spawnCore } from "../../apps/desktop/bridge/client.ts";
import { TaskRegistryBridge } from "../../apps/desktop/bridge/registry.ts";
import { RouteTurnBridge } from "../../apps/desktop/bridge/route.ts";
import type {
  SendGrant,
  SendPermit,
} from "../../apps/desktop/chat/conversation.ts";
import { canonicalJson } from "../../apps/desktop/provider/registry.ts";
import { remoteOwner } from "../../apps/desktop/provider/remote.ts";
import {
  startRouteBRuntime,
  type RouteBToolRelay,
} from "../../apps/desktop/runtime/route.ts";
import { createTurnLifecycle } from "../../apps/desktop/task/turns.ts";
import type {
  ChatGptReadonlyTaskResult,
  ChatGptTaskObserver,
} from "../../src/apps/desktop/chatgpt/route.ts";
import table from "../fixtures/route-turn-cases.json" with { type: "json" };
import stricter from "../fixtures/route-turn-stricter.json" with { type: "json" };
import { wrapped } from "../support/owner.ts";
import { turnOwner } from "../support/tasks.ts";

type Channel = "status" | "commentary" | "answer";

type Step = {
  do: string;
  turn?: string;
  thread?: string;
  tools?: boolean;
  text?: string;
  channel?: Channel;
  call?: string;
  alter?: string;
  page?: string;
  ms?: number;
  code?: string;
  as?: string;
  of?: string;
  result?: "cancelled" | "outcome_unknown";
  expect?: Record<string, unknown>;
};

type Row = {
  page: string;
  stream: string;
  host: string;
  record: "kept" | "absent";
  checkpoint: "acknowledged" | "not";
  task: Record<string, string[]>;
};

type Table = {
  turns: { name: string; events: Step[] }[];
  settle: {
    start: Step;
    streams: Record<
      string,
      {
        tools: boolean;
        events: Step[];
        finalText: string;
        beforeHear: Step[];
      }
    >;
    cancels: Record<string, { beforeEnd: Step[]; afterEnd: Step[] }>;
    rows: Row[];
  };
};

const pages = table.pages as unknown as Readonly<
  Record<
    string,
    Readonly<{ state?: string; code?: string | null; error?: boolean }>
  >
>;

// The table with every stricter answer in the place of the old one. An entry
// that no longer says what the table says fails here.
function held(): Table {
  const copy = structuredClone(table) as unknown as Table;
  for (const entry of stricter.settle.rows) {
    const row = copy.settle.rows.find(
      (found) => found.page === entry.page && found.stream === entry.stream,
    );
    const now = entry.now as Record<string, string[]>;
    for (const [cancel, was] of Object.entries(entry.was)) {
      expect(row?.task[cancel]).toEqual(was);
      expect(now[cancel]).not.toEqual(was);
      row!.task[cancel] = now[cancel]!;
    }
  }
  for (const entry of stricter.turns) {
    const step = copy.turns.find((found) => found.name === entry.name)?.events[
      entry.event
    ];
    expect(step?.expect).toEqual(entry.was);
    expect(entry.now).not.toEqual(entry.was);
    step!.expect = entry.now;
  }
  return copy;
}

const expected = held();

// Cases this composition cannot run. The Go replay of the same table runs them
// with a stand-in registry and its own syncs.
const LEFT_OUT = new Map([
  [
    "eight turns are active at once and the ninth is refused before it is recorded",
    "the registry holds five live tasks",
  ],
  [
    "a continuation is served while eight turns are active",
    "the registry holds five live tasks",
  ],
  [
    "the record and its directory are synced before the task is admitted or the page starts",
    "the record is synced by the Go process",
  ],
]);

type Item = Readonly<Record<string, unknown>>;

type Turn = {
  name: string;
  thread: string;
  observer: ChatGptTaskObserver | null;
  invoke: Parameters<RouteBToolRelay["openTurn"]>[0]["invoke"] | null;
  finish: (result: ChatGptReadonlyTaskResult) => void;
  fail: (error: Error) => void;
  page: "not started" | "running" | "returned";
  permit: SendPermit | null;
  text: string;
  sequence: number;
  abort: AbortController;
  server: ServerResponse | null;
  round: Promise<string>;
  calls: { name: string; item: Item }[];
  outputs: Map<string, string>;
};

const tick = () => new Promise<void>((resolve) => setImmediate(resolve));
const pause = () => new Promise<void>((resolve) => setTimeout(resolve, 2));
const message = (error: unknown) => (error as Error).message;
const sha256 = (value: string) =>
  createHash("sha256").update(value).digest("hex");

// Timers of a minute or more run on this clock, which only `elapse` moves. The
// only one in this composition is a turn's lifetime: the Go one is far off.
function virtualClock() {
  const real = {
    set: globalThis.setTimeout,
    clear: globalThis.clearTimeout,
  };
  let now = 0;
  const timers = new Map<object, { due: number; fire: () => void }>();
  vi.spyOn(globalThis, "setTimeout").mockImplementation(((
    fire: () => void,
    ms?: number,
    ...rest: unknown[]
  ) => {
    if ((ms ?? 0) < 60_000) return real.set(fire, ms, ...rest);
    const handle = { unref: () => handle };
    timers.set(handle, { due: now + ms!, fire });
    return handle;
  }) as unknown as typeof setTimeout);
  vi.spyOn(globalThis, "clearTimeout").mockImplementation(((handle: object) => {
    if (!timers.delete(handle)) real.clear(handle as never);
  }) as unknown as typeof clearTimeout);
  return {
    elapse(ms: number) {
      now += ms;
      for (const [handle, timer] of [...timers]) {
        if (timer.due > now) continue;
        timers.delete(handle);
        timer.fire();
      }
    },
  };
}

async function heard(response: Response): Promise<{
  verdict: string;
  call: Item | null;
}> {
  let body: string;
  try {
    body = await response.text();
  } catch {
    return { verdict: "unheard", call: null };
  }
  const events = body
    .split("\n")
    .filter((line) => line.startsWith("data: "))
    .map((line) => JSON.parse(line.slice(6)) as Item);
  const last = events.at(-1);
  if (last?.type === "response.failed") {
    const failed = last.response as { error: { code: string } };
    return { verdict: `failed:${failed.error.code}`, call: null };
  }
  if (last?.type !== "response.completed") {
    return { verdict: "unheard", call: null };
  }
  const item = (last.response as { output: Item[] }).output.at(-1);
  return item?.type === "function_call"
    ? { verdict: "tool", call: item }
    : { verdict: "completed", call: null };
}

let directory: string;
let executable: string;
let launches = 0;
beforeAll(() => {
  directory = realpathSync(mkdtempSync(path.join(tmpdir(), "farol-remote-")));
  executable = path.join(directory, "route-turn");
  execFileSync(
    "go",
    ["build", "-o", executable, "./tests/fixtures/route-turn"],
    { cwd: process.cwd() },
  );
}, 300_000);
afterAll(() => rmSync(directory, { recursive: true, force: true }));

async function startHarness(expiryMs?: number) {
  const root = path.join(directory, `launch-${++launches}`);
  // Go makes its state directory, private to this user.
  const state = path.join(root, "state");
  await fs.mkdir(root);
  const clock = virtualClock();
  let lastServer: ServerResponse | null = null;
  const writeHead = ServerResponse.prototype.writeHead;
  vi.spyOn(ServerResponse.prototype, "writeHead").mockImplementation(function (
    this: ServerResponse,
    ...args: unknown[]
  ) {
    lastServer = this;
    return Reflect.apply(writeHead, this, args) as ServerResponse;
  });

  if (expiryMs !== undefined) {
    process.env.ROUTE_TURN_EXPIRY_MS = String(expiryMs);
  }
  let client: Awaited<ReturnType<typeof spawnCore>>;
  try {
    client = await spawnCore(executable, "profile", "route-turn-cpu", 15_000, {
      profile: {
        beforeSpawn: () => ({
          state: "qualified",
          binding: {
            profileId: "profile",
            root: directory,
            home: directory,
            device: "1",
            inode: "1",
          },
        }),
        close: () => ({ state: "closed" }),
      },
      ownerId: "owner",
      computerId: "computer",
      storeMode: "open",
      stateDirectory: state,
    });
  } finally {
    delete process.env.ROUTE_TURN_EXPIRY_MS;
  }
  const registry = new TaskRegistryBridge(client);
  expect((await registry.open()).status).toBe("done");

  // Requests Go has not answered, apart from the two that wait by design.
  let pending = 0;
  const asked: ((result: "cancelled" | "outcome_unknown") => void)[] = [];
  let bridge!: RouteTurnBridge;
  const owner = remoteOwner({
    connect: (callbacks) => {
      bridge = new RouteTurnBridge(
        {
          get verifiedContext() {
            return client.verifiedContext;
          },
          request: async (method, body, request) => {
            const waits =
              method === "chat.route.next" || method === "chat.route.cancel";
            if (!waits) pending += 1;
            try {
              return await client.request(method, body, request);
            } finally {
              if (!waits) pending -= 1;
            }
          },
        },
        callbacks,
      );
      return bridge;
    },
    desktop: {
      stop: () => new Promise((resolve) => asked.push(resolve)),
      tasksChanged: () => undefined,
    },
  });
  // Until Go has nothing left to answer and what followed an answer has run.
  const quiet = async () => {
    for (let calm = 0; calm < 3;) {
      await pause();
      calm = pending === 0 ? calm + 1 : 0;
    }
  };

  const turns = new Map<string, Turn>();
  const epochs = new Map<string, number>();
  const tickets = new Map<
    string,
    {
      thread: string;
      resolve: ((result: "cancelled" | "outcome_unknown") => void) | undefined;
      answer: Promise<unknown>;
    }
  >();
  const acknowledged: string[] = [];
  const toolRefusals: Record<string, string> = {};
  let taskAdmissions = 0;
  let unreadable = false;
  const sent = new Map<string, { turn: Turn; response: Promise<Response> }>();
  const startedPages = new Map<string, Promise<"page">>();
  const pageStarts = new Map<string, () => void>();
  let refusal: string | null = null;
  let toolOutput: (() => void) | null = null;
  // The grant port of the page run that is about to start.
  let sends: SendGrant | undefined;

  const recordFile = (name: string, thread: string) =>
    path.join(
      state,
      "provider-turns",
      `${sha256(
        canonicalJson({
          sessionId: thread,
          threadId: thread,
          turnId: name,
          rootTurnId: name,
        }),
      )}.json`,
    );
  const task = async (thread: string) => {
    const read = await registry.read();
    if (read.status !== "done") throw new Error(read.code);
    return read.value.tasks.find((item) => item.taskId === thread)?.lifecycle;
  };

  // What each thread's task has read, one entry for each change seen between two
  // steps. The registry keeps the last value only.
  const seen = new Map<string, string[]>();
  const sample = async () => {
    await quiet();
    const threads = new Set([...turns.values()].map((turn) => turn.thread));
    for (const thread of threads) {
      const values = seen.get(thread) ?? [];
      seen.set(thread, values);
      const lifecycle = await task(thread);
      if (lifecycle !== undefined && lifecycle !== values.at(-1)) {
        values.push(lifecycle);
      }
    }
  };

  const surface = {
    runReadonlyTask: async (
      prompt: string,
      _attachments: readonly [],
      observer: ChatGptTaskObserver,
    ): Promise<ChatGptReadonlyTaskResult> => {
      const turn = turns.get(prompt.split("\n")[0]!)!;
      turn.observer = observer;
      turn.page = "running";
      // The stand-in page takes its grant as it starts, so a Send counts as
      // possible from here.
      turn.permit = await sends!.ask();
      expect(turn.permit.kind).toBe("go");
      const result = new Promise<ChatGptReadonlyTaskResult>(
        (resolve, reject) => {
          turn.finish = resolve;
          turn.fail = reject;
        },
      );
      pageStarts.get(turn.name)?.();
      return result;
    },
  };
  const lifecycle = createTurnLifecycle({
    ended: () => undefined,
    surfaceFor: async (thread) => {
      taskAdmissions += 1;
      if (refusal !== null) {
        const code = refusal;
        refusal = null;
        return { ok: false, code };
      }
      epochs.set(thread, (epochs.get(thread) ?? 0) + 1);
      return { ok: true, surface };
    },
    owner: turnOwner({ apply: () => undefined }).owner,
    epoch: (thread) => epochs.get(thread) ?? 0,
    endAdmission: () => undefined,
  });
  const relay: RouteBToolRelay = {
    openTurn: (input) => {
      turns.get(input.identity.turnId)!.invoke = input.invoke;
      return {
        ticket: "1".repeat(64),
        binding: "2".repeat(64),
        close: () => undefined,
      } as unknown as ReturnType<RouteBToolRelay["openTurn"]>;
    },
  };
  const runtime = await startRouteBRuntime({
    ready: () => true,
    stateRoot: path.join(root, "desktop"),
    surfaces: lifecycle.surfaces,
    relay,
    wrapOwner: () =>
      wrapped(owner, async (method, question, args) => {
        const answer = await question(...args);
        const start = answer as { kind?: string; sends?: SendGrant };
        if (method === "start" && start.kind === "started") sends = start.sends;
        return answer;
      }),
    compaction: {
      compact: vi.fn(),
      prepareTurn: async ({ body }) => {
        const metadata = (body as { client_metadata: { turn_id: string } })
          .client_metadata;
        return {
          ok: true,
          value: {
            trustedContext: null,
            delivered: () => acknowledged.push(metadata.turn_id),
          },
        };
      },
    },
  });

  const post = (body: unknown, signal: AbortSignal) =>
    fetch(`${runtime.endpoint.baseUrl}/responses`, {
      method: "POST",
      headers: {
        authorization: `Bearer ${runtime.endpoint.token}`,
        "content-type": "application/json",
      },
      body: JSON.stringify(body),
      signal,
    });
  const request = (turn: Turn, input: unknown, tools: unknown[]) => ({
    model: "chatgpt",
    stream: true,
    input,
    tools,
    client_metadata: {
      session_id: turn.thread,
      thread_id: turn.thread,
      turn_id: turn.name,
      root_turn_id: turn.name,
    },
  });
  const refusalOf = async (response: Response) => {
    const { error } = (await response.json()) as { error: { code: string } };
    return { http: response.status, code: error.code };
  };
  const delivery = async (act: () => void | Promise<void>) => {
    try {
      await act();
      return { accepted: true };
    } catch (error) {
      return { refused: message(error) };
    }
  };

  async function send(step: Step) {
    const known = turns.get(step.turn!);
    const turn: Turn = {
      name: step.turn!,
      thread: step.thread!,
      observer: null,
      invoke: null,
      finish: () => undefined,
      fail: () => undefined,
      page: "not started",
      permit: null,
      text: "",
      sequence: 0,
      abort: new AbortController(),
      server: null,
      round: Promise.resolve("none"),
      calls: [],
      outputs: new Map(),
    };
    if (!known || known.page === "not started") turns.set(turn.name, turn);
    startedPages.set(
      turn.name,
      new Promise<"page">((resolve) => {
        pageStarts.set(turn.name, () => resolve("page"));
      }),
    );
    const body = request(
      turn,
      [
        {
          type: "message",
          role: "user",
          content: [{ type: "input_text", text: turn.name }],
        },
      ],
      step.tools ? [table.request.tool] : [],
    );
    // A record the Go process could not make durable, stood in for by one it
    // cannot read; after that answer it turns out to be there.
    const record = recordFile(turn.name, turn.thread);
    const broken = unreadable;
    unreadable = false;
    if (broken) {
      await fs.mkdir(path.dirname(record), { recursive: true, mode: 0o700 });
      await fs.writeFile(record, "{", { mode: 0o600 });
    }
    const response = post(body, turn.abort.signal).then(async (answered) => {
      if (broken) {
        const intent = sha256(
          canonicalJson({
            model: body.model,
            input: body.input,
            tools: body.tools,
          }),
        );
        await fs.writeFile(
          record,
          JSON.stringify({ schema: 1, intentSha256: intent }),
        );
      }
      return answered;
    });
    response.catch(() => undefined);
    sent.set(turn.name, { turn, response });
  }

  async function answer(name: string) {
    const { turn, response: pendingResponse } = sent.get(name)!;
    const response = await pendingResponse;
    if (response.status !== 200) return refusalOf(response);
    turn.server = lastServer;
    const round = heard(response);
    follow(turn, round);
    const first = await Promise.race([startedPages.get(name)!, round]);
    return first === "page"
      ? { page: "started" }
      : { failed: first.verdict.replace("failed:", "") };
  }

  function follow(turn: Turn, round: ReturnType<typeof heard>) {
    turn.round = round.then(({ verdict, call: item }) => {
      if (item) {
        const { cmd } = JSON.parse(String(item.arguments)) as { cmd: string };
        turn.calls.push({ name: cmd, item });
      }
      return verdict;
    });
  }

  async function call(turn: Turn, name: string) {
    const outstanding = turn.calls.length > turn.outputs.size;
    const round = turn.round;
    const invocation = turn.invoke!({
      name: "exec_command",
      namespace: null,
      arguments: { cmd: name },
    } as unknown as Parameters<NonNullable<Turn["invoke"]>>[0]).then(
      (output) => {
        turn.outputs.set(name, output);
        toolOutput?.();
        return null;
      },
      (error: unknown) => {
        toolRefusals[name] = message(error);
        return message(error);
      },
    );
    await quiet();
    const immediate = await Promise.race([invocation, tick()]);
    if (typeof immediate === "string") return { refused: immediate };
    if (outstanding) return { pending: true };
    const outcome = await Promise.race([invocation, round]);
    return outcome === "tool"
      ? { issued: true }
      : { refused: await invocation };
  }

  async function resume(turn: Turn, alter: string | undefined) {
    const entries = turn.calls.flatMap(({ name, item }) => [
      item,
      {
        type: "function_call_output",
        call_id: item.call_id,
        output: `out-${name}`,
      },
    ]);
    const otherId = (value: unknown) =>
      String(value).replace(/.$/u, (last) => (last === "0" ? "1" : "0"));
    const input =
      alter === "earlierRound"
        ? entries.slice(0, 2)
        : entries.map((entry, index) =>
            (alter === "callId" && index < 2) ||
            (alter === "outputCallId" && index === 1)
              ? { ...entry, call_id: otherId((entry as Item).call_id) }
              : entry,
          );
    const body = request(turn, input, []);
    if (alter === "identity") {
      body.client_metadata.turn_id = `${turn.name}-other`;
      body.client_metadata.root_turn_id = `${turn.name}-other`;
    }
    const abort = new AbortController();
    const answered = new Promise<void>((resolve) => {
      toolOutput = resolve;
    });
    const response = await post(body, abort.signal);
    if (response.status !== 200) {
      const refused = await refusalOf(response);
      return refused.code === "FAROL_CONTINUATION_INVALID"
        ? { ...refused, why: runtime.provider.diagnostics().lastRefusalCode }
        : refused;
    }
    turn.abort = abort;
    turn.server = lastServer;
    follow(turn, heard(response));
    await answered;
    const name = turn.calls[turn.outputs.size - 1]!.name;
    return { round: "open", toolOutput: turn.outputs.get(name) };
  }

  async function finishPage(turn: Turn, page: string, text: string) {
    turn.page = "returned";
    const end = pages[page]!;
    if (end.error) turn.fail(new Error("PAGE_FAILED"));
    else {
      // The stand-in page pressed nothing and says so under its grant.
      if (
        turn.permit?.kind === "go" &&
        (end.state === "failed_before_submit" ||
          end.state === "not_authenticated")
      ) {
        await turn.permit.report("withheld");
      }
      turn.finish({
        state: end.state,
        code: end.code,
        deltaCount: turn.sequence,
        observedCharacters: text.length,
        outputText: text,
      } as ChatGptReadonlyTaskResult);
    }
    await quiet();
  }

  async function check(wanted: Readonly<Record<string, unknown>>) {
    await quiet();
    const actual: Record<string, unknown> = {};
    for (const [field, value] of Object.entries(wanted)) {
      if (field === "activeTurns") {
        actual[field] = runtime.provider.diagnostics().activeTurns;
      } else if (field === "held") {
        const threads = new Set([...turns.values()].map((turn) => turn.thread));
        actual[field] = [...threads].filter((thread) => runtime.owns(thread));
      } else if (field === "task") {
        // Every write is a change from "running", which the table does not list.
        actual[field] = Object.fromEntries(
          Object.keys(value as object).map((thread) => [
            thread,
            (seen.get(thread) ?? []).filter((one) => one !== "running"),
          ]),
        );
      } else if (field === "record") {
        actual[field] = Object.fromEntries(
          await Promise.all(
            Object.keys(value as object).map(async (key) => {
              const turn = turns.get(key)!;
              const there = await fs
                .stat(recordFile(turn.name, turn.thread))
                .then(
                  () => true,
                  () => false,
                );
              return [key, there ? "kept" : "absent"];
            }),
          ),
        );
      } else if (field === "acknowledged") {
        actual[field] = [...acknowledged];
      } else if (field === "pages") {
        actual[field] = Object.fromEntries(
          Object.keys(value as object).map((key) => [
            key,
            turns.get(key)!.page,
          ]),
        );
      } else if (field === "toolRefusals") {
        await tick();
        actual[field] = { ...toolRefusals };
      } else if (field === "taskAdmissions") {
        actual[field] = taskAdmissions;
      } else {
        throw new Error(`UNKNOWN_CHECK:${field}`);
      }
    }
    return actual;
  }

  async function run(step: Step): Promise<unknown> {
    const actual = await apply(step);
    if (step.do === "check") return actual;
    // A send that waits for its record has nothing to sample yet.
    if (step.do !== "send") await sample();
    return actual;
  }

  async function apply(step: Step): Promise<unknown> {
    const turn = turns.get(step.turn ?? "")!;
    switch (step.do) {
      case "start":
        await send(step);
        return answer(step.turn!);
      case "send":
        await send(step);
        return undefined;
      case "answer":
        return answer(step.turn!);
      case "failSync":
        unreadable = true;
        return undefined;
      case "text":
        return delivery(async () => {
          const text = `${turn.text}${step.text!}`;
          turn.sequence += 1;
          turn.text = text;
          await turn.observer!.onTextDelta!({
            sequence: turn.sequence,
            delta: step.text!,
            text,
            observedCharacters: text.length,
          });
        });
      case "brokenText":
        return delivery(async () => {
          await turn.observer!.onTextDelta!({
            sequence: turn.sequence + 5,
            delta: "x",
            text: "x",
            observedCharacters: 1,
          });
        });
      case "item":
        return delivery(async () => {
          turn.sequence += 1;
          await turn.observer!.onVisibleItem!({
            sequence: turn.sequence,
            id: `item-${turn.sequence}`,
            channel: step.channel!,
            text: step.text!,
          });
        });
      case "tool":
        return call(turn, step.call!);
      case "continue":
        return resume(turn, step.alter);
      case "return":
        return finishPage(turn, step.page!, step.text!);
      case "hear":
        return { host: await turn.round };
      case "hostLost": {
        const server = turn.server!;
        const closed = new Promise<void>((resolve) => {
          server.once("close", () => resolve());
        });
        turn.abort.abort();
        await closed;
        return undefined;
      }
      case "elapse":
        clock.elapse(step.ms!);
        await quiet();
        return undefined;
      case "close":
        await runtime.close();
        await quiet();
        return undefined;
      case "startCancel": {
        await quiet();
        const inspected = await bridge.inspect(step.thread!);
        if (inspected.status !== "done") throw new Error(inspected.code);
        const answered = bridge.cancel(step.thread!, inspected.value.epoch);
        let over = false;
        void answered.then(() => (over = true));
        // Either Go asks the page to stop, or it answers without it.
        while (!over && asked.length === 0) await pause();
        tickets.set(step.as!, {
          thread: step.thread!,
          resolve: asked.shift(),
          answer: answered,
        });
        return undefined;
      }
      case "finishCancel": {
        await quiet();
        const ticket = tickets.get(step.as!)!;
        const before = await task(ticket.thread);
        ticket.resolve?.(step.result!);
        await ticket.answer;
        await quiet();
        return { written: (await task(ticket.thread)) !== before };
      }
      case "refuseAdmission":
        refusal = step.code!;
        return undefined;
      case "check":
        await sample();
        return check(step.expect!);
      default:
        throw new Error(`UNKNOWN_EVENT:${step.do}`);
    }
  }

  return {
    run,
    async close() {
      for (const resolve of asked.splice(0)) resolve("outcome_unknown");
      await runtime.close();
      for (const turn of turns.values()) {
        if (turn.page === "running") {
          await finishPage(turn, "outcome_unknown", "");
        }
      }
      bridge.close();
      // A poll that is out when the pipe closes cannot be answered, which the
      // server reports with its exit code.
      expect((await client.closeAndObserve()).forced).toBe(false);
    },
  };
}

let harness: Awaited<ReturnType<typeof startHarness>> | undefined;
afterEach(async () => {
  await harness?.close();
  harness = undefined;
  vi.restoreAllMocks();
});

async function replay(events: readonly Step[]) {
  harness = await startHarness();
  for (const [index, step] of events.entries()) {
    const actual = await harness.run(step);
    if (step.expect !== undefined) {
      expect(actual, `event ${index}: ${JSON.stringify(step)}`).toEqual(
        step.expect,
      );
    }
  }
}

describe("Route B turn cases over the Go owner", () => {
  it("leaves out only cases the table still has", () => {
    for (const name of LEFT_OUT.keys()) {
      expect(expected.turns.map((entry) => entry.name)).toContain(name);
    }
    for (const entry of stricter.turns) {
      expect(LEFT_OUT.has(entry.name)).toBe(false);
    }
  });

  it.each(expected.turns.filter((entry) => !LEFT_OUT.has(entry.name)))(
    "$name",
    async ({ events }) => {
      await replay(events);
    },
  );

  // One cell of the settle table, composed as the table's note says.
  function cellEvents(row: Row, cancel: string): Step[] {
    const stream = expected.settle.streams[row.stream]!;
    const { beforeEnd, afterEnd } = expected.settle.cancels[cancel]!;
    return [
      { ...expected.settle.start, tools: stream.tools },
      ...stream.events,
      ...beforeEnd,
      { do: "return", turn: "a", page: row.page, text: stream.finalText },
      ...afterEnd,
      ...stream.beforeHear,
      { do: "hear", turn: "a", expect: { host: row.host } },
      {
        do: "check",
        expect: {
          activeTurns: 0,
          held: [],
          // One turn: a second write of the value already there shows as no
          // change.
          task: {
            t: row.task[cancel]!.filter(
              (value, index, all) => value !== all[index - 1],
            ),
          },
          record: { a: row.record },
          acknowledged: row.checkpoint === "acknowledged" ? ["a"] : [],
        },
      },
    ];
  }

  describe.each(Object.keys(expected.settle.cancels))(
    "settles with Cancel %s",
    (cancel) => {
      it.each(expected.settle.rows)(
        "page $page, stream $stream",
        async (row) => {
          await replay(cellEvents(row, cancel));
        },
      );
    },
  );

  it("fails the response of a turn whose lifetime Go saw pass", async () => {
    harness = await startHarness(300);
    await expect(
      harness.run({ do: "start", turn: "a", thread: "t" }),
    ).resolves.toEqual({ page: "started" });
    await expect(harness.run({ do: "hear", turn: "a" })).resolves.toEqual({
      host: "failed:FAROL_TURN_EXPIRED",
    });
  });
});
