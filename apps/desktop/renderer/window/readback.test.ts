import { published } from "../../../../tests/fixtures/steps";
import { describe, expect, it, vi } from "vitest";
import { ConfigurationRequestOrder } from "./order";
import type { ActivityEntry } from "../computer/activity/entry";
import type { WindowSnapshot } from "../contract/snapshot";
import {
  bootstrap,
  deferred,
  settings,
  task as fixtureTask,
} from "../../../../tests/renderer/fixture";
import { createReadback } from "./readback";
import { initial } from "./snapshot";

// Parsed adapter fixtures with a fake bridge; no native host or live provider.
const buildId = "3".repeat(64);
const task = (taskId?: string) =>
  fixtureTask(taskId) as unknown as WindowSnapshot["tasks"]["tasks"][number];
const reply = (overrides: Record<string, unknown> = {}) => ({
  ...bootstrap(),
  ...overrides,
});
const ready = (revision: number) => published(settings(revision));
const entry = (taskId: string, ordinal = 1): ActivityEntry => ({
  id: `${taskId}:${ordinal}`,
  taskId,
  turnId: taskId,
  generation: 0,
  label: "Task",
  kind: "phase",
  at: 1,
  phase: null,
  operation: null,
  code: null,
});

function harness(start: Partial<WindowSnapshot> = {}) {
  const world = {
    state: {
      ...initial,
      status: "current",
      runtime: "ready",
      buildId,
      configuration: published(settings()),
      ...start,
    } as WindowSnapshot,
    route: 0,
    stale: 0,
    disposed: false,
    staled: 0,
    invalidated: 0,
    reconciled: 0,
    contexts: [] as unknown[],
    reads: [] as unknown[],
    patches: [] as Partial<WindowSnapshot>[],
    bootstraps: [] as ReturnType<typeof deferred<unknown>>[],
    answers: [] as unknown[],
  };
  const order = new ConfigurationRequestOrder();
  const readback = createReadback({
    api: {
      bootstrap: vi.fn(() => {
        if (world.answers.length > 0)
          return Promise.resolve(world.answers.shift());
        const held = deferred<unknown>();
        world.bootstraps.push(held);
        return held.promise;
      }),
    },
    snapshot: () => world.state,
    patch: (value) => {
      world.patches.push(value);
      world.state = { ...world.state, ...value };
    },
    counters: {
      order,
      browserRoute: () => world.route,
      stale: () => world.stale,
    },
    disposed: () => world.disposed,
    effects: {
      stale: () => {
        world.staled++;
        world.stale++;
      },
      invalidateHistory: () => {
        world.invalidated++;
      },
      adoptHistoryContext: (context) => {
        world.contexts.push(context);
      },
      reconcileSignIn: () => {
        world.reconciled++;
      },
      connection: {
        begin: () => {
          const read = { clockEpoch: 0 } as never;
          world.reads.push(read);
          return read;
        },
        adopt: () => {},
      },
    },
  });
  return { world, readback, order };
}

describe("ordering of readbacks", () => {
  it("drops an older reply that arrives after a newer one", async () => {
    const { world, readback } = harness();
    const older = readback.refresh();
    const newer = readback.refresh();
    world.bootstraps[1]!.resolve(
      reply({ configuration: ready(5), taskRevision: 2, tasks: [task()] }),
    );
    const adopted = await newer;
    expect(adopted.status).toBe("adopted");
    const settled = world.state.configuration;
    world.bootstraps[0]!.resolve(
      reply({ configuration: ready(9), taskRevision: 8, tasks: [] }),
    );
    expect(await older).toEqual({
      status: "unqualified",
      reason: "superseded",
    });
    // The late reply changed nothing: no configuration, tasks or status.
    expect(world.state.configuration).toBe(settled);
    expect(world.state.tasks.revision).toBe(2);
    expect(world.patches.some((p) => p.status === "incompatible")).toBe(false);
  });

  it("does not adopt an older configuration or task revision", async () => {
    const { world, readback, order } = harness({
      configuration: ready(5),
      tasks: { revision: 4, tasks: [] },
    });
    const old = order.begin();
    const newest = order.begin();
    readback.adoptConfiguration(ready(9), old);
    expect(world.state.configuration).toMatchObject({
      settings: { revision: 5 },
    });
    readback.adoptConfiguration(ready(3), newest);
    expect(world.state.configuration).toMatchObject({
      settings: { revision: 5 },
    });
    expect(readback.adoptTasks({ revision: 3, tasks: [task()] })).toBe(true);
    expect(world.state.tasks.revision).toBe(4);
    readback.adoptConfiguration(ready(6), newest);
    expect(world.state.configuration).toMatchObject({
      settings: { revision: 6 },
    });
  });

  it("strips task settings and drops a delivery that no pending edit owns", () => {
    const { world, readback, order } = harness({
      workspaceEditDelivery: "op-1" as never,
    });
    const current = order.begin();
    const withTasks = settings(2) as ReturnType<typeof settings> & {
      tasks?: unknown;
    };
    withTasks.tasks = { enabled: true };
    readback.adoptConfiguration(published(withTasks) as never, current);
    const adopted = world.state.configuration;
    expect(adopted?.status === "ready" && "tasks" in adopted.settings).toBe(
      false,
    );
    expect(world.state.workspaceEditDelivery).toBeNull();
    expect(world.state.evidence).toBeNull();
  });

  it("treats a contradictory task revision as stale once initialized", () => {
    const { world, readback } = harness({
      tasks: { revision: 2, tasks: [task("a")] },
    });
    expect(readback.tasksInitialized()).toBe(false);
    // Same revision, other bytes, first sight: adopted and initialized.
    expect(readback.adoptTasks({ revision: 2, tasks: [task("b")] })).toBe(true);
    expect(readback.tasksInitialized()).toBe(true);
    expect(world.staled).toBe(0);
    expect(readback.adoptTasks({ revision: 2, tasks: [task("c")] })).toBe(
      false,
    );
    expect(world.staled).toBe(1);
    expect(world.state.tasks.tasks[0]!.taskId).toBe("b");
  });
});

describe("refresh", () => {
  it.each([
    ["a malformed reply", { bogus: true }, "malformed", "incompatible"],
    [
      "another build",
      reply({ build: { ...bootstrap().build, buildId: "9".repeat(64) } }),
      "incompatible",
      "incompatible",
    ],
  ] as const)("refuses %s", async (_name, answer, reason, status) => {
    const { world, readback } = harness();
    world.answers.push(answer);
    expect(await readback.refresh()).toEqual({
      status: "unqualified",
      reason,
    });
    expect(world.state.status).toBe(status);
    expect(world.invalidated).toBe(1);
    expect(world.reconciled).toBe(0);
  });

  it("marks the window stale when the bridge rejects", async () => {
    const { world, readback } = harness();
    const pending = readback.refresh();
    world.bootstraps[0]!.reject(new Error("reply lost"));
    expect(await pending).toEqual({
      status: "unqualified",
      reason: "transport-unknown",
    });
    expect(world.staled).toBe(1);
  });

  it("does not touch a disposed window", async () => {
    const { world, readback } = harness();
    const pending = readback.refresh();
    world.disposed = true;
    world.bootstraps[0]!.resolve(reply({ configuration: ready(7) }));
    expect(await pending).toEqual({
      status: "unqualified",
      reason: "disposed",
    });
    expect(world.patches).toEqual([]);
    expect(await readback.refresh()).toEqual({
      status: "unqualified",
      reason: "disposed",
    });
  });

  it("does not adopt a stale revision as a current readback", async () => {
    const { world, readback } = harness({ configuration: ready(5) });
    world.answers.push(reply({ configuration: ready(2) }));
    const result = await readback.refresh();
    // The snapshot object stayed: nothing was adopted.
    expect(result).toEqual({ status: "unqualified", reason: "not-adopted" });
    expect(world.state.configuration).toMatchObject({
      settings: { revision: 5 },
    });
  });

  it("goes stale when a stale event fenced the read", async () => {
    const { world, readback } = harness();
    const pending = readback.refresh();
    world.stale++;
    world.bootstraps[0]!.resolve(reply({ configuration: ready(3) }));
    expect((await pending).status).toBe("unqualified");
    expect(world.state.status).toBe("stale");
  });
});

describe("buffering before the first read", () => {
  it("keeps the newest task state and adopts it once", () => {
    const { world, readback } = harness({ tasks: { revision: 0, tasks: [] } });
    expect(readback.adoptBufferedTasks()).toBe(true);
    expect(world.patches).toEqual([]);
    readback.bufferTasks({ revision: 3, tasks: [task("new")] });
    readback.bufferTasks({ revision: 2, tasks: [task("old")] });
    expect(readback.adoptBufferedTasks()).toBe(true);
    expect(world.state.tasks.tasks[0]!.taskId).toBe("new");
    // Equal revisions replace: the last arrival of the newest revision wins.
    readback.bufferTasks({ revision: 3, tasks: [task("same")] });
    expect(readback.adoptBufferedTasks()).toBe(false);
    expect(world.staled).toBe(1);
  });

  it("replays buffered events once, for known turns only", () => {
    const { readback } = harness();
    expect(readback.bufferEvent(entry("a"))).toBe(true);
    expect(readback.bufferEvent(entry("gone", 2))).toBe(true);
    const known = new Set(["a:a"]);
    expect(readback.bufferedEvents(known).map((e) => e.taskId)).toEqual(["a"]);
    readback.discardBuffered();
    expect(readback.bufferedEvents(known)).toEqual([]);
  });

  it("refuses an event past the buffer limit and drops buffered tasks on discard", () => {
    const { world, readback } = harness();
    for (let i = 0; i < 256; i++)
      expect(readback.bufferEvent(entry("a", i))).toBe(true);
    expect(readback.bufferEvent(entry("a", 256))).toBe(false);
    readback.bufferTasks({ revision: 4, tasks: [task("late")] });
    readback.discardBuffered();
    expect(readback.adoptBufferedTasks()).toBe(true);
    expect(world.state.tasks.revision).toBe(0);
    expect(readback.bufferedEvents(new Set(["a:a"]))).toEqual([]);
  });
});

it("keeps what main adds to an equal publication current and rejects a crossed build", async () => {
  const { world, readback } = harness();
  const saved = settings(3);
  const configuration = {
    ...published(saved),
    sequence: "1000011",
    earlierClient: "closing",
    engineGeneration: 1,
    assessment: {
      buildId,
      runtimeCurrent: false,
      confirmed: false,
      connectorUncertain: true,
      taskReady: true,
      recovery: {
        generation: String(saved.connectors.secureMcp.generation),
        revision: String(saved.revision),
        tunnelId: "demo",
      },
      holds: {
        ordinary: true,
        recovering: false,
        checking: true,
        chat: false,
      },
      folders: saved.computer.workspaces.map(({ workspaceId }) => ({
        workspaceId,
        checked: false,
        readCandidate: false,
      })),
    },
  };
  world.answers.push(
    reply({ configuration }),
    reply({
      settled: true,
      configuration: { ...configuration, earlierClient: "closed" },
    }),
    reply({
      configuration: {
        ...configuration,
        sequence: "1000012",
        assessment: { ...configuration.assessment, buildId: "c".repeat(64) },
      },
    }),
  );
  expect(await readback.refresh()).toMatchObject({ status: "adopted" });
  expect(world.state.configuration).toMatchObject({ earlierClient: "closing" });
  expect(await readback.refresh(true)).toMatchObject({
    status: "adopted",
    settled: true,
  });
  const before = world.state.configuration;
  expect(before).toMatchObject({
    earlierClient: "closed",
    assessment: configuration.assessment,
  });
  expect(await readback.refresh()).toMatchObject({
    status: "unqualified",
    reason: "incompatible",
  });
  expect(world.state.configuration).toEqual(before);
  const { recovery, ...settled } = configuration.assessment;
  expect(before).toMatchObject({ assessment: { recovery } });
  world.answers.push(
    reply({
      configuration: {
        ...configuration,
        sequence: "1000012",
        assessment: settled,
      },
    }),
    reply({ configuration }),
  );
  expect(await readback.refresh()).toMatchObject({ status: "adopted" });
  await readback.refresh();
  expect(world.state.configuration).toMatchObject({
    sequence: "1000012",
    assessment: settled,
  });
  expect(
    world.state.configuration?.status === "ready" &&
      world.state.configuration.assessment?.recovery,
  ).toBeUndefined();
  // Settings that the engine did not assess allow nothing new.
  const shown = world.state.configuration;
  expect(world.state.status).toBe("current");
  world.answers.push(
    reply({ configuration: { status: "ready", settings: saved } }),
  );
  await readback.refresh();
  expect(world.state.status).toBe("stale");
  expect(world.state.configuration).toBe(shown);
});
