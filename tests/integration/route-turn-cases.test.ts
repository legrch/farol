// Replays tests/fixtures/route-turn-cases.json against the Route B composition
// the product starts: the provider with its private journal, the conversation
// runner and the task turn lifecycle. The page, the caller relay and context
// preparation are stand-ins, so this is no evidence about ChatGPT, a relay
// socket or a stored checkpoint.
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
  type RouteBToolRelay,
} from "../../apps/desktop/runtime/route";
import { createTurnLifecycle } from "../../apps/desktop/task/turns";
import table from "../fixtures/route-turn-cases.json" with { type: "json" };

type Step = Readonly<{
  do: string;
  turn?: string;
  thread?: string;
  tools?: boolean;
  text?: string;
  channel?: "status";
  call?: string;
  alter?: string;
  page?: string;
  ms?: number;
  code?: string;
  as?: string;
  result?: "cancelled" | "outcome_unknown";
  expect?: Readonly<Record<string, unknown>>;
}>;

type Row = Readonly<{
  page: string;
  stream: string;
  host: string;
  record: "kept" | "released";
  checkpoint: "acknowledged" | "not";
  task: Readonly<Record<string, readonly string[]>>;
  known?: string;
}>;

const cases = table.turns as unknown as readonly Readonly<{
  name: string;
  events: readonly Step[];
}>[];
const rows = table.settle.rows as unknown as readonly Row[];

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

const TOOL = {
  type: "function",
  name: "exec_command",
  description: "Run one command.",
  parameters: {
    type: "object",
    properties: { cmd: { type: "string", minLength: 1 } },
    required: ["cmd"],
    additionalProperties: false,
  },
  strict: true,
};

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

async function startHarness() {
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
    ReturnType<ReturnType<typeof createTurnLifecycle>["startCancel"]>
  >();
  const acknowledged: string[] = [];
  const toolRefusals: Record<string, string> = {};
  const grant: Record<string, Record<string, unknown>> = {};
  const releases: Promise<void>[] = [];
  const pageStarts = new Map<string, () => void>();
  const admissions = new Map<string, string>();
  let refusal: string | null = null;
  let toolOutput: (() => void) | null = null;

  const recordOf = async (turn: Turn) => {
    const key = canonicalJson(identity(turn.name, turn.thread));
    const name = `${createHash("sha256").update(key).digest("hex")}.json`;
    return fs.stat(path.join(root, "provider-turns", name)).then(
      () => "kept",
      () => "absent",
    );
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
      grant[turn.name] = {
        recordAtAdmission: admissions.get(turn.name),
        recordAtPage: await recordOf(turn),
        observer: Object.keys(observer),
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
  const lifecycle = createTurnLifecycle({
    surfaceFor: async (thread) => {
      if (refusal !== null) {
        const code = refusal;
        refusal = null;
        return { ok: false, code };
      }
      if (admitting) {
        admissions.set(admitting.name, await recordOf(admitting));
      }
      epochs.set(thread, (epochs.get(thread) ?? 0) + 1);
      return { ok: true, surface };
    },
    apply: (thread, value) => written(thread).push(value),
    epoch: (thread) => epochs.get(thread) ?? 0,
    endAdmission: () => undefined,
    inFlight: () => undefined,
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
  const runtime: RouteBRuntime = await startRouteBRuntime({
    stateRoot: root,
    surfaces: lifecycle.surfaces,
    relay,
    journal,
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

  async function start(step: Step) {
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
    // A repeat of a turn still known keeps that turn: only its answer is new.
    const replaces = !known || known.page === "not started";
    if (replaces) turns.set(turn.name, turn);
    const started = new Promise<"page">((resolve) => {
      pageStarts.set(turn.name, () => resolve("page"));
    });
    admitting = turn;
    const response = await post(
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
    if (response.status !== 200) return refusalOf(response);
    turn.server = lastServer;
    const round = heard(response);
    follow(turn, round);
    const first = await Promise.race([started, round]);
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

  async function finishPage(turn: Turn, page: string) {
    turn.page = "returned";
    const code: Record<string, string> = {
      outcome_unknown: "CHATGPT_TASK_TIMEOUT",
      failed_before_submit: "CHATGPT_SUBMIT_UNAVAILABLE",
    };
    if (page === "throws") turn.fail(new Error("PAGE_THREW"));
    else {
      turn.finish({
        state: page,
        code: code[page] ?? null,
        deltaCount: turn.sequence,
        observedCharacters: turn.text.length,
        outputText: turn.text,
      } as ChatGptReadonlyTaskResult);
    }
    await tick();
    await Promise.all(releases);
  }

  async function check(expected: Readonly<Record<string, unknown>>) {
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
      } else if (field === "grant") {
        actual[field] = Object.fromEntries(
          Object.keys(value as object).map((key) => [key, grant[key]]),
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
        return start(step);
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
        return finishPage(turn, step.page!);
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
        tickets.set(step.as!, lifecycle.startCancel(step.thread!));
        return undefined;
      case "finishCancel": {
        // As the cancel command does: the result is the task's lifecycle only
        // when the turn lifecycle takes it.
        const ticket = tickets.get(step.as!)!;
        const taken = lifecycle.finishCancel(ticket, step.result!);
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
    async close() {
      await runtime.close();
      for (const turn of turns.values()) {
        if (turn.page === "running") await finishPage(turn, "outcome_unknown");
      }
      await fs.rm(root, { recursive: true, force: true });
    },
  };
}

describe("Route B turn cases", () => {
  let harness: Awaited<ReturnType<typeof startHarness>>;

  beforeEach(async () => {
    harness = await startHarness();
  });

  afterEach(async () => {
    await harness.close();
    vi.restoreAllMocks();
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

  function settleEvents(row: Row, cancel: string): readonly Step[] {
    const turn = "a";
    const events: Step[] = [
      { do: "start", turn, thread: "t", tools: row.stream === "unanswered" },
    ];
    const delta: Step = { do: "text", turn, text: "Answer" };
    if (!["silent", "expiredSilent", "unanswered"].includes(row.stream)) {
      events.push(delta);
    }
    if (row.stream === "invalid") events.push({ do: "brokenText", turn });
    if (row.stream === "unanswered") {
      events.push({ do: "tool", turn, call: "c1" });
    }
    if (row.stream === "hostLost") events.push({ do: "hostLost", turn });
    if (row.stream.startsWith("expired")) {
      events.push({ do: "elapse", ms: 15 * 60 * 1_000 });
    }
    if (row.stream === "closed") events.push({ do: "close" });
    const startCancel: Step = { do: "startCancel", thread: "t", as: "k" };
    const finishCancel: Step = {
      do: "finishCancel",
      as: "k",
      result: cancel.startsWith("unproven") ? "outcome_unknown" : "cancelled",
    };
    const after = cancel.endsWith("Late");
    if (cancel !== "none" && cancel !== "afterTurn") events.push(startCancel);
    if (cancel !== "none" && cancel !== "afterTurn" && !after) {
      events.push(finishCancel);
    }
    events.push({ do: "return", turn, page: row.page });
    if (after) events.push(finishCancel);
    if (cancel === "afterTurn") events.push(startCancel, finishCancel);
    return events;
  }

  describe.each(table.settle.cancels)("settles with Cancel %s", (cancel) => {
    it.each(rows)("page $page, stream $stream", async (row) => {
      await replay(settleEvents(row, cancel));
      if (row.stream === "unanswered") {
        await replay([
          { do: "check", expect: { activeTurns: 1 } },
          {
            do: "continue",
            turn: "a",
            expect: { round: "open", toolOutput: "out-c1" },
          },
        ]);
      }
      await replay([
        { do: "hear", turn: "a", expect: { host: row.host } },
        {
          do: "check",
          expect: {
            activeTurns: 0,
            held: [],
            task: { t: row.task[cancel] },
            record: { a: row.record === "kept" ? "kept" : "absent" },
            acknowledged: row.checkpoint === "acknowledged" ? ["a"] : [],
          },
        },
      ]);
    });
  });

  // KNOWN: the task takes the page's state while the provider downgrades the
  // same turn to unknown. The table must mark every row where they part.
  it("marks every row where the task reads idle and the provider does not", () => {
    for (const row of rows) {
      const parted =
        row.task.none![0] === "idle" &&
        row.record === "kept" &&
        row.checkpoint === "not";
      expect(Boolean(row.known), `${row.page}/${row.stream}`).toBe(parted);
    }
  });
});
