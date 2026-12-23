import { describe, expect, it } from "vitest";
import { demoPage } from "./demo";
import { taskSurfaces, type TaskSurfacePorts } from "./surface";

// The demo task views over controlled native objects: what they may load and
// when they are created. No Electron behaviour is established here.

type Listener = (event: { preventDefault(): void }) => void;

function fixture(state: Partial<TaskSurfacePorts["state"]> = {}) {
  const log: string[] = [];
  let cancels!: (url: string) => boolean;
  let navigate!: Listener;
  const window = {
    isDestroyed: () => false,
    webContents: {
      send: (_channel: string, value: { taskId: string; state: string }) =>
        void log.push(`status:${value.taskId}:${value.state}`),
    },
  };
  class View {
    webContents = {
      isDestroyed: () => false,
      once: () => undefined,
      setWindowOpenHandler: () => undefined,
      on: (name: string, listener: Listener) => {
        if (name === "will-navigate") navigate = listener;
      },
      loadURL: async (url: string) => void log.push(url),
    };
    setVisible() {}
  }
  const owner = {
    window,
    runtimeState: "ready",
    quitInProgress: false,
    installedUpdateAdmission: false,
    ...state,
  };
  const surfaces = taskSurfaces({
    state: owner,
    WebContentsView: View,
    taskViews: new Map(),
    taskViewKinds: new Map(),
    taskSurfaceFailures: new Map([["task-a", "TASK_SURFACE_FAILED"]]),
    expectedTasks: [{ taskId: "task-a", label: "Task <A>" }],
    runtimePartition: "persist:runtime",
    session: {
      fromPartition: () => ({
        setPermissionRequestHandler: () => undefined,
        setPermissionCheckHandler: () => undefined,
        webRequest: {
          onBeforeRequest: (
            handler: (
              details: { url: string },
              callback: (answer: { cancel: boolean }) => void,
            ) => void,
          ) => {
            cancels = (url) => {
              let cancel = false;
              handler({ url }, (answer) => (cancel = answer.cancel));
              return cancel;
            };
          },
        },
      }),
    },
    handleShortcut: () => false,
    applyLayout: () => void log.push("layout"),
  } as unknown as TaskSurfacePorts);
  return {
    log,
    surfaces,
    cancels: (url: string) => cancels(url),
    navigate: () => {
      let prevented = false;
      navigate({ preventDefault: () => (prevented = true) });
      return prevented;
    },
  };
}

describe("demo task views", () => {
  it("loads one static page per expected task, then lays them out", async () => {
    const f = fixture();
    await f.surfaces.createTaskViews();
    expect(f.log).toEqual([
      demoPage("Task <A>"),
      "status:task-a:ready",
      "layout",
    ]);
  });

  it("lets the partition reach nothing and the page navigate nowhere", async () => {
    const f = fixture();
    await f.surfaces.createTaskViews();
    expect(f.cancels("http://127.0.0.1:4242/task/task-a")).toBe(true);
    expect(f.cancels("https://example.invalid/")).toBe(true);
    expect(f.cancels("file:///etc/hosts")).toBe(true);
    expect(f.cancels(demoPage("Task <A>"))).toBe(false);
    expect(f.navigate()).toBe(true);
  });

  it.each([
    { runtimeState: "starting" },
    { quitInProgress: true },
    { installedUpdateAdmission: true },
    { window: null },
  ] as const)("creates nothing with %o", async (state) => {
    const f = fixture(state);
    await f.surfaces.createTaskViews();
    expect(f.log).toEqual([]);
  });
});
