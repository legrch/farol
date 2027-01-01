import { describe, expect, it, vi } from "vitest";

vi.mock("electron", () => ({
  app: {},
  BrowserWindow: class {},
  dialog: {},
  session: {},
  shell: {},
  WebContentsView: class {},
}));

import { assembleTasks, type TaskAssemblyPorts } from "./assembly";
import { fakeRegistry } from "../../../../tests/support/tasks";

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
    desktopGoCore: () => ({ liveTasks: registry }),
    env: {},
    demoMode: false,
    expectedTasks: [],
    window: () => ({
      webContents: {
        send: (channel: string) => {
          sent.push(channel);
        },
      },
    }),
    desktopAdmission: read("desktopAdmission", {
      closed: () => false,
      engineDown: () => false,
    }),
    taskSurfaceFailures: read("taskSurfaceFailures", new Map()),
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
  });

  it("publishes what the Go registry answered through one surface, built once", async () => {
    const { ports, later, sent } = fixture();
    const tasks = assembleTasks(ports);
    await tasks.initializeLiveTaskState();
    await expect(tasks.taskOwner.admit()).resolves.toMatchObject({
      status: "done",
    });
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
    await expect(tasks.taskOwner.admit()).resolves.toEqual({
      status: "unavailable",
      code: "TASK_STATE_UNAVAILABLE",
    });
    expect(tasks.taskOwner.state).toBeNull();
    expect(tasks.taskOwner.writable()).toBe(false);
  });
});
