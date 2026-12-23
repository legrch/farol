// Replays tests/fixtures/route-turn-cases.json against the Route B provider and
// conversation runner over an owner in this process: today's rules with their
// private journal, writing each turn's task as Go does. The product's owner is
// Go's, which tests/contract/remote-turn.test.ts replays. The page, the caller
// relay and context
// preparation are stand-ins, so this is no evidence about ChatGPT, a relay
// socket or a stored checkpoint. What each event and field means is stated in
// the table, for a runner in another language.
import { createHash } from "node:crypto";
import fs from "node:fs/promises";
import { ServerResponse } from "node:http";
import os from "node:os";
import path from "node:path";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type {
  ChatGptReadonlyTaskResult,
  ChatGptTaskObserver,
} from "../../src/apps/desktop/chatgpt/route";
import {
  PrivateProviderTurnJournal,
  type ProviderTurnJournal,
} from "../../apps/desktop/provider/journal";
import { canonicalJson } from "../../apps/desktop/provider/registry";
import {
  startRouteBRuntime,
  type RouteBRuntime,
  type RouteBTaskSurfaces,
  type RouteBToolRelay,
} from "../../apps/desktop/runtime/route";
import table from "../fixtures/route-turn-cases.json" with { type: "json" };
import { delayedOwner, testOwner, writingOwner } from "../support/owner";
import { createTurnTable } from "../support/table";

type Sync = "file" | "directory";
type Channel = "status" | "commentary" | "answer";

type Step = Readonly<{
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
  of?: Sync;
  result?: "cancelled" | "outcome_unknown";
  expect?: Readonly<Record<string, unknown>>;
}>;

type Row = Readonly<{
  page: string;
  stream: string;
  host: string;
  record: "kept" | "absent";
  checkpoint: "acknowledged" | "not";
  task: Readonly<Record<string, readonly string[]>>;
  known?: string;
}>;

type Settle = Readonly<{
  start: Step;
  streams: Readonly<
    Record<
      string,
      Readonly<{
        tools: boolean;
        events: readonly Step[];
        finalText: string;
        beforeHear: readonly Step[];
      }>
    >
  >;
  cancels: Readonly<
    Record<
      string,
      Readonly<{ beforeEnd: readonly Step[]; afterEnd: readonly Step[] }>
    >
  >;
  rows: readonly Row[];
}>;

const cases = table.turns as unknown as readonly Readonly<{
  name: string;
  events: readonly Step[];
}>[];
const settle = table.settle as unknown as Settle;
const pages = table.pages as unknown as Readonly<
  Record<
    string,
    Readonly<{ state?: string; code?: string | null; error?: boolean }>
  >
>;

type Item = Readonly<Record<string, unknown>>;

type Turn = {
  name: string;
  thread: string;
  observer: ChatGptTaskObserver | null;
  invoke: Parameters<RouteBToolRelay["openTurn"]>[0]["invoke"] | null;
  finish: (result: ChatGptReadonlyTaskResult) => void;
  fail: (error: Error) => void;
  page: "not started" | "running" | "returned";
  text: string;
  sequence: number;
  // The host's side of the open response, and what it last heard.
  abort: AbortController;
  server: ServerResponse | null;
  round: Promise<string>;
  calls: { name: string; item: Item }[];
  outputs: Map<string, string>;
};

const TOOL = table.request.tool;

const tick = () => new Promise<void>((resolve) => setImmediate(resolve));
const message = (error: unknown) => (error as Error).message;
const identity = (turn: string, thread: string) => ({
  sessionId: thread,
  threadId: thread,
  turnId: turn,
  rootTurnId: turn,
});

// Timers of a minute or more run on this clock, which only `elapse` moves. The
// only one in this composition is a turn's lifetime.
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

// The durable syncs of the record files and of their directory: which have
// completed, which are held and which is made to fail.
function syncControl(records: string) {
  const open = fs.open.bind(fs);
  let holding = false;
  let failing: Sync | null = null;
  const done: Sync[] = [];
  const held = new Map<Sync, () => void>();
  const awaited = new Map<Sync, () => void>();
  vi.spyOn(fs, "open").mockImplementation(async (file, flags, mode) => {
    const handle = await open(file, flags, mode);
    const name = String(file);
    if (name !== records && !name.startsWith(records + path.sep)) return handle;
    const of: Sync = name === records ? "directory" : "file";
    const sync = handle.sync.bind(handle);
    vi.spyOn(handle, "sync").mockImplementation(async () => {
      if (failing === of) {
        failing = null;
        throw new Error("SYNC_FAILED");
      }
      if (holding) {
        await new Promise<void>((release) => {
          held.set(of, release);
          awaited.get(of)?.();
        });
      }
      await sync();
      done.push(of);
    });
    return handle;
  });
  return {
    done,
    hold() {
      holding = true;
    },
    fail(of: Sync) {
      failing = of;
    },
    blocked: () => held.size > 0,
    async reached(of: Sync) {
      if (held.has(of)) return;
      await new Promise<void>((resolve) => awaited.set(of, resolve));
    },
    finish(of: Sync) {
      held.get(of)!();
      held.delete(of);
    },
    releaseAll() {
      holding = false;
      for (const release of held.values()) release();
      held.clear();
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

async function startHarness(seed: number | null) {
  const late = seed === null ? null : delayedOwner(seed);
  const root = await fs.mkdtemp(path.join(os.tmpdir(), "farol-turn-cases-"));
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

  const turns = new Map<string, Turn>();
  const epochs = new Map<string, number>();
  const writes = new Map<string, string[]>();
  const tickets = new Map<
    string,
    ReturnType<ReturnType<typeof createTurnTable>["startCancel"]>
  >();
  const acknowledged: string[] = [];
  const toolRefusals: Record<string, string> = {};
  const beforeWork: Record<string, Record<string, unknown>> = {};
  let taskAdmissions = 0;
  const syncs = syncControl(path.join(root, "provider-turns"));
  const sent = new Map<string, { turn: Turn; response: Promise<Response> }>();
  const startedPages = new Map<string, Promise<"page">>();
  const releases: Promise<void>[] = [];
  const pageStarts = new Map<string, () => void>();
  const admissions = new Map<string, readonly Sync[]>();
  let refusal: string | null = null;
  let toolOutput: (() => void) | null = null;

  // Waits until a late owner has nothing left to answer, unless it is waiting
  // for a sync the case holds.
  const answered = async () => {
    while (late && late.pending() > 0 && !syncs.blocked()) await tick();
  };

  const recordOf = async (turn: Turn) => {
    const key = canonicalJson(identity(turn.name, turn.thread));
    const name = `${createHash("sha256").update(key).digest("hex")}.json`;
    try {
      await fs.stat(path.join(root, "provider-turns", name));
      return "kept";
    } catch (error) {
      if ((error as NodeJS.ErrnoException).code === "ENOENT") return "absent";
      throw error;
    }
  };
  const written = (thread: string) => {
    const list = writes.get(thread) ?? [];
    writes.set(thread, list);
    return list;
  };
  // The turn the host is asking to have admitted right now.
  let admitting: Turn | null = null;

  const surface = {
    runReadonlyTask: async (
      prompt: string,
      _attachments: readonly [],
      observer: ChatGptTaskObserver,
    ): Promise<ChatGptReadonlyTaskResult> => {
      const turn = turns.get(prompt.split("\n")[0]!)!;
      turn.observer = observer;
      turn.page = "running";
      const hooks = { onDispatchIntent: "intent", beforeSend: "gate" };
      beforeWork[turn.name] = {
        syncedAtAdmission: admissions.get(turn.name),
        syncedAtPage: [...syncs.done],
        sendHooks: Object.entries(hooks)
          .filter(([hook]) => hook in observer)
          .map(([, word]) => word),
      };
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
  // The turn table of the tasks, written where Go writes them.
  const turnTable = createTurnTable();
  const epochOf = (thread: string) => epochs.get(thread) ?? 0;
  // The task's page as the product opens it. A case that refuses the admission
  // is refused before the claim, where the product checks.
  const surfaces: RouteBTaskSurfaces = {
    admit: async () => {
      if (refusal !== null) {
        const code = refusal;
        refusal = null;
        taskAdmissions += 1;
        return { ok: false, code };
      }
      return {
        ok: true,
        open: async () => {
          taskAdmissions += 1;
          if (admitting) admissions.set(admitting.name, [...syncs.done]);
          return { ok: true, surface };
        },
        release: () => undefined,
      };
    },
  };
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
  const durable = new PrivateProviderTurnJournal({
    root: path.join(root, "provider-turns"),
  });
  const journal: ProviderTurnJournal = {
    admit: (key, intent) => durable.admit(key, intent),
    release: (key) => {
      const released = durable.release(key);
      releases.push(released);
      return released;
    },
  };
  const decided = testOwner(root, journal);
  const runtime: RouteBRuntime = await startRouteBRuntime({
    ready: () => true,
    stateRoot: root,
    surfaces,
    relay,
    owner: writingOwner(late ? late.wrap(decided) : decided, {
      claimed: (thread) => {
        epochs.set(thread, epochOf(thread) + 1);
        turnTable.open(thread, epochOf(thread));
      },
      ended: (thread, result) => {
        const value = turnTable.settle(thread, epochOf(thread), result);
        if (value) written(thread).push(value);
      },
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

  function send(step: Step) {
    const known = turns.get(step.turn!);
    const turn: Turn = {
      name: step.turn!,
      thread: step.thread!,
      observer: null,
      invoke: null,
      finish: () => undefined,
      fail: () => undefined,
      page: "not started",
      text: "",
      sequence: 0,
      abort: new AbortController(),
      server: null,
      round: Promise.resolve("none"),
      calls: [],
      outputs: new Map(),
    };
    // A repeat of a turn that reached its page keeps that turn: only its
    // answer is new.
    if (!known || known.page === "not started") turns.set(turn.name, turn);
    startedPages.set(
      turn.name,
      new Promise<"page">((resolve) => {
        pageStarts.set(turn.name, () => resolve("page"));
      }),
    );
    admitting = turn;
    syncs.done.length = 0;
    const response = post(
      request(
        turn,
        [
          {
            type: "message",
            role: "user",
            content: [{ type: "input_text", text: turn.name }],
          },
        ],
        step.tools ? [TOOL] : [],
      ),
      turn.abort.signal,
    );
    // A case that fails before `answer` must not leave a rejection unhandled.
    response.catch(() => undefined);
    sent.set(turn.name, { turn, response });
  }

  async function answer(name: string) {
    const { turn, response: pending } = sent.get(name)!;
    const response = await pending;
    if (response.status !== 200) return refusalOf(response);
    turn.server = lastServer;
    const round = heard(response);
    follow(turn, round);
    const first = await Promise.race([startedPages.get(name)!, round]);
    return first === "page"
      ? { page: "started" }
      : { failed: first.verdict.replace("failed:", "") };
  }

  async function call(turn: Turn, name: string) {
    // Read before the call: an earlier one may still await the host.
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
    // A call the turn does not take is refused at once; one it takes stays
    // open until the host answers it.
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

  // Keeps the call a round ended with, for the continuation that answers it.
  function follow(turn: Turn, round: ReturnType<typeof heard>) {
    turn.round = round.then(({ verdict, call: item }) => {
      if (item) {
        const { cmd } = JSON.parse(String(item.arguments)) as { cmd: string };
        turn.calls.push({ name: cmd, item });
      }
      return verdict;
    });
  }

  async function finishPage(turn: Turn, page: string, text: string) {
    turn.page = "returned";
    const end = pages[page]!;
    if (end.error) turn.fail(new Error("PAGE_FAILED"));
    else {
      turn.finish({
        state: end.state,
        code: end.code,
        deltaCount: turn.sequence,
        observedCharacters: text.length,
        outputText: text,
      } as ChatGptReadonlyTaskResult);
    }
    await tick();
    await answered();
    await Promise.all(releases);
  }

  async function check(expected: Readonly<Record<string, unknown>>) {
    await answered();
    const actual: Record<string, unknown> = {};
    for (const [field, value] of Object.entries(expected)) {
      if (field === "activeTurns") {
        actual[field] = runtime.provider.diagnostics().activeTurns;
      } else if (field === "held") {
        const threads = new Set([...turns.values()].map((turn) => turn.thread));
        actual[field] = [...threads].filter((thread) => runtime.owns(thread));
      } else if (field === "task") {
        actual[field] = Object.fromEntries(
          Object.keys(value as object).map((key) => [key, [...written(key)]]),
        );
      } else if (field === "record") {
        actual[field] = Object.fromEntries(
          await Promise.all(
            Object.keys(value as object).map(async (key) => {
              // A repeat that was refused keeps the turn it repeats.
              const turn = turns.get(key)!;
              return [key, await recordOf(turn)];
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
      } else if (field === "beforeWork") {
        actual[field] = Object.fromEntries(
          Object.keys(value as object).map((key) => [key, beforeWork[key]]),
        );
      } else {
        throw new Error(`UNKNOWN_CHECK:${field}`);
      }
    }
    return actual;
  }

  async function apply(step: Step): Promise<unknown> {
    const turn = turns.get(step.turn ?? "")!;
    switch (step.do) {
      case "start":
        send(step);
        return answer(step.turn!);
      case "send":
        send(step);
        return undefined;
      case "answer":
        return answer(step.turn!);
      case "holdSyncs":
        syncs.hold();
        return undefined;
      case "awaitSync":
        await syncs.reached(step.of!);
        // A step that does not wait for this sync runs before these return.
        for (let trip = 0; trip < 2; trip += 1) {
          await (
            await fetch(`${runtime.endpoint.baseUrl}/models`, {
              headers: { authorization: `Bearer ${runtime.endpoint.token}` },
            })
          ).text();
        }
        return undefined;
      case "finishSync":
        syncs.finish(step.of!);
        await tick();
        return undefined;
      case "failSync":
        syncs.fail(step.of!);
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
        await tick();
        return undefined;
      case "close":
        await runtime.close();
        return undefined;
      case "startCancel":
        tickets.set(
          step.as!,
          turnTable.startCancel(step.thread!, epochOf(step.thread!)),
        );
        return undefined;
      case "finishCancel": {
        // As the cancel command does: the result is the task's lifecycle only
        // when the turn lifecycle takes it.
        const ticket = tickets.get(step.as!)!;
        const taken = turnTable.finishCancel(
          ticket,
          epochOf(ticket.taskId),
          step.result!,
        );
        if (taken) written(ticket.taskId).push(step.result!);
        return { written: taken };
      }
      case "refuseAdmission":
        refusal = step.code!;
        return undefined;
      case "check":
        return check(step.expect!);
      default:
        throw new Error(`UNKNOWN_EVENT:${step.do}`);
    }
  }

  return {
    run: apply,
    violations: () => late?.violations ?? [],
    async close() {
      syncs.releaseAll();
      await runtime.close();
      for (const turn of turns.values()) {
        if (turn.page === "running") {
          await finishPage(turn, "outcome_unknown", "");
        }
      }
      await fs.rm(root, { recursive: true, force: true });
    },
  };
}

// The same table holds for an owner that answers at once, as today's does, and
// for one that answers late, as an owner in another process would.
const owners = [
  ["today's owner", null],
  ["late answers, seed 1", 1],
  ["late answers, seed 2", 2],
  ["late answers, seed 3", 3],
] as const;

describe.each(owners)("Route B turn cases with %s", (_name, seed) => {
  let harness: Awaited<ReturnType<typeof startHarness>>;

  beforeEach(async () => {
    harness = await startHarness(seed);
  });

  afterEach(async () => {
    const violations = [...harness.violations()];
    await harness.close();
    vi.restoreAllMocks();
    expect(violations).toEqual([]);
  });

  async function replay(events: readonly Step[]) {
    for (const [index, step] of events.entries()) {
      const actual = await harness.run(step);
      if (step.expect !== undefined) {
        expect(actual, `event ${index}: ${JSON.stringify(step)}`).toEqual(
          step.expect,
        );
      }
    }
  }

  it.each(cases)("$name", async ({ events }) => {
    await replay(events);
  });

  // One cell of the settle table, composed as the table's note says.
  function cellEvents(row: Row, cancel: string): readonly Step[] {
    const stream = settle.streams[row.stream]!;
    const { beforeEnd, afterEnd } = settle.cancels[cancel]!;
    return [
      { ...settle.start, tools: stream.tools },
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
          task: { t: row.task[cancel] },
          record: { a: row.record },
          acknowledged: row.checkpoint === "acknowledged" ? ["a"] : [],
        },
      },
    ];
  }

  describe.each(Object.keys(settle.cancels))(
    "settles with Cancel %s",
    (cancel) => {
      it.each(settle.rows)("page $page, stream $stream", async (row) => {
        await replay(cellEvents(row, cancel));
      });
    },
  );
});

describe("Route B turn table", () => {
  // KNOWN: the task takes the page's state while the provider downgrades the
  // same turn to unknown. The table must mark every row where they part.
  it("marks every row where the task reads idle and the provider does not", () => {
    for (const row of settle.rows) {
      const parted =
        row.task.none![0] === "idle" &&
        row.record === "kept" &&
        row.checkpoint === "not";
      expect(Boolean(row.known), `${row.page}/${row.stream}`).toBe(parted);
    }
  });

  it("has every page end against every stream", () => {
    const pageNames = Object.keys(pages).filter((name) => name !== "note");
    expect(
      settle.rows.map((row) => `${row.page}/${row.stream}`).sort(),
    ).toEqual(
      pageNames
        .flatMap((page) =>
          Object.keys(settle.streams).map((stream) => `${page}/${stream}`),
        )
        .sort(),
    );
  });

  it("defines every event word and expected field it uses", () => {
    const events = [
      ...cases.flatMap((entry) => entry.events),
      settle.start,
      ...Object.values(settle.streams).flatMap((stream) => [
        ...stream.events,
        ...stream.beforeHear,
      ]),
      ...Object.values(settle.cancels).flatMap((cancel) => [
        ...cancel.beforeEnd,
        ...cancel.afterEnd,
      ]),
    ];
    for (const event of events) {
      expect(Object.keys(table.words), event.do).toContain(event.do);
      const defined = event.do === "check" ? table.checks : table.answers;
      for (const field of Object.keys(event.expect ?? {})) {
        expect(Object.keys(defined), `${event.do}: ${field}`).toContain(field);
      }
    }
    for (const row of table.grant.rows) {
      for (const field of Object.keys(row.expect)) {
        expect(Object.keys(table.grant.answers), field).toContain(field);
      }
    }
  });
});
