// Two real engines, one after the other, over one state directory, and the
// desktop's owners that outlive the first: work is under way in the first when
// it ends, and nothing of it reaches the second. What an engine received is read
// from its own copy of its pipe, never from this side. The engine is the
// tests/fixtures/route-turn command: `farol serve` takes a state directory only
// with a native profile. No window, provider, tunnel or account; the pages are
// stand-ins, so this says nothing of what a real page does meanwhile.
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
async function launch(state: string, faults = "") {
  const record = path.join(directory, `received-${++launches}`);
  process.env.ROUTE_TURN_RECEIVED = record;
  process.env.ROUTE_TURN_FAULTS = faults;
  let client: Client;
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
  return {
    state,
    first,
    cell,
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

/**
 * The steps of one restart, by hand and in their order. The wiring takes its
 * place, and with it the steps named here that have no owner in this test.
 */
async function restarted(
  desktop: Desktop,
  terminal: ClientEnd["terminal"],
): Promise<Engine> {
  const { cell, end, state, store, turns } = desktop;
  // 1, 2: admission, the browser table and hidden routes are main's.
  // 3. The exact old process was seen to end; nothing starts before.
  expect(await end).toEqual({ phase: "active", terminal });
  // 4. What waited in the window for the old engine ended with it.
  await desktop.unknown();
  // An event of the time without an engine waits for the next one.
  recorded(store, "workspace-between");
  // 5: the summary fence and the connector view are main's.
  // 6, 7. The new engine, and the cell every late reader asks.
  const second = await launch(state);
  cell.engine = second;
  // 8: the notice of an interrupted command is asked of `farol serve`.
  // 9. PLACE: the settings link moves to the new engine's documents.
  const settings = new SettingsDocuments(second.client, () => undefined);
  // 10. PLACE: the ledger, the prepared task and the saved conversation reopen.
  // 11. PLACE: the task owner reopens over the new engine's registry; the
  // context controller comes next, before the turns.
  const tasks = new TaskRegistryBridge(second.client);
  const opened = await tasks.open();
  if (opened.status !== "done") throw new Error(opened.code);
  // The turn that ran is unknown, and no change under way was made.
  expect(opened.value.tasks).toMatchObject([
    { taskId: "thread-running", lifecycle: "outcome_unknown" },
  ]);
  expect(opened.value.tasks[0]!.label).not.toBe("Label under way");
  turns.replace();
  // 12, 13: admission, the connector and Activity are main's.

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
