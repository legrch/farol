import { describe, expect, it, vi } from "vitest";

vi.mock("electron", () => ({
  app: {},
  BrowserWindow: class {},
  dialog: {},
  session: {},
  shell: {},
  WebContentsView: class {},
}));

// A promotion that holds the lease: every acquisition is refused.
const admission = vi.hoisted(() => ({
  acquire: vi.fn(async () => null),
  build: vi.fn(),
}));
vi.mock("../host/lease", () => ({
  admissionLease: (...args: unknown[]) => {
    admission.build(...args);
    return { acquireForAdmission: admission.acquire };
  },
}));

// The turns' end, held by a test; otherwise the real tracker.
const turnsEnded = vi.hoisted(() => ({
  close: null as null | (() => Promise<import("./remote").WritersEnded>),
}));
vi.mock("./turns", async (original) => {
  const real = await original<typeof import("./turns")>();
  return {
    ...real,
    createRouteTurns: (...args: Parameters<typeof real.createRouteTurns>) => {
      const turns = real.createRouteTurns(...args);
      return {
        ...turns,
        close: () => turnsEnded.close?.() ?? turns.close(),
      };
    },
  };
});

import { agentCells, taskCells } from "../host/state";
import { assembleTasks, type TaskAssemblyPorts } from "./assembly";
import { fakeRegistry } from "../../../tests/support/tasks";

// The assembly over fake owners: nothing is read while it is built, its owners
// are built once on first use and an owner main declares later is read then.

function fixture(registry = fakeRegistry({ closed: true })) {
  const later: string[] = [];
  const sent: unknown[] = [];
  const read =
    <T>(name: string, value: T) =>
    () => {
      later.push(name);
      return value;
    };
  const unused = () => {
    throw new Error("UNEXPECTED_PORT");
  };
  const ports = {
    taskState: taskCells(),
    agent: agentCells(),
    desktopGoCore: () => ({ liveTasks: registry }),
    userData: read("userData", "/farol/user-data"),
    env: {},
    statePaths: unused,
    demoMode: false,
    expectedTasks: [],
    runtimeTasks: () => undefined,
    buildIdentity: { buildId: "build", version: "1.0.0" },
    window: () => ({
      webContents: {
        send: (channel: string) => {
          sent.push(channel);
        },
      },
    }),
    desktopAdmission: read("desktopAdmission", { closed: () => false }),
    taskSurfaceFailures: read("taskSurfaceFailures", new Map()),
    authorityTransitions: unused,
    operationsStore: unused,
  } as unknown as TaskAssemblyPorts;
  return { ports, later, sent };
}

describe("task assembly", () => {
  it("builds without reading anything main declares later", () => {
    const { ports, later } = fixture();
    const tasks = assembleTasks(ports);
    expect(later).toEqual([]);
    expect(tasks.liveTaskRoutes.size).toBe(0);
    expect(tasks.contextHost.routeB.get()).toBeNull();
    expect(tasks.contextBinding("task").hostThreadId).toBe("task");
  });

  it("publishes what the Go registry answered through one surface, built once", async () => {
    const { ports, later, sent } = fixture();
    const tasks = assembleTasks(ports);
    await tasks.initializeLiveTaskState();
    await expect(
      tasks.taskOwner.admit({ origin: "owner" }),
    ).resolves.toMatchObject({ status: "done" });
    expect(tasks.taskOwner.state?.tasks).toHaveLength(1);
    expect(later.filter((name) => name === "taskSurfaceFailures")).toHaveLength(
      1,
    );
    expect(later.filter((name) => name === "desktopAdmission")).toHaveLength(1);
    expect(sent).toHaveLength(2);
  });

  it("holds no task while there is no Go core", async () => {
    const { ports } = fixture();
    const tasks = assembleTasks({ ...ports, desktopGoCore: () => null });
    await tasks.initializeLiveTaskState();
    await expect(tasks.taskOwner.admit({ origin: "owner" })).resolves.toEqual({
      status: "unavailable",
      code: "TASK_STATE_UNAVAILABLE",
    });
    expect(tasks.taskOwner.state).toBeNull();
    expect(tasks.taskOwner.writable()).toBe(false);
  });

  // Go takes the same lease for its own admissions.
  it("puts the journals under one admission lease", async () => {
    const { ports } = fixture();
    admission.build.mockClear();
    admission.acquire.mockClear();
    const tasks = assembleTasks(ports);
    expect(admission.build.mock.calls).toEqual([[ports.userData, "build"]]);
    expect(admission.acquire).not.toHaveBeenCalled();

    const work = vi.fn(async () => undefined);
    await expect(
      tasks.promotionFence.withPromotionLease(work),
    ).resolves.toEqual({ ok: false });
    expect(admission.acquire).toHaveBeenCalledOnce();
    expect(work).not.toHaveBeenCalled();
  });

  it("stops the turns' admission for Quit and closes the saves behind their end", async () => {
    let end!: () => void;
    const ended = new Promise<import("./remote").WritersEnded>((resolve) => {
      end = () => resolve({ tasks: new Set(), unconfirmed: false });
    });
    const close = vi.fn(() => ended);
    turnsEnded.close = close;
    const tasks = assembleTasks(fixture().ports);
    tasks.stopTaskAdmission();
    expect(close).toHaveBeenCalledOnce();
    const closed = vi.fn();
    const closing = tasks.closeLiveTaskSaves(Date.now() + 5_000).then(closed);
    await new Promise((resolve) => setImmediate(resolve));
    expect(closed).not.toHaveBeenCalled();
    end();
    await closing;
    expect(closed).toHaveBeenCalledOnce();
    turnsEnded.close = null;
  });
});
