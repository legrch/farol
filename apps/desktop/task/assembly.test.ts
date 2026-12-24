import { describe, expect, it, vi } from "vitest";

vi.mock("electron", () => ({
  app: {},
  BrowserWindow: class {},
  dialog: {},
  session: {},
  shell: {},
  WebContentsView: class {},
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

import { createDesktopFacts, measureFacts } from "../host/facts";
import { agentCells } from "../host/state";
import type { ProductTaskAgent } from "../../../src/modules/chat/contract/product-task";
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
    agent: agentCells(),
    desktopGoCore: () => ({ liveTasks: registry }),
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
    desktopAdmission: read("desktopAdmission", {
      closed: () => false,
      engineDown: () => false,
    }),
    taskSurfaceFailures: read("taskSurfaceFailures", new Map()),
    agentChanged: () => undefined,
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

  it.each<[string, (agent: ProductTaskAgent) => ProductTaskAgent | null]>([
    [
      "acknowledged",
      (agent) => ({
        ...agent,
        phase: "completed",
        parentDelivery: "acknowledged",
        resultAvailable: true,
      }),
    ],
    ["cancelled", (agent) => ({ ...agent, phase: "cancelled" })],
    ["unknown", (agent) => ({ ...agent, phase: "outcome_unknown" })],
    ["removed", () => null],
  ])("tells Go of an Agent up to its end, which is %s", async (_, at) => {
    const { ports } = fixture();
    const pushed: boolean[] = [];
    const facts = createDesktopFacts({
      link: () => link,
      measure: () =>
        measureFacts({
          core: { independentSession: false },
          home: "/fixture/home",
          admission: () => ({
            quitInProgress: false,
            installedUpdateAdmission: false,
            configurationRequests: 0,
          }),
          agent: () => tasks.codexAgentOperationActive(),
          fence: () => null,
          app: () => ({
            executable: "/fixture/app",
            directory: "/fixture/resources",
            image: undefined,
            temp: "/fixture/tmp",
            fixture: undefined,
            runtime: null,
          }),
        }),
    });
    const link = {
      push: async ({ agent }: { agent: boolean }) => {
        pushed.push(agent);
        return "applied" as const;
      },
      enter: vi.fn(),
      leave: vi.fn(),
    };
    const tasks = assembleTasks({
      ...ports,
      agentChanged: () => void facts.changed(),
    });
    await tasks.initializeLiveTaskState();
    await facts.changed();
    const admitted = await tasks.taskOwner.admit({ origin: "owner" });
    if (admitted.status !== "done") throw new Error(admitted.status);
    const { taskId, turnId } = admitted.value;
    const ref = { taskId, turnId };
    const running: ProductTaskAgent = {
      phase: "running",
      workspaceId: "workspace",
      parentDelivery: "not_applicable",
      workspaceEnforcement: "not_applicable",
      resultAvailable: false,
    };
    await tasks.taskOwner.observe(ref, { agentStart: running });
    await facts.changed();
    expect(pushed.at(-1)).toBe(true);
    await tasks.taskOwner.observe(ref, {
      agent: {
        ...running,
        phase: "completed",
        parentDelivery: "pending",
        resultAvailable: true,
      },
    });
    await facts.changed();
    expect(pushed.at(-1)).toBe(true);
    const before = pushed.length;
    // The end is written and nobody says anything else of it.
    const ended = await tasks.taskOwner.observe(ref, { agent: at(running) });
    expect(ended.status).toBe("done");
    await vi.waitFor(() => expect(pushed.at(-1)).toBe(false));
    // Only the change was sent, and an equal snapshot is not.
    expect(pushed).toHaveLength(before + 1);
    await facts.changed();
    expect(pushed).toHaveLength(before + 1);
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

  it("asks nothing of the turns for Route B while the engine is not there", async () => {
    const { ports } = fixture();
    const receive = vi.fn(async () => ({
      status: "refused" as const,
      code: "FAROL_PROVIDER_BUSY",
    }));
    const liveTasks = fakeRegistry({ closed: true });
    let down = true;
    const tasks = assembleTasks({
      ...ports,
      desktopGoCore: () => ({
        liveTasks,
        connectRouteTurns: () => ({ poll: async () => undefined, receive }),
      }),
      callerRelay: () => null,
      desktopAdmission: () => ({
        closed: () => down,
        engineDown: () => down,
      }),
    } as unknown as TaskAssemblyPorts);
    // The tasks are open on the new engine before its restart is over.
    await tasks.initializeLiveTaskState();
    tasks.contextHost.controller.set({ continuity: {} } as never);
    await tasks.contextHost.initializeRouteBRuntime();
    const { endpoint, close } = tasks.contextHost.routeB.get()!;
    const ask = async () => {
      const answer = await fetch(`${endpoint.baseUrl}/responses`, {
        method: "POST",
        headers: {
          authorization: `Bearer ${endpoint.token}`,
          "content-type": "application/json",
        },
        body: JSON.stringify({
          model: "chatgpt",
          stream: true,
          store: false,
          input: [
            {
              type: "message",
              role: "user",
              content: [{ type: "input_text", text: "Say hello." }],
            },
          ],
          tools: [],
          client_metadata: {
            session_id: "thread",
            thread_id: "thread",
            turn_id: "turn",
            root_turn_id: "turn",
          },
        }),
      });
      return (await answer.json()) as unknown;
    };
    try {
      await expect(ask()).resolves.toMatchObject({
        error: { code: "TASK_STATE_UNAVAILABLE" },
      });
      expect(receive).not.toHaveBeenCalled();
      down = false;
      await expect(ask()).resolves.toMatchObject({
        error: { code: "FAROL_PROVIDER_BUSY" },
      });
      expect(receive).toHaveBeenCalledOnce();
    } finally {
      await close();
    }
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
