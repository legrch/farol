// Two real engines, one after the other, over one state directory, and the
// desktop's owners that outlive the first: work is under way in the first when
// it ends, and nothing of it reaches the second. What an engine received is read
// from its own copy of its pipe, never from this side. The engine is the
// tests/fixtures/route-turn command: `farol serve` takes a state directory only
// with a native profile. No window, provider, tunnel or account; the pages are
// stand-ins, so this says nothing of what a real page does meanwhile. The steps
// of a restart run in their real order; the ones of an owner that is not here do
// nothing.
import { execFileSync } from "node:child_process";
import { randomUUID } from "node:crypto";
import {
  mkdirSync,
  mkdtempSync,
  readFileSync,
  realpathSync,
  rmSync,
  writeFileSync,
} from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { afterAll, afterEach, beforeAll, expect, it, vi } from "vitest";

import {
  spawnCore,
  type Client,
  type ClientEnd,
} from "../../apps/desktop/bridge/client.ts";
import { Decoder } from "../../apps/desktop/bridge/frame.ts";
import { TaskRegistryBridge } from "../../apps/desktop/bridge/registry.ts";
import { RouteTurnBridge } from "../../apps/desktop/bridge/route.ts";
import { SettingsDocuments } from "../../apps/desktop/bridge/settings.ts";
import type { Request } from "../../apps/desktop/bridge/wire.ts";
import type { EngineState } from "../../src/pkg/ipc/runtime.ts";
import {
  createReplacement,
  type Engine as Core,
} from "../../apps/desktop/core/replace.ts";
import { createCell } from "../../apps/desktop/host/cell.ts";
import { createSequence } from "../../apps/desktop/host/sequence.ts";
import { OperationsStore } from "../../apps/desktop/operations/store.ts";
import { createRouteTurns } from "../../apps/desktop/task/turns.ts";
import { admitted, started } from "../support/link.ts";

const UNKNOWN = "FAROL_TURN_STATE_UNKNOWN";
const completed = { state: "completed", code: null, matches: true } as const;

let directory: string;
let executable: string;
beforeAll(() => {
  directory = realpathSync(mkdtempSync(path.join(tmpdir(), "farol-restart-")));
  executable = path.join(directory, "route-turn");
  execFileSync(
    "go",
    ["build", "-o", executable, "./tests/fixtures/route-turn"],
    { cwd: process.cwd() },
  );
}, 300_000);
afterAll(() => rmSync(directory, { recursive: true, force: true }));

const clients: Client[] = [];
afterEach(async () => {
  // An engine a failed case left stalled is ended here too.
  await Promise.allSettled(clients.splice(0).map((client) => client.close()));
}, 30_000);

let launches = 0;
async function launch(
  state: string,
  faults = "",
  spawning: () => void = () => undefined,
) {
  const record = path.join(directory, `received-${++launches}`);
  process.env.ROUTE_TURN_RECEIVED = record;
  process.env.ROUTE_TURN_FAULTS = faults;
  let client: Client;
  try {
    client = await spawnCore(executable, "profile", "route-turn-cpu", 15_000, {
      profile: {
        beforeSpawn: () => {
          spawning();
          return {
            state: "qualified",
            binding: {
              profileId: "profile",
              root: directory,
              home: directory,
              device: "1",
              inode: "1",
            },
          };
        },
        close: () => ({ state: "closed" }),
      },
      ownerId: "owner",
      computerId: "computer",
      storeMode: "open",
      stateDirectory: state,
    });
  } finally {
    delete process.env.ROUTE_TURN_RECEIVED;
    delete process.env.ROUTE_TURN_FAULTS;
  }
  clients.push(client);
  return {
    client,
    // Every whole request this engine read, refused ones included.
    received: (): Request[] => {
      const requests: Request[] = [];
      new Decoder().push(readFileSync(record), (value) =>
        requests.push(value as Request),
      );
      return requests;
    },
  };
}
type Engine = Awaited<ReturnType<typeof launch>>;

// Each piece of work under way, by its method and what only it says.
const underWay: readonly (readonly [method: string, said: string])[] = [
  ["chat.route.begin", '"turn":"2"'],
  ["computer.settings.document.change", "2026-12-24T00:00:01.000Z"],
  ["operation.log.append", "workspace-under-way"],
  ["task.registry.edit", "Label under way"],
];
const times = (
  engine: Engine,
  [method, said]: readonly [method: string, said: string],
): number =>
  engine
    .received()
    .filter(
      (request) =>
        request.method === method &&
        JSON.stringify(request.params.body).includes(said),
    ).length;

const sidebar = (sidebarDefault: "rail" | "full"): string =>
  JSON.stringify({
    openAtLaunch: "home",
    sidebarDefault,
    activityDetail: "summary",
  });

// How long a wait for an engine may take on a loaded machine.
const engineReads = { timeout: 5_000 };

const recorded = (store: OperationsStore, workspace: string) =>
  store.record(
    { source: "Setup", kind: "hub.start", target: { workspace } },
    "done",
    null,
    1,
  );

/** The desktop with work under way in its first engine, held there by faults. */
async function working() {
  const root = path.join(directory, `case-${launches}`);
  const faults = path.join(root, "faults");
  mkdirSync(faults, { recursive: true });
  const state = path.join(root, "state");
  const first = await launch(state, faults);
  // The cell of the current engine, as main holds it.
  const cell = { engine: first };

  const turns = createRouteTurns({
    connect: (callbacks) => new RouteTurnBridge(cell.engine.client, callbacks),
    closeUnderWay: () => null,
    leftSummary: () => false,
    desktop: {
      stop: async () => "outcome_unknown",
      tasksChanged: () => undefined,
    },
  });
  const store = new OperationsStore(() => cell.engine.client);
  const settings = new SettingsDocuments(first.client, () => undefined);
  const tasks = new TaskRegistryBridge(first.client);
  expect((await tasks.open()).status).toBe("done");

  const owner = turns.owner();
  const ended = vi.fn();
  owner.watch(ended);
  // One turn's page runs, and the claim of another is being written.
  const running = await started(owner, "thread-running");
  const claiming = await admitted(owner, "thread-claiming");
  expect((await tasks.read()).status).toBe("done");
  const { pid } = (await first.client.request("core.status", {}))
    .data as unknown as { pid: string };
  // Before the claim is held, which Go answers by itself after 5 s.
  await refusedTheTasks(state);

  for (const held of [
    "hold",
    "computer.settings.document.change",
    "operation.log.append",
  ])
    writeFileSync(path.join(faults, held), "");
  const claim = owner.claim(claiming);
  // Its rejection is taken in unknown() below.
  claim.catch(() => undefined);
  const change = settings.change(
    "general",
    "2026-12-24T00:00:01.000Z",
    sidebar("rail"),
  );
  recorded(store, "workspace-under-way");
  await vi.waitFor(
    () => expect(times(first, underWay[2]!)).toBe(1),
    engineReads,
  );
  // Last: Go reads nothing more while a task change waits.
  const edit = tasks.edit(tasks.ref("thread-running")!, {
    label: "Label under way",
  });
  await vi.waitFor(
    () =>
      expect(underWay.map((work) => times(first, work))).toEqual([1, 1, 1, 1]),
    engineReads,
  );
  let answered = 0;
  const answer = () => void (answered += 1);
  for (const asked of [claim, change, edit]) void asked.then(answer, answer);

  const end = new Promise<ClientEnd>((resolve) => {
    first.client.onEnded(resolve);
  });
  const restart = follow(state, cell, turns);
  return {
    state,
    first,
    restart,
    pid: Number(pid),
    end,
    turns,
    store,
    settings,
    running,
    claiming,
    ended,
    // How much of the claim, the change and the edit the engine has answered:
    // none, or it was not lost with the engine.
    answered: () => answered,
    unknown: async () => {
      await expect(claim).rejects.toThrow(UNKNOWN);
      expect(await change).toEqual({ status: "unknown" });
      expect(await edit).toMatchObject({ status: "unknown", seen: null });
      await vi.waitFor(
        () =>
          expect(store.own().counters).toMatchObject({
            droppedEntries: 1,
            unrecordedUncertainEntries: 1,
          }),
        engineReads,
      );
    },
  };
}
type Desktop = Awaited<ReturnType<typeof working>>;

// An engine started while another holds the live tasks gets none of them.
async function refusedTheTasks(state: string): Promise<void> {
  const early = await launch(state);
  expect(await new TaskRegistryBridge(early.client).open()).toMatchObject({
    status: "unavailable",
    code: "TASK_STATE_UNAVAILABLE",
  });
  await early.client.closeAndObserve();
}

/** The restart as main composes it, over the owners this test has. */
function follow(
  state: string,
  cell: { engine: Engine },
  turns: ReturnType<typeof createRouteTurns>,
) {
  type TestCore = Core & Readonly<{ engine: Engine }>;
  const core = (engine: Engine): TestCore => ({
    engine,
    onLost: (listener) => engine.client.onLost(listener),
    onEnded: (listener) => engine.client.onEnded(listener),
    // How it ended is asked of `onEnded` here.
    discard: () => engine.client.close().catch(() => undefined),
  });
  const shown = createCell<EngineState>("running");
  // What the new engine is given, in place of what the first one had.
  const next: {
    settings?: SettingsDocuments;
    opened?: Awaited<ReturnType<TaskRegistryBridge["open"]>>;
  } = {};
  const work = { open: true };
  const none = async () => undefined;
  const replacement = createReplacement<TestCore>({
    conditions: {
      now: () => performance.now(),
      quitting: () => false,
      updating: () => false,
      leaseHeld: () => false,
    },
    sequence: createSequence(() => false),
    state: shown,
    restarts: createCell(0),
    changed: () => undefined,
    after: (ms, run) => void setTimeout(run, ms).unref(),
    steps: {
      withdraw: () => undefined,
      pending: () => work.open,
      forget: () => undefined,
      start: async (spawning) => core(await launch(state, "", spawning)),
      put: async ({ engine }) => {
        cell.engine = engine;
      },
      settings: async () => {
        next.settings = new SettingsDocuments(
          cell.engine.client,
          () => undefined,
        );
      },
      facts: async () => true,
      records: none,
      tasks: async () => {
        next.opened = await new TaskRegistryBridge(cell.engine.client).open();
      },
      context: async () => {
        await turns.replace();
        return true;
      },
      folders: async () => true,
      resume: () => undefined,
    },
  });
  replacement.follow(core(cell.engine));
  replacement.startupFinished();
  return { shown, next, work, cell };
}

/** One restart to its end, and the owners at work over the new engine. */
async function restarted(
  desktop: Desktop,
  terminal: ClientEnd["terminal"],
): Promise<Engine> {
  const { end, restart, store, turns } = desktop;
  const { cell, next, shown, work } = restart;
  const before = launches;
  // The exact old process was seen to end; nothing starts before.
  expect(await end).toEqual({ phase: "active", terminal });
  expect(shown.get()).toBe("restarting");
  // What waited in the window for the old engine ended with it.
  await desktop.unknown();
  // An event of the time without an engine waits for the next one.
  recorded(store, "workspace-between");
  expect(launches).toBe(before);
  work.open = false;
  await vi.waitFor(() => expect(shown.get()).toBe("restarted"), {
    timeout: 20_000,
  });
  // One start was enough.
  expect(launches).toBe(before + 1);
  const second = cell.engine;
  const { settings, opened } = next;
  if (!settings || opened?.status !== "done")
    throw new Error("RESTART_STEP_SKIPPED");
  // The turn that ran is unknown, and no change under way was made.
  expect(opened.value.tasks).toMatchObject([
    { taskId: "thread-running", lifecycle: "outcome_unknown" },
  ]);
  expect(opened.value.tasks[0]!.label).not.toBe("Label under way");

  // The owners go on over the new engine.
  const owner = turns.owner();
  expect(desktop.ended).toHaveBeenCalledWith(desktop.running, 1, UNKNOWN);
  // A thread stays held until its page of the first engine has ended here.
  for (const [thread, turn] of [
    ["thread-running", desktop.running],
    ["thread-claiming", desktop.claiming],
  ] as const) {
    expect(owner.held(thread)).toBe(true);
    await expect(owner.settle(turn, completed)).rejects.toThrow(UNKNOWN);
    expect(owner.held(thread)).toBe(false);
  }
  await started(owner, "thread-new");
  expect(turns.turn("thread-new")).toBeGreaterThan(1);
  expect(
    await settings.change(
      "general",
      "2026-12-24T00:00:03.000Z",
      sidebar("full"),
    ),
  ).toEqual({ status: "done" });
  await store.flush(5_000);
  return second;
}

function nothingTwice(first: Engine, second: Engine): void {
  const [before, after] = [first.received(), second.received()];
  const requests = new Set(before.map(({ id }) => id));
  expect(after.filter(({ id }) => requests.has(id))).toEqual([]);
  const operations = new Set(
    before.flatMap(({ params }) => params.operationId ?? []),
  );
  expect(operations.size).toBeGreaterThan(0);
  expect(
    after.filter(({ params }) => operations.has(params.operationId ?? "")),
  ).toEqual([]);
  // The bridges give every request new identities, so a request made again
  // would pass above: what was under way is looked for by what it says.
  expect(underWay.map((work) => times(second, work))).toEqual([0, 0, 0, 0]);
  // And the new engine read exactly what the steps and the new work asked.
  const methods = after
    .map(({ method }) => method)
    .filter((method) => method !== "chat.route.next");
  const logged = (method: string) => method.startsWith("operation.log.");
  expect(methods.filter((method) => !logged(method))).toEqual([
    "core.handshake",
    "task.registry.open",
    "chat.route.receive",
    "chat.route.admit",
    "chat.route.begin",
    "chat.route.start",
    "computer.settings.document.change",
  ]);
  // The log is sent on its own time.
  expect(methods.filter(logged)).toEqual([
    "operation.log.append",
    "operation.log.flush",
  ]);
  expect(times(second, ["operation.log.append", "workspace-between"])).toBe(1);
}

it("starts a second engine after the first was killed, and gives it nothing that was under way", async () => {
  const desktop = await working();
  expect(desktop.answered()).toBe(0);
  process.kill(desktop.pid, "SIGKILL");
  const second = await restarted(desktop, {
    exitCode: null,
    signal: "SIGKILL",
    forced: false,
  });
  nothingTwice(desktop.first, second);
}, 60_000);

it("ends an engine that stalls, and starts the second only then", async () => {
  const desktop = await working();
  expect(desktop.answered()).toBe(0);
  process.kill(desktop.pid, "SIGSTOP");
  // Written to a pipe nobody reads any more.
  const unread = desktop.settings.change(
    "general",
    "2026-12-24T00:00:02.000Z",
    sidebar("rail"),
  );
  // A stalled engine keeps what it holds, however silent it is.
  await refusedTheTasks(desktop.state);
  // An effect without its answer ends the engine; its deadline is short here.
  await expect(
    desktop.first.client.request(
      "computer.settings.document.publish",
      {},
      {
        operationId: randomUUID(),
        timeoutMs: 1_000,
        deadlineAtMillis: Date.now() + 1_000,
      },
    ),
  ).rejects.toMatchObject({ state: "unknown", code: "response_timeout" });
  const second = await restarted(desktop, {
    exitCode: null,
    signal: "SIGKILL",
    forced: true,
  });
  expect(await unread).toEqual({ status: "unknown" });
  nothingTwice(desktop.first, second);
  for (const engine of [desktop.first, second])
    expect(
      times(engine, [
        "computer.settings.document.change",
        "2026-12-24T00:00:02.000Z",
      ]),
    ).toBe(0);
}, 60_000);
