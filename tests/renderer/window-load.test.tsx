import { Profiler, act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, expect, it, vi } from "vitest";
import { OperationsStore } from "../../apps/desktop/operations/store";
import { fakeOperationsLog } from "../support/operations-log";
import { Shell } from "../../apps/desktop/renderer/shell/shell";
import { Services } from "../../apps/desktop/renderer/shell/services";
import { WindowController } from "../../apps/desktop/renderer/window/controller";
import { activityGroups } from "../../apps/desktop/renderer/computer/activity/model";
import type { OperationEntry } from "../../apps/desktop/ipc/operations/row";
import { bootstrap, fixture, task } from "./fixture";
import { readySettings } from "./setup-fixture";

// A window with a long life behind it, and the engine read every 1.5 seconds.
// jsdom has no modal of its own.
HTMLDialogElement.prototype.showModal = function () {
  this.open = true;
};
HTMLDialogElement.prototype.close = function () {
  this.open = false;
};
vi.mock(
  "../../apps/desktop/renderer/computer/activity/model",
  async (original) => {
    const actual =
      await original<
        typeof import("../../apps/desktop/renderer/computer/activity/model")
      >();
    return { ...actual, activityGroups: vi.fn(actual.activityGroups) };
  },
);
(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;
const cleanups: (() => Promise<void>)[] = [];
afterEach(async () => {
  for (const cleanup of cleanups.splice(0)) await cleanup();
  document.body.replaceChildren();
  vi.useRealTimers();
});

const id = (n: number) =>
  `00000000-0000-4000-8000-${String(n).padStart(12, "0")}`;
const entry = (n: number, outcome: OperationEntry["outcome"] = "done") =>
  ({
    id: id(n),
    at: 1_700_000_000_000 + n,
    source: "ChatGPT",
    kind: "computer_workspace_read",
    target: { workspace: "Folder 1", relativePath: `file-${n}` },
    outcome,
    code: null,
    durationMs: 1,
  }) as OperationEntry;

async function window_(faked: ("setTimeout" | "clearTimeout")[] = []) {
  const f = fixture();
  const value = readySettings(true);
  value.setup.journey.dismissed = true;
  const [folder] = value.computer.workspaces;
  value.computer.workspaces = Array.from({ length: 32 }, (_, n) =>
    n === 0
      ? folder!
      : {
          ...folder!,
          workspaceId: id(900_000 + n),
          root: `/approved/folder-${n}`,
          label: `Folder ${n}`,
        },
  );
  vi.mocked(f.api.bootstrap).mockImplementation(async () => ({
    ...bootstrap(),
    configuration: { status: "ready" as const, settings: value },
    taskRevision: 1,
    // The most chats a window holds: its task list takes no more.
    tasks: Array.from({ length: 5 }, (_, n) => task(`task-${n}`)),
  }));
  const log = fakeOperationsLog();
  log.entries.push(...Array.from({ length: 20_000 }, (_, n) => entry(n)));
  // As the main process answers: the desktop's store over the log, and each
  // reply a copy of its own.
  const store = new OperationsStore(() => log.link);
  const operations = vi.fn(async (known?: string) =>
    structuredClone(await store.view(known ?? "", 60_000)),
  );
  vi.useFakeTimers({ toFake: ["setInterval", "clearInterval", ...faked] });
  const c = new WindowController({ ...f.api, operations });
  const subscribers = new Set<object>();
  const subscribe = c.subscribe;
  vi.spyOn(c, "subscribe").mockImplementation((listener) => {
    const held = {};
    const stop = subscribe(listener);
    subscribers.add(held);
    return () => {
      subscribers.delete(held);
      stop();
    };
  });
  await c.start();
  await act(async () => c.navigate({ area: "home" }));
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  const commits = vi.fn();
  await act(async () =>
    root.render(
      <Profiler id="window" onRender={commits}>
        <Services value={c}>
          <Shell />
        </Services>
      </Profiler>,
    ),
  );
  cleanups.push(async () => {
    await act(async () => root.unmount());
    c.dispose();
  });
  const tick = async () => {
    const reads = operations.mock.calls.length;
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1500);
    });
    expect(operations.mock.calls.length).toBe(reads + 1);
  };
  await tick();
  expect(c.getSnapshot().status).toBe("current");
  expect(c.getSnapshot().tasks.tasks).toHaveLength(5);
  expect(c.getSnapshot().activity).toHaveLength(20_000);
  commits.mockClear();
  vi.mocked(activityGroups).mockClear();
  return {
    subscribers,
    c,
    host,
    log,
    operations,
    tick,
    commits,
  };
}

it("renders nothing while nothing changes", async () => {
  const w = await window_();
  const before = w.c.getSnapshot();
  await w.tick();
  await w.tick();
  await w.tick();
  expect(w.c.getSnapshot()).toBe(before);
  expect(w.commits).not.toHaveBeenCalled();
  for (const reply of w.operations.mock.results.slice(-3))
    expect(await reply.value).not.toHaveProperty("entries");
}, 60_000);

it("renders once for a changed row and keeps the others", async () => {
  const w = await window_();
  const before = w.c.getSnapshot().activity;
  w.log.entries[19_999] = entry(19_999, "failed");
  await w.tick();
  expect(w.commits).toHaveBeenCalledTimes(1);
  const after = w.c.getSnapshot().activity;
  expect(after.filter((row, n) => row !== before[n])).toHaveLength(1);
  expect(activityGroups).toHaveBeenCalledTimes(1);
  // Only that row crossed, and where the others stand.
  expect(await w.operations.mock.results.at(-1)!.value).toMatchObject({
    delta: [[0, 19_999], { id: id(19_999) }],
  });
}, 60_000);

it("reads once at a time and shows the last state", async () => {
  const w = await window_();
  const answer = w.operations.getMockImplementation()!;
  let arrive!: () => void;
  const late = new Promise<void>((done) => (arrive = done));
  w.operations.mockImplementationOnce(async (known) => {
    const reply = await answer(known);
    await late;
    return reply;
  });
  // A busy command writes all along while one read takes its time.
  const reads = w.operations.mock.calls.length;
  for (let n = 0; n < 4; n++) {
    w.log.entries[n] = entry(n, "failed");
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1500);
    });
  }
  expect(w.operations.mock.calls.length).toBe(reads + 1);
  await act(async () => arrive());
  await w.tick();
  expect(
    w.c
      .getSnapshot()
      .activity.slice(0, 4)
      .map((row) => row.outcome),
  ).toEqual(["failed", "failed", "failed", "failed"]);
}, 60_000);

it("says once that the log cannot be read", async () => {
  const w = await window_();
  const answer = w.operations.getMockImplementation()!;
  w.operations.mockRejectedValue(new Error("no log"));
  await w.tick();
  await w.tick();
  await w.tick();
  expect(w.commits).toHaveBeenCalledTimes(1);
  w.operations.mockImplementation(answer);
  await w.tick();
  expect(w.commits).toHaveBeenCalledTimes(2);
  expect(w.c.getSnapshot().activityDiagnostics?.writeFailures).toBe(0);
}, 60_000);

it("goes through the log again only when the log changed", async () => {
  const w = await window_();
  await act(async () => w.c.toggleSidebar(false));
  await act(async () => w.c.toggleSidebar(true));
  expect(w.commits).toHaveBeenCalled();
  expect(activityGroups).not.toHaveBeenCalled();
  // The activity page shows the whole log, and keeps what it has grouped.
  await act(async () => w.c.navigate({ area: "activity" }));
  expect(activityGroups).toHaveBeenCalled();
  vi.mocked(activityGroups).mockClear();
  await act(async () => w.c.toggleSidebar(false));
  await act(async () => w.c.toggleSidebar(true));
  expect(activityGroups).not.toHaveBeenCalled();
}, 60_000);

/** How many listeners the window and its document hold beyond the ones before. */
function listening() {
  let held = 0;
  const seen = new Set<string>();
  const names = new Map<unknown, number>();
  const name = (value: unknown) => {
    if (!names.has(value)) names.set(value, names.size);
    return names.get(value)!;
  };
  for (const [place, target] of [window, document].entries()) {
    const add = target.addEventListener.bind(target);
    const remove = target.removeEventListener.bind(target);
    const key = (type: string, run: unknown, how: unknown) =>
      `${place} ${type} ${name(run)} ${typeof how === "boolean" ? how : Boolean((how as { capture?: boolean })?.capture)}`;
    vi.spyOn(target, "addEventListener").mockImplementation(
      (
        type: string,
        run: EventListenerOrEventListenerObject,
        how?: boolean | AddEventListenerOptions,
      ) => {
        if (!seen.has(key(type, run, how))) held++;
        seen.add(key(type, run, how));
        add(type, run, how);
      },
    );
    vi.spyOn(target, "removeEventListener").mockImplementation(
      (
        type: string,
        run: EventListenerOrEventListenerObject,
        how?: boolean | AddEventListenerOptions,
      ) => {
        if (seen.delete(key(type, run, how))) held--;
        remove(type, run, how);
      },
    );
  }
  return () => held;
}

it("holds no more after pages and sheets have come and gone", async () => {
  const w = await window_(["setTimeout", "clearTimeout"]);
  const listeners = listening();
  const go = (run: () => void) => act(async () => run());
  const round = async () => {
    await go(() => w.c.navigate({ area: "setup", setupStep: "connection" }));
    await go(() => w.c.navigate({ area: "settings", page: "general" }));
    await go(() => w.c.navigate({ area: "home" }));
    for (const sheet of [
      "unresolved-actions",
      "update-recovery",
      "connection-tests",
    ] as const) {
      await go(() => w.c.overlay(sheet));
      expect(w.host.querySelector("dialog")).not.toBeNull();
      await go(() => w.c.overlay("none"));
    }
    await w.tick();
  };
  const held = () => ({
    listeners: listeners(),
    subscribers: w.subscribers.size,
    timers: vi.getTimerCount(),
    elements: document.body.getElementsByTagName("*").length,
    intents: Object.keys(w.c.getSnapshot().intents).length,
    evidence: w.c.getSnapshot().evidence,
  });
  await round();
  const first = held();
  for (let n = 0; n < 5; n++) await round();
  expect(held()).toEqual(first);
}, 120_000);
