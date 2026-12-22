import { describe, expect, it, vi } from "vitest";

vi.mock("electron", () => ({
  app: {},
  BrowserWindow: class {},
  dialog: {},
  session: {},
  shell: {},
  WebContentsView: class {},
}));

import { agentCells, taskCells } from "../host/state";
import { assembleTasks, type TaskAssemblyPorts } from "./assembly";

// The assembly over fake owners: nothing is read while it is built, its owners
// are built once on first use and an owner main declares later is read then.

function fixture() {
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

  it("publishes a rollback of its registry through one surface, built once", () => {
    const { ports, later, sent } = fixture();
    const tasks = assembleTasks(ports);
    const before = tasks.liveTaskRegistry.snapshot();
    tasks.liveTaskRegistry.rollback(before, before);
    tasks.liveTaskRegistry.rollback(before, before);
    expect(later.filter((name) => name === "taskSurfaceFailures")).toHaveLength(
      1,
    );
    expect(later.filter((name) => name === "desktopAdmission")).toHaveLength(1);
    expect(sent).toHaveLength(2);
  });
});
