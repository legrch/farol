import * as sync from "node:fs";
import os from "node:os";
import path from "node:path";
import { execFileSync } from "node:child_process";
import {
  afterAll,
  afterEach,
  beforeAll,
  beforeEach,
  describe,
  expect,
  it,
  vi,
} from "vitest";
import { chatGptTaskConversation } from "../../apps/desktop/runtime/route";
import { spawnCore, type Client } from "../../apps/desktop/bridge/client";
import { TaskRegistryBridge } from "../../apps/desktop/bridge/registry";
import {
  RouteTurnBridge,
  type RouteTurnCallbacks,
} from "../../apps/desktop/bridge/route";
import { goOverRegistry } from "../support/link";

// The order of effects of the task state, as the assembled owners run it: what
// reaches the live-task file, the cross-process lease, the window and a task's
// route. It drives only what `assembleTasks` hands main. The registry and its
// file are the Go owner's, played here by the tests' fake of it; the last
// suite runs the same composition over the real Go turn service and registry.

const world = vi.hoisted(() => ({
  lines: [] as string[],
  ids: new Map<string, string>(),
  root: "",
  renameFails: false,
  deleted: [] as string[],
  openFails: false,
  onOpen: null as null | (() => void),
  onAdmit: null as null | (() => void),
  routeFails: false,
  idleOnOpen: false,
  // The registry's file of each root.
  files: new Map<string, import("../support/tasks").TestRegistry["held"]>(),
  lease: "free" as "free" | "busy" | "lost",
  click: "cancelled" as string,
  holdClick: null as Promise<void> | null,
  routes: [] as Array<{ name: string; options: Record<string, unknown> }>,
  // Where a route's own page-turn numbers begin, apart from Go's epochs.
  pageEpochs: 0,
  // What the product gave the runtime it started.
  surfaces: null as
    null | import("../../apps/desktop/runtime/route").RouteBTaskSurfaces,
  owner: null as
    null | import("../../apps/desktop/provider/owner").RouteTurnOwner,
  // The page runs out, by their route.
  pages: new Map<string, (state: string) => void>(),
  onPage: null as null | (() => void),
  contextChanged: null as
    null | ((taskId: string, context: unknown) => Promise<void>),
  contexts: new Set<string>(),
  // Identities are random, and digests of them with them: each is named by the
  // order it first appears in.
  stable(text: string) {
    return text.replace(
      /[0-9a-f]{64}|[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/g,
      (id) => {
        if (!this.ids.has(id)) this.ids.set(id, `id${this.ids.size + 1}`);
        return this.ids.get(id)!;
      },
    );
  },
  log(line: string) {
    this.lines.push(this.stable(line));
  },
}));

vi.mock("electron", () => ({
  app: {},
  BrowserWindow: class {},
  dialog: {},
  session: {},
  shell: {},
  WebContentsView: class {},
}));

vi.mock("node:fs/promises", async (original) => {
  const real = await original<
    typeof import("node:fs/promises") & {
      default: typeof import("node:fs/promises");
    }
  >();
  const watched = (value: unknown): value is string =>
    typeof value === "string" &&
    world.root !== "" &&
    value.startsWith(world.root);
  const name = (value: string) =>
    path.relative(world.root, value).replace(/[0-9a-f]{64}/g, "task");
  const recorded = {
    ...real.default,
    rename: async (from: string, to: string) => {
      await real.default.rename(from, to);
      if (watched(to)) world.log(`file commit ${name(to)}`);
    },
    unlink: async (file: string) => {
      await real.default.unlink(file);
      if (watched(file)) world.log(`file remove ${name(file)}`);
    },
  };
  return { ...recorded, default: recorded };
});

vi.mock("../../apps/desktop/host/lease", () => ({
  admissionLease: () => ({
    acquireForAdmission: async () => {
      if (world.lease === "busy") {
        world.log("lease busy");
        return null;
      }
      world.log("lease acquire");
      let checks = 0;
      return {
        release: async () => world.log("lease release"),
        verify: async () => {
          checks += 1;
          // A lease replaced after the entry check.
          return !(world.lease === "lost" && checks > 1);
        },
      };
    },
  }),
}));

vi.mock("../../src/apps/desktop/chatgpt/route", () => ({
  ChatGptRoute: class {
    private epoch = world.pageEpochs;
    // As the product's page: once a Route B turn was admitted here, only an
    // admitted turn's Stop is clicked.
    private routeB = false;
    private admitted = false;
    private readonly name: string;
    private readonly idle: (state: string) => void;
    constructor(options: Record<string, unknown>) {
      this.idle = options.onTaskActivityChanged as (state: string) => void;
      if (world.routeFails) throw new Error("ROUTE");
      this.name = String(options.title).split(" · ")[0]!;
      world.routes.push({ name: this.name, options });
      world.log(`route new ${this.name}`);
    }
    admitRouteBTurn() {
      this.epoch += 1;
      this.routeB = this.admitted = true;
      world.log(`route admit ${this.name} epoch ${this.epoch}`);
      // After the caller has begun its command.
      if (world.onAdmit) queueMicrotask(world.onAdmit);
      world.onAdmit = null;
    }
    pageTurnEpoch() {
      return this.epoch;
    }
    endRouteBAdmission() {
      this.admitted = false;
      world.log(`route end-admission ${this.name}`);
    }
    holdSend() {
      return () => undefined;
    }
    setTitle(title: string) {
      world.log(`route title ${title}`);
    }
    async cancelActiveTask(epoch?: number | { owner: number }) {
      if (this.routeB && !this.admitted) return "page_changed";
      world.log(
        typeof epoch === "object"
          ? `route click ${this.name} turn ${epoch.owner}`
          : `route click ${this.name} epoch ${epoch}`,
      );
      if (world.holdClick) await world.holdClick;
      return world.click;
    }
    async runReadonlyTask(
      _prompt: string,
      _attachments: readonly [],
      observer: {
        grant?: import("../../apps/desktop/chat/conversation").SendGrant;
      },
    ) {
      world.log(`page run ${this.name}`);
      // The stand-in for Go has no Send permits.
      if (observer.grant) {
        const permit = await observer.grant.ask();
        if (permit.kind === "go") await permit.report("pressed");
      }
      return new Promise((resolve) => {
        world.pages.set(this.name, (state) =>
          resolve({ state, code: null, outputText: "", deltaCount: 0 }),
        );
        world.onPage?.();
      });
    }
    async open() {
      world.log(`route open ${this.name}`);
      world.onOpen?.();
      world.onOpen = null;
      if (world.idleOnOpen) {
        world.log(`page idle ${this.name}`);
        this.idle("idle");
      }
      return { status: world.openFails ? "failed" : "opened" };
    }
    dispose() {
      world.log(`route dispose ${this.name}`);
    }
  },
}));

// Go's context owner is scripted: it holds a context for the threads named in
// `world.contexts`, shows it at a start and takes it with a delete.
vi.mock("../../apps/desktop/provider/context", async (original) => ({
  ...(await original<typeof import("../../apps/desktop/provider/context")>()),
  createCodexContextController: (options: {
    onContextView: (taskId: string, context: unknown) => Promise<void>;
  }) => {
    world.contextChanged = options.onContextView;
    return {
      continuity: {},
      restore: async (tasks: readonly string[]) => ({
        status: "done",
        value: {
          status: "reconciled",
          unresolved: 0,
          held: false,
          swept: [],
          views: tasks
            .filter((task) => world.contexts.has(task))
            .map((task) => ({ task, epoch: "1", phase: "active" })),
        },
      }),
      delete: async (taskId: string) => {
        world.deleted.push(taskId);
        return "deleted";
      },
      drain: async () => {},
      viewed: async () => {},
    };
  },
}));

// The product's own conversation runner, driven here without the provider.
vi.mock("../../apps/desktop/runtime/route", async (original) => ({
  ...(await original<typeof import("../../apps/desktop/runtime/route")>()),
  startRouteBRuntime: async (options: {
    surfaces: NonNullable<typeof world.surfaces>;
    owner: NonNullable<typeof world.owner>;
  }) => {
    world.surfaces = options.surfaces;
    world.owner = options.owner;
    return { owns: () => false };
  },
}));

vi.mock("../../apps/desktop/host/features", () => ({
  FAROL_MODEL_ENABLED: false,
  FAROL_BACKED_PRODUCT_AGENT_ENABLED: true,
  farolBackedProductAgentRoute: () => ({ model: "model", effort: "low" }),
}));

import { createPromotionFence } from "../../apps/desktop/host/fence";
import { admissionLease } from "../../apps/desktop/host/lease";
import { agentCells, taskCells } from "../../apps/desktop/host/state";
import {
  assembleTasks,
  type TaskAssemblyPorts,
} from "../../apps/desktop/task/assembly";
import { PrivateProductAgentStore } from "../../apps/desktop/task/inputs";
import { ProductSettingsSchema } from "../../src/pkg/product-settings/contract";
import { fakeRegistry, TestRegistry } from "../support/tasks";

const workspaceId = "00000000-0000-4000-8000-000000000001";

function summary(task: Record<string, unknown>) {
  const agent = task.agent as { phase: string } | null | undefined;
  const context = task.context as { phase: string } | null | undefined;
  return [
    String(task.label).replace(" task ", ""),
    task.lifecycle,
    task.pinned ? "pinned" : "",
    task.turnInFlight ? "inflight" : "",
    agent ? `agent=${agent.phase}` : "",
    context ? `context=${context.phase}` : "",
    typeof task.conversationUrl === "string" ? "url" : "",
  ]
    .filter(Boolean)
    .join(":");
}
const buildId = "5".repeat(64);
const stamp = "2026-09-20T12:00:00.000Z";

// The owner's settings under which `task.start-agent` admits a native Agent:
// host, live check and Agent check all of this build, over one verified
// workspace.
function agentSettings() {
  const executableSha256 = "1".repeat(64);
  const schemaSha256 = "3".repeat(64);
  const host = { executableSha256, schemaSha256, verifiedAt: stamp };
  const step = {
    visited: false,
    skipped: false,
    configured: false,
    reachable: "unknown",
    verified: null,
    needsAction: null,
    unavailable: null,
    outcomeUnknown: false,
  };
  return ProductSettingsSchema.parse({
    schema: 1,
    revision: 1,
    general: {
      openAtLaunch: "browser",
      sidebarDefault: "full",
      activityDetail: "summary",
    },
    computer: {
      computerId: "00000000-0000-4000-8000-000000000010",
      generation: 7,
      name: "This Mac",
      workspaces: [
        {
          workspaceId,
          root: "/workspace/approved",
          label: "Primary",
          access: "read",
          excludedPaths: [],
        },
      ],
    },
    nativeHosts: {
      generation: 1,
      codex: {
        ...host,
        executablePath: "/usr/local/bin/codex",
        version: "1.0.0",
        protocol: "codex-app-server/v2",
        liveVerification: {
          ...host,
          model: "gpt-6-astra",
          buildId,
          dynamicTool: "farol_ping",
        },
        agentVerification: {
          ...host,
          model: "gpt-6-astra",
          buildId,
          workspaceId,
          computerGeneration: 7,
          transport: "codex-native-agent/spawn-prompt-sha256-v1",
          authorityRole: "agent",
          hostRole: null,
          delegationDigest: "7".repeat(64),
          parentThreadSha256: "8".repeat(64),
          childThreadSha256: "9".repeat(64),
          boundedRunning: true,
          modelTurnsSubmitted: 1,
          fallbackAllowed: false,
          descendantCount: 0,
          resultRefProtocol: "codex-app-server",
          resultRetention: "durable",
          parentDelivery: "acknowledged",
          workspaceEnforcement: "verified",
        },
      },
    },
    setup: {
      journey: { currentStep: "verify", dismissed: false },
      chatgpt: step,
      computer: {
        ...step,
        reachable: "reachable",
        verified: {
          profile: "farol",
          configRevision: 7,
          workspaceId,
          runtimeGeneration: "next-1",
          buildId,
          protocol: "next-1",
          verifiedAt: stamp,
        },
      },
      connect: step,
      hosts: step,
      verify: step,
    },
  });
}

const roots: string[] = [];

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date("2026-09-20T12:00:00.000Z"));
  Object.assign(world, {
    lines: [],
    ids: new Map(),
    renameFails: false,
    openFails: false,
    deleted: [],
    routeFails: false,
    onOpen: null,
    onAdmit: null,
    idleOnOpen: false,
    files: new Map(),
    lease: "free",
    click: "cancelled",
    holdClick: null,
    routes: [],
    pageEpochs: 0,
    surfaces: null,
    owner: null,
    pages: new Map(),
    onPage: null,
    contextChanged: null,
    contexts: new Set(),
  });
});

afterEach(() => {
  vi.useRealTimers();
  world.root = "";
  for (const root of roots.splice(0))
    sync.rmSync(root, { recursive: true, force: true });
});

function main(
  root: string,
  { core = true, go: real }: { core?: boolean; go?: RealCore } = {},
) {
  const taskState = taskCells();
  const agent = agentCells();
  agent.store.set(
    new PrivateProductAgentStore({ root: path.join(root, "agent-inputs") }),
  );
  let selected = "";
  // The Go registry and its file: a commit is logged with what it holds.
  const registry = new TestRegistry(
    5,
    createPromotionFence(admissionLease(() => root, buildId)),
  );
  // What a previous run over this root stored.
  const file = world.files.get(root);
  if (file) registry.held = file;
  const go = fakeRegistry({
    closed: true,
    registry,
    save: async (stored) => {
      if (world.renameFails) {
        world.log("file commit FAILED live-tasks");
        throw new Error("DISK");
      }
      world.files.set(root, {
        revision: stored.revision,
        tasks: stored.tasks.map(({ conversationUrl, ...task }) => task),
        urls: new Map(
          stored.tasks.map((task) => [task.taskId, task.conversationUrl]),
        ),
        turns: new Map(),
      });
      world.log(
        `file commit live-tasks r${stored.revision} ` +
          stored.tasks.map((task) => summary(task)).join(" "),
      );
    },
  });
  const desk = real ?? goOverRegistry(go);
  const ports = {
    taskState,
    agent,
    desktopGoCore: () => (core ? desk : null),
    userData: () => root,
    env: {},
    statePaths: () => ({
      liveTasks: path.join(root, "tasks"),
      state: path.join(root, "state"),
      secureMcpLaunch: path.join(root, "launch"),
      contextContinuity: path.join(root, "context"),
      summaryFenceRecovery: path.join(root, "recovery", "fence.json"),
      codexAgentAssignments: path.join(root, "assignments"),
      codexHostProbe: path.join(root, "probe"),
    }),
    demoMode: false,
    expectedTasks: [],
    runtimeTasks: () => undefined,
    buildIdentity: { buildId, version: "1.0.0" },
    configuration: () => ({
      snapshot: () => ({ status: "ready", settings: agentSettings() }),
    }),
    authorityTransitions: () => ({ tryReserve: () => null }),
    contextOwnerId: "owner",
    contextProviderProfileId: "profile",
    contextModel: "model",
    callerRelay: () => null,
    createExecutionFence: () => ({
      raise: async () => undefined,
      lower: async () => undefined,
      release: async () => undefined,
      reconcile: async () => undefined,
    }),
    window: () => ({
      webContents: {
        send: (
          channel: string,
          state: {
            revision: number;
            tasks: Array<Record<string, unknown>>;
          },
        ) => {
          if (channel !== "farol:tasks-state") return;
          world.log(
            `publish r${state.revision} ` +
              state.tasks
                .map((task) =>
                  [
                    String(task.label).replace(" task ", ""),
                    task.lifecycle,
                    task.pinned ? "pinned" : "",
                    task.turnInFlight ? "inflight" : "",
                    task.agent
                      ? `agent=${(task.agent as { phase: string }).phase}`
                      : "",
                    task.context
                      ? `context=${(task.context as { phase: string }).phase}`
                      : "",
                  ]
                    .filter(Boolean)
                    .join(":"),
                )
                .join(" "),
          );
        },
      },
    }),
    chatGptHomeUrl: () => "https://chatgpt.com/",
    chatGptE2eOrigin: () => null,
    chatGptRoute: () => ({}),
    chatGptTaskAdmissionReady: () => true,
    chatGptWindowPresentationOption: () => ({}),
    liveChatGptSurfaceFactory: () => () => ({}),
    activeDesktopIdentity: {
      chatGptPartition: "persist:test",
      displayName: "Farol",
    },
    displayProductName: "Farol",
    runtimeEnvironment: "production",
    desktopAdmission: () => ({ closed: () => false }),
    selectedTaskId: () => selected,
    setSelectedTaskId: (value: string) => {
      selected = value;
      world.log(`select ${value}`);
    },
    setSection: () => undefined,
    setShellOverlay: () => undefined,
    setSetupOpen: () => undefined,
    taskSurfaceFailures: () => new Map(),
    applyLayout: () => undefined,
    publishLayout: () => undefined,
    focusForLayoutAfterRendererCommit: () => undefined,
    publishTaskSurfaceStatus: (status: { state: string }) =>
      world.log(`surface ${status.state}`),
    operationsStore: () => ({ record: () => undefined }),
  } as unknown as TaskAssemblyPorts;
  const tasks = assembleTasks(ports);
  // Until no command is queued and everything a failed one causes has run. A
  // result of no ticket passes through the queue and changes nothing.
  const idle = async () => {
    let before;
    do {
      before = go.sent.length;
      await tasks.taskOwner.cancelled("idle probe", 0, "cancelled");
      await new Promise((resolve) => setImmediate(resolve));
    } while (go.sent.length > before + 1);
  };
  const run = async (command: Record<string, unknown>) => {
    world.log(`> ${String(command.kind)} ${String(command.taskId ?? "")}`);
    const result = await tasks.runProductTaskCommand(command);
    world.log(
      `< ${result.ok ? "ok" : result.error} r${"state" in result ? result.state.revision : "-"}`,
    );
    await idle();
    return result;
  };
  const start = async () => {
    await tasks.initializeLiveTaskState();
    await tasks.contextHost.initializeCodexContextController();
    await tasks.contextHost.initializeRouteBRuntime();
    await idle();
  };
  // Each thread's latest turn whose page runs: ending it lets the run return
  // and settles the turn, as the provider does.
  const running = new Map<string, (state: string) => Promise<void>>();
  let requests = 0;
  const turn = async (threadId: string) => {
    world.log(`> turn ${threadId}`);
    // While the tasks are not open the provider answers 503 before it asks the
    // turn owner; the product's own checks say the same.
    if (!tasks.taskOwner.writable()) {
      const refused = await world.surfaces!.admit(threadId);
      world.log(`< turn ${refused.ok ? "ok" : refused.code}`);
      return refused;
    }
    const owner = world.owner!;
    const key = String((requests += 1)).padStart(64, "0");
    const receipt = await owner.receive({
      thread: threadId,
      identity: key,
      key,
      binding: "b".repeat(64),
      mentions: [],
    });
    if (receipt.kind !== "new") throw new Error(receipt.kind);
    await owner.admit(receipt.turn, "1".repeat(64));
    const paged = new Promise<null>((resolve) => {
      world.onPage = () => resolve(null);
    });
    let title = "";
    const conversation = chatGptTaskConversation({
      admit: async (thread) => {
        const admission = await world.surfaces!.admit(thread);
        if (!admission.ok) return admission;
        return {
          ...admission,
          open: async (claim) => {
            const opened = await admission.open(claim);
            if (opened.ok) {
              title = tasks.taskOwner.state!.tasks.find(
                (task) => task.taskId === thread,
              )!.label;
            }
            return opened;
          },
        };
      },
    });
    const run = conversation
      .run(
        { identity: { threadId }, prompt: "Go.", tools: [] } as never,
        {
          turn: {
            claim: () => owner.claim(receipt.turn),
            start: () => owner.start(receipt.turn),
            refuse: async (code: string) => {
              await owner.refuse(receipt.turn, code);
            },
          },
          onTextDelta: async () => undefined,
        } as never,
      )
      .then(async (result) => {
        // The provider's stream accepted the page's answer.
        if (result.state === "completed") {
          await owner.deliver(receipt.turn, true);
        }
        await owner.settle(receipt.turn, {
          state:
            result.state === "completed"
              ? "completed"
              : result.state === "outcome_unknown"
                ? "unknown"
                : "not_submitted",
          code: result.code,
          matches: true,
        });
        return result;
      });
    const refused = await Promise.race([paged, run]);
    if (refused === null) {
      const page = world.pages.get(title)!;
      running.set(threadId, async (state) => {
        page(state);
        await run;
      });
    }
    const admitted =
      refused === null
        ? ({ ok: true } as const)
        : ({ ok: false, code: refused.code } as const);
    await idle();
    world.log(`< turn ${admitted.ok ? "ok" : admitted.code}`);
    return admitted;
  };
  const settled = async (threadId: string, state: string) => {
    world.log(`> settled ${threadId} ${state}`);
    // A turn that was refused has no page left to end.
    await running.get(threadId)?.(state);
    running.delete(threadId);
    await idle();
  };
  const context = async (taskId: string, phase: string) => {
    world.log(`> context ${taskId} ${phase}`);
    try {
      await world.contextChanged!(taskId, {
        epoch: 1,
        phase,
        source: null,
        code: null,
      });
      world.log("< context ok");
    } catch {
      // The reason is the writer's own word; only that it failed is kept.
      world.log("< context failed");
    }
    await idle();
  };
  // What a route reports of its own page: no command asked for it.
  const event = async (name: string, hook: string, ...args: unknown[]) => {
    world.log(`> ${hook} ${name} ${args.join(" ")}`);
    const route = [...world.routes]
      .reverse()
      .find((entry) => entry.name === name)!;
    (route.options[hook] as (...values: unknown[]) => void)(...args);
    await idle();
  };
  return {
    tasks,
    agent,
    taskState,
    idle,
    run,
    start,
    turn,
    settled,
    context,
    event,
  };
}

// The real turn service, records and task registry over the real frames, as the
// tests/fixtures/route-turn command serves them.
type RealCore = Readonly<{
  liveTasks: TaskRegistryBridge;
  connectRouteTurns: (callbacks: RouteTurnCallbacks) => RouteTurnBridge;
}>;

function temporaryRoot(): string {
  const root = sync.mkdtempSync(path.join(os.tmpdir(), "farol-trace-"));
  roots.push(root);
  world.root = root;
  return root;
}

const startAgent = (taskId: string) => ({
  kind: "task.start-agent",
  taskId,
  workspaceId,
  objective: "Find the marker.",
  scope: { mode: "workspace", excludedPaths: [] },
});

const trace = () => world.lines.join("\n");

describe("the order of effects of the task state", () => {
  it("holds through commands, turns, route events and writes", async () => {
    const h = main(temporaryRoot());
    await h.start();
    const first = await h.run({ kind: "task.create-chatgpt" });
    const id = first.ok ? first.selectedTaskId! : "";
    await h.run({ kind: "task.rename", taskId: id, label: "  Renamed  " });
    await h.run({ kind: "task.pin", taskId: id, pinned: true });
    await h.event(
      "ChatGPT task 1",
      "onConversationChanged",
      "https://chatgpt.com/c/one",
    );
    await h.event("ChatGPT task 1", "onTaskActivityChanged", "running");
    for (const click of ["not_running", "page_changed", "not_yet_bound"]) {
      world.click = click;
      await h.run({ kind: "task.cancel", taskId: id });
    }
    world.click = "cancelled";
    await h.run({ kind: "task.cancel", taskId: id });
    await h.run({ kind: "task.cancel", taskId: id });
    await h.event("ChatGPT task 1", "onTaskActivityChanged", "running");
    world.click = "outcome_unknown";
    await h.run({ kind: "task.cancel", taskId: id });
    await h.event("ChatGPT task 1", "onTaskActivityChanged", "running");
    await h.event(
      "ChatGPT task 1",
      "onClosed",
      "https://chatgpt.com/c/two",
      false,
    );

    // A Codex thread: its first turn admits the task, a later one begins it.
    await h.turn("thread");
    await h.settled("thread", "completed");
    await h.turn("thread");
    world.click = "cancelled";
    await h.run({ kind: "task.cancel", taskId: "thread" });
    await h.settled("thread", "completed");
    await h.turn("thread");
    await h.settled("thread", "outcome_unknown");

    // A turn that settles while its Cancel's click is out.
    await h.turn("thread");
    let released!: () => void;
    world.holdClick = new Promise<void>((resolve) => (released = resolve));
    const cancelling = h.run({ kind: "task.cancel", taskId: "thread" });
    // The click is out before the turn's end is delivered: an event of its own,
    // never in the tick of the request.
    await new Promise((resolve) => setImmediate(resolve));
    await h.settled("thread", "completed");
    released();
    world.holdClick = null;
    await cancelling;

    // Context writes: one change, and the restart's many in one save.
    await h.context("thread", "quiescing");
    await h.context("nobody", "active");
    world.contexts.add("thread").add(id);
    world.log("> reconcile");
    await h.tasks.contextHost.reconcileContextAfterRestart();
    await h.idle();

    await h.run(startAgent(id));

    // A promotion holds the lease, or the lease is lost under the write.
    for (const lease of ["busy", "lost"] as const) {
      world.lease = lease;
      world.log(`= lease ${lease}`);
      await h.run({ kind: "task.create-chatgpt" });
      await h.turn(`${lease}-thread`);
      await h.turn("thread");
      await h.run(startAgent(id));
    }
    world.lease = "free";

    // Saves that fail.
    world.renameFails = true;
    world.log("= save fails");
    await h.run({ kind: "task.create-chatgpt" });
    await h.run({ kind: "task.rename", taskId: id, label: "Lost" });
    await h.run({ kind: "task.pin", taskId: id, pinned: false });
    await h.run({ kind: "task.close", taskId: "thread" });
    await h.turn("failed-thread");
    await h.turn("thread");
    await h.settled("thread", "completed");
    await h.context("thread", "validated");
    await h.event(
      "ChatGPT task 1",
      "onConversationChanged",
      "https://chatgpt.com/c/three",
    );
    await h.event("ChatGPT task 1", "onTaskActivityChanged", "running");
    await h.run(startAgent(id));
    world.renameFails = false;
    world.log("= save works");

    await h.run({ kind: "task.close", taskId: "thread" });
    await h.run({ kind: "task.close", taskId: "thread" });
    await h.run({ kind: "task.rename", taskId: "gone", label: "No" });
    await h.run({ kind: "task.pin", taskId: "gone", pinned: true });

    expect(trace()).toMatchInlineSnapshot(`
      "publish r0 
      > task.create-chatgpt 
      lease acquire
      file commit live-tasks r1 ChatGPT1:idle
      lease release
      publish r1 ChatGPT1:idle
      route new ChatGPT task 1
      select id1
      publish r1 ChatGPT1:idle
      route open ChatGPT task 1
      surface ready
      < ok r1
      > task.rename id1
      file commit live-tasks r2 Renamed:idle
      publish r2 Renamed:idle
      route title Renamed · Farol
      publish r2 Renamed:idle
      < ok r2
      > task.pin id1
      file commit live-tasks r3 Renamed:idle:pinned
      publish r3 Renamed:idle:pinned
      publish r3 Renamed:idle:pinned
      < ok r3
      > onConversationChanged ChatGPT task 1 https://chatgpt.com/c/one
      file commit live-tasks r3 Renamed:idle:pinned:url
      > onTaskActivityChanged ChatGPT task 1 running
      file commit live-tasks r4 Renamed:running:pinned:url
      publish r4 Renamed:running:pinned
      > task.cancel id1
      route click ChatGPT task 1 epoch 0
      < TASK_NOT_RUNNING r4
      > task.cancel id1
      route click ChatGPT task 1 epoch 0
      < TASK_CANCEL_PAGE_CHANGED r4
      > task.cancel id1
      route click ChatGPT task 1 epoch 0
      < TASK_CANCEL_NOT_YET_BOUND r4
      > task.cancel id1
      route click ChatGPT task 1 epoch 0
      file commit live-tasks r5 Renamed:cancelled:pinned:url
      publish r5 Renamed:cancelled:pinned
      < ok r5
      > task.cancel id1
      < TASK_NOT_RUNNING r5
      > onTaskActivityChanged ChatGPT task 1 running
      file commit live-tasks r6 Renamed:running:pinned:url
      publish r6 Renamed:running:pinned
      > task.cancel id1
      route click ChatGPT task 1 epoch 0
      file commit live-tasks r7 Renamed:outcome_unknown:pinned:url
      publish r7 Renamed:outcome_unknown:pinned
      < TASK_CANCEL_FAILED r7
      > onTaskActivityChanged ChatGPT task 1 running
      file commit live-tasks r8 Renamed:running:pinned:url
      publish r8 Renamed:running:pinned
      > onClosed ChatGPT task 1 https://chatgpt.com/c/two false
      file commit live-tasks r8 Renamed:running:pinned:url
      file commit live-tasks r9 Renamed:completed:pinned:url
      publish r9 Renamed:completed:pinned
      > turn thread
      lease acquire
      file commit live-tasks r10 Renamed:completed:pinned:url Codex1:running
      lease release
      publish r10 Renamed:completed:pinned Codex1:running
      route new Codex task 1
      route admit Codex task 1 epoch 1
      publish r10 Renamed:completed:pinned Codex1:running
      route open Codex task 1
      surface ready
      file commit live-tasks r11 Renamed:completed:pinned:url Codex1:running
      page run Codex task 1
      publish r11 Renamed:completed:pinned Codex1:running:inflight
      < turn ok
      > settled thread completed
      route end-admission Codex task 1
      file commit live-tasks r13 Renamed:completed:pinned:url Codex1:idle
      publish r13 Renamed:completed:pinned Codex1:idle
      > turn thread
      lease acquire
      file commit live-tasks r14 Renamed:completed:pinned:url Codex1:running
      lease release
      route admit Codex task 1 epoch 2
      publish r14 Renamed:completed:pinned Codex1:running
      file commit live-tasks r15 Renamed:completed:pinned:url Codex1:running
      page run Codex task 1
      publish r15 Renamed:completed:pinned Codex1:running:inflight
      < turn ok
      > task.cancel thread
      route click Codex task 1 turn 2
      file commit live-tasks r16 Renamed:completed:pinned:url Codex1:cancelled
      publish r16 Renamed:completed:pinned Codex1:cancelled:inflight
      < ok r16
      > settled thread completed
      route end-admission Codex task 1
      file commit live-tasks r17 Renamed:completed:pinned:url Codex1:cancelled
      publish r17 Renamed:completed:pinned Codex1:cancelled
      > turn thread
      lease acquire
      file commit live-tasks r18 Renamed:completed:pinned:url Codex1:running
      lease release
      route admit Codex task 1 epoch 3
      publish r18 Renamed:completed:pinned Codex1:running
      file commit live-tasks r19 Renamed:completed:pinned:url Codex1:running
      page run Codex task 1
      publish r19 Renamed:completed:pinned Codex1:running:inflight
      < turn ok
      > settled thread outcome_unknown
      route end-admission Codex task 1
      file commit live-tasks r21 Renamed:completed:pinned:url Codex1:outcome_unknown
      publish r21 Renamed:completed:pinned Codex1:outcome_unknown
      > turn thread
      lease acquire
      file commit live-tasks r22 Renamed:completed:pinned:url Codex1:running
      lease release
      route admit Codex task 1 epoch 4
      publish r22 Renamed:completed:pinned Codex1:running
      file commit live-tasks r23 Renamed:completed:pinned:url Codex1:running
      page run Codex task 1
      publish r23 Renamed:completed:pinned Codex1:running:inflight
      < turn ok
      > task.cancel thread
      route click Codex task 1 turn 4
      > settled thread completed
      route end-admission Codex task 1
      file commit live-tasks r25 Renamed:completed:pinned:url Codex1:idle
      publish r25 Renamed:completed:pinned Codex1:idle
      file commit live-tasks r26 Renamed:completed:pinned:url Codex1:cancelled
      publish r26 Renamed:completed:pinned Codex1:cancelled
      < ok r26
      > context thread quiescing
      file commit live-tasks r27 Renamed:completed:pinned:url Codex1:cancelled:context=quiescing
      publish r27 Renamed:completed:pinned Codex1:cancelled:context=quiescing
      publish r27 Renamed:completed:pinned Codex1:cancelled:context=quiescing
      < context ok
      > context nobody active
      < context ok
      > reconcile
      file commit live-tasks r28 Renamed:completed:pinned:context=active:url Codex1:cancelled:context=quiescing
      publish r28 Renamed:completed:pinned:context=active Codex1:cancelled:context=quiescing
      file commit live-tasks r29 Renamed:completed:pinned:context=active:url Codex1:cancelled:context=active
      publish r29 Renamed:completed:pinned:context=active Codex1:cancelled:context=active
      publish r29 Renamed:completed:pinned:context=active Codex1:cancelled:context=active
      > task.start-agent id1
      file commit agent-inputs/task.json
      lease acquire
      file commit live-tasks r30 Renamed:completed:pinned:agent=running:context=active:url Codex1:cancelled:context=active
      lease release
      publish r30 Renamed:completed:pinned:agent=running:context=active Codex1:cancelled:context=active
      publish r30 Renamed:completed:pinned:agent=running:context=active Codex1:cancelled:context=active
      file commit live-tasks r31 Renamed:completed:pinned:agent=failed:context=active:url Codex1:cancelled:context=active
      publish r31 Renamed:completed:pinned:agent=failed:context=active Codex1:cancelled:context=active
      publish r31 Renamed:completed:pinned:agent=failed:context=active Codex1:cancelled:context=active
      < AGENT_NOT_READY r31
      = lease busy
      > task.create-chatgpt 
      lease busy
      < TASK_ROUTE_UNAVAILABLE r31
      > turn busy-thread
      lease busy
      < turn TASK_ROUTE_UNAVAILABLE
      > turn thread
      lease busy
      < turn TASK_ROUTE_UNAVAILABLE
      > task.start-agent id1
      file commit agent-inputs/task.json
      lease busy
      file remove agent-inputs/task.json
      < TASK_ROUTE_UNAVAILABLE r31
      = lease lost
      > task.create-chatgpt 
      lease acquire
      lease release
      < TASK_ROUTE_UNAVAILABLE r31
      > turn lost-thread
      lease acquire
      lease release
      < turn TASK_ROUTE_UNAVAILABLE
      > turn thread
      lease acquire
      lease release
      < turn TASK_ROUTE_UNAVAILABLE
      > task.start-agent id1
      file commit agent-inputs/task.json
      lease acquire
      lease release
      file remove agent-inputs/task.json
      < TASK_ROUTE_UNAVAILABLE r31
      = save fails
      > task.create-chatgpt 
      lease acquire
      file commit FAILED live-tasks
      lease release
      < TASK_STATE_UNAVAILABLE r31
      > task.rename id1
      file commit FAILED live-tasks
      < TASK_STATE_UNAVAILABLE r31
      > task.pin id1
      file commit FAILED live-tasks
      < TASK_STATE_UNAVAILABLE r31
      > task.close thread
      file commit FAILED live-tasks
      < TASK_STATE_UNAVAILABLE r31
      > turn failed-thread
      lease acquire
      file commit FAILED live-tasks
      lease release
      < turn TASK_STATE_UNAVAILABLE
      > turn thread
      lease acquire
      file commit FAILED live-tasks
      lease release
      < turn TASK_STATE_UNAVAILABLE
      > settled thread completed
      > context thread validated
      file commit FAILED live-tasks
      < context ok
      > onConversationChanged ChatGPT task 1 https://chatgpt.com/c/three
      file commit FAILED live-tasks
      publish r32 Renamed:outcome_unknown:pinned:agent=failed:context=active Codex1:cancelled:context=active
      > onTaskActivityChanged ChatGPT task 1 running
      file commit FAILED live-tasks
      > task.start-agent id1
      file commit agent-inputs/task.json
      file commit FAILED live-tasks
      lease acquire
      file commit FAILED live-tasks
      lease release
      file remove agent-inputs/task.json
      < TASK_STATE_UNAVAILABLE r32
      = save works
      > task.close thread
      file commit live-tasks r32 Renamed:completed:pinned:agent=failed:context=active:url
      publish r33 Renamed:outcome_unknown:pinned:agent=failed:context=active
      route dispose Codex task 1
      select id1
      publish r33 Renamed:outcome_unknown:pinned:agent=failed:context=active
      < ok r33
      > task.close thread
      < TASK_NOT_FOUND r33
      > task.rename gone
      < TASK_NOT_FOUND r33
      > task.pin gone
      < TASK_NOT_FOUND r33"
    `);
  });

  it("holds through a restart, a Cancel whose save fails and Quit", async () => {
    const root = temporaryRoot();
    const before = main(root);
    await before.start();
    await before.turn("thread");
    const first = await before.run({ kind: "task.create-chatgpt" });
    const id = first.ok ? first.selectedTaskId! : "";

    world.log("= restart");
    const h = main(root);
    await h.start();

    // Quit during a turn: it waits for the turn's end and its save.
    await h.turn("thread");
    world.log("> quit");
    h.tasks.stopTaskAdmission();
    const quit = h.tasks.closeLiveTaskSaves(Date.now() + 5_000).then(
      () => world.log("< quit sealed"),
      (error: Error) => world.log(`< quit ${error.message}`),
    );
    await h.turn("thread");
    await h.turn("late-thread");
    await h.settled("thread", "completed");
    await quit;
    // N58: what arrives after the file is sealed is not written.
    await h.event(
      "ChatGPT task 1",
      "onConversationChanged",
      "https://chatgpt.com/c/late",
    );
    await h.context("thread", "active");
    await h.run({ kind: "task.rename", taskId: id, label: "Late" });

    world.log("= restart");
    const next = main(root);
    await next.start();
    await next.event("ChatGPT task 1", "onTaskActivityChanged", "running");
    world.renameFails = true;
    world.click = "cancelled";
    await next.run({ kind: "task.cancel", taskId: id });
    await next.run({ kind: "task.cancel", taskId: id });
    await next.run({ kind: "task.create-chatgpt" });
    await next.turn("thread");
    await next.settled("thread", "completed");

    expect(trace()).toMatchInlineSnapshot(`
      "publish r0 
      > turn thread
      lease acquire
      file commit live-tasks r1 Codex1:running
      lease release
      publish r1 Codex1:running
      route new Codex task 1
      route admit Codex task 1 epoch 1
      publish r1 Codex1:running
      route open Codex task 1
      surface ready
      file commit live-tasks r2 Codex1:running
      page run Codex task 1
      publish r2 Codex1:running:inflight
      < turn ok
      > task.create-chatgpt 
      lease acquire
      file commit live-tasks r3 Codex1:running ChatGPT1:idle
      lease release
      publish r3 Codex1:running:inflight ChatGPT1:idle
      route new ChatGPT task 1
      select id1
      publish r3 Codex1:running:inflight ChatGPT1:idle
      route open ChatGPT task 1
      surface ready
      < ok r3
      = restart
      file commit live-tasks r4 Codex1:outcome_unknown ChatGPT1:idle
      route new Codex task 1
      route new ChatGPT task 1
      select thread
      publish r4 Codex1:outcome_unknown ChatGPT1:idle
      > turn thread
      lease acquire
      file commit live-tasks r5 Codex1:running ChatGPT1:idle
      lease release
      route admit Codex task 1 epoch 1
      publish r5 Codex1:running ChatGPT1:idle
      file commit live-tasks r6 Codex1:running ChatGPT1:idle
      page run Codex task 1
      publish r6 Codex1:running:inflight ChatGPT1:idle
      < turn ok
      > quit
      > turn thread
      < turn TASK_ROUTE_UNAVAILABLE
      > turn late-thread
      < turn TASK_ROUTE_UNAVAILABLE
      > settled thread completed
      route end-admission Codex task 1
      file commit live-tasks r8 Codex1:idle ChatGPT1:idle
      publish r8 Codex1:idle ChatGPT1:idle
      < quit sealed
      > onConversationChanged ChatGPT task 1 https://chatgpt.com/c/late
      publish r9 Codex1:idle ChatGPT1:outcome_unknown
      publish r9 Codex1:idle ChatGPT1:outcome_unknown
      > context thread active
      < context ok
      > task.rename id1
      < TASK_STATE_UNAVAILABLE r9
      = restart
      route new Codex task 1
      route new ChatGPT task 1
      select thread
      publish r8 Codex1:idle ChatGPT1:idle
      > onTaskActivityChanged ChatGPT task 1 running
      file commit live-tasks r9 Codex1:idle ChatGPT1:running
      publish r9 Codex1:idle ChatGPT1:running
      > task.cancel id1
      route click ChatGPT task 1 epoch 0
      file commit FAILED live-tasks
      publish r10 Codex1:idle ChatGPT1:outcome_unknown
      < ok r10
      > task.cancel id1
      file commit FAILED live-tasks
      < TASK_STATE_UNAVAILABLE r10
      > task.create-chatgpt 
      lease acquire
      file commit FAILED live-tasks
      lease release
      < TASK_STATE_UNAVAILABLE r10
      > turn thread
      lease acquire
      file commit FAILED live-tasks
      lease release
      < turn TASK_STATE_UNAVAILABLE
      > settled thread completed"
    `);
  });

  it("does not complete a turn an idle page reports before it ended", async () => {
    const root = temporaryRoot();
    const before = main(root);
    await before.start();
    // The route's own report, between the admission and the launch: its page
    // loads idle before the prompt is sent.
    world.idleOnOpen = true;
    await before.turn("thread");
    expect(world.lines).toContain("page idle Codex task 1");
    await before.event("Codex task 1", "onTaskActivityChanged", "idle");
    const task = () => before.tasks.taskOwner.state!.tasks[0]!;
    expect(task()).toMatchObject({ lifecycle: "running", turnInFlight: true });

    // The crash: the next run reads what was stored.
    const next = main(root);
    await next.start();
    expect(next.tasks.taskOwner.state!.tasks[0]?.lifecycle).toBe(
      "outcome_unknown",
    );
  });

  it("ends the turn of a first admission whose surface would not open", async () => {
    const h = main(temporaryRoot());
    await h.start();
    world.openFails = true;
    await expect(h.turn("thread")).resolves.toMatchObject({
      ok: false,
      code: "TASK_SURFACE_UNREACHABLE",
    });
    expect(h.tasks.taskOwner.state!.tasks[0]?.lifecycle).toBe("idle");
  });

  // With no tasks opened, a thread's task is on disk although none is held:
  // nothing of it may be taken for the residue of a closed one.
  it.each(["there is no Go core", "open is refused", "a route fails"])(
    "keeps a stored thread's private state where %s",
    async (fault) => {
      const root = temporaryRoot();
      const before = main(root);
      await before.start();
      await before.turn("thread");
      world.contexts.add("thread");
      world.deleted = [];

      world.renameFails = fault === "open is refused";
      world.routeFails = fault === "a route fails";
      const next = main(root, { core: fault !== "there is no Go core" });
      const removed = vi.spyOn(next.agent.store.get()!, "remove");
      await next.start();
      await expect(next.turn("thread")).resolves.toEqual({
        ok: false,
        code: "TASK_STATE_UNAVAILABLE",
      });
      expect(removed).not.toHaveBeenCalled();
      expect(world.deleted).toEqual([]);
    },
  );

  // Quit clears the routes while a turn is being admitted: the turn is ended
  // under the epoch its admission took, which is all Go accepts.
  it.each(["first", "later"])(
    "ends a %s turn whose route Quit disposed during its admission",
    async (which) => {
      const h = main(temporaryRoot());
      await h.start();
      if (which === "later") {
        await h.turn("thread");
        await h.settled("thread", "completed");
      }
      let sealing: Promise<void> | undefined;
      const quit = () => {
        h.tasks.stopTaskAdmission();
        sealing = h.tasks.closeLiveTaskSaves(Date.now() + 5_000);
        h.tasks.liveTaskRoutes.clear();
      };
      if (which === "first") world.onOpen = quit;
      else world.onAdmit = quit;
      await expect(h.turn("thread")).resolves.toMatchObject({ ok: false });
      await sealing;
      expect(h.tasks.taskOwner.state!.tasks[0]).toMatchObject({
        lifecycle: "idle",
      });
    },
  );

  it("holds when Quit finds the last save failed, or gives up on it", async () => {
    const h = main(temporaryRoot());
    await h.start();
    await h.turn("thread");
    world.renameFails = true;
    await h.settled("thread", "completed");
    h.tasks.stopTaskAdmission();
    await h.tasks.closeLiveTaskSaves(Date.now() + 5_000).then(
      () => world.log("< quit sealed"),
      (error: Error) => world.log(`< quit ${error.message}`),
    );

    world.log("= restart");
    world.renameFails = false;
    const next = main(temporaryRoot());
    await next.start();
    await next.turn("thread");
    // A turn that never ends: Quit stops waiting at its deadline.
    next.tasks.stopTaskAdmission();
    await next.tasks.closeLiveTaskSaves(Date.now() + 50).then(
      () => world.log("< quit sealed"),
      (error: Error) => world.log(`< quit ${error.message}`),
    );
    await next.settled("thread", "completed");

    expect(trace()).toMatchInlineSnapshot(`
      "publish r0 
      > turn thread
      lease acquire
      file commit live-tasks r1 Codex1:running
      lease release
      publish r1 Codex1:running
      route new Codex task 1
      route admit Codex task 1 epoch 1
      publish r1 Codex1:running
      route open Codex task 1
      surface ready
      file commit live-tasks r2 Codex1:running
      page run Codex task 1
      publish r2 Codex1:running:inflight
      < turn ok
      > settled thread completed
      route end-admission Codex task 1
      file commit FAILED live-tasks
      < quit LIVE_TASK_SAVE_UNCONFIRMED
      = restart
      publish r0 
      > turn thread
      lease acquire
      file commit live-tasks r1 Codex1:running
      lease release
      publish r1 Codex1:running
      route new Codex task 1
      route admit Codex task 1 epoch 1
      publish r1 Codex1:running
      route open Codex task 1
      surface ready
      file commit live-tasks r2 Codex1:running
      page run Codex task 1
      publish r2 Codex1:running:inflight
      < turn ok
      < quit LIVE_TASK_SAVE_UNCONFIRMED
      > settled thread completed
      route end-admission Codex task 1
      file commit live-tasks r4 Codex1:idle"
    `);
  });
});

describe("the assembled owners over the Go turn service", () => {
  let directory = "";
  let executable = "";
  let states = 0;
  const open: Client[] = [];
  beforeAll(() => {
    directory = sync.realpathSync(
      sync.mkdtempSync(path.join(os.tmpdir(), "farol-product-turns-")),
    );
    executable = path.join(directory, "route-turn");
    execFileSync(
      "go",
      ["build", "-o", executable, "./tests/fixtures/route-turn"],
      { cwd: process.cwd() },
    );
  }, 300_000);
  afterAll(() => sync.rmSync(directory, { recursive: true, force: true }));
  // The poll that is out when the pipe closes cannot be answered.
  afterEach(async () => {
    for (const client of open.splice(0)) await client.closeAndObserve();
  });

  async function product() {
    const client = await spawnCore(
      executable,
      "profile",
      "route-turn-cpu",
      15_000,
      {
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
        stateDirectory: path.join(directory, `state-${++states}`),
      },
    );
    open.push(client);
    const registry = new TaskRegistryBridge(client);
    const h = main(temporaryRoot(), {
      go: {
        liveTasks: registry,
        connectRouteTurns: (callbacks) =>
          new RouteTurnBridge(client, callbacks),
      },
    });
    await h.start();
    // What Go stores of the thread's task.
    const stored = async () => {
      const read = await registry.read();
      if (read.status !== "done") throw new Error(read.code);
      const task = read.value.tasks.find((item) => item.taskId === "thread");
      return {
        lifecycle: task?.lifecycle,
        turnInFlight: task?.turnInFlight === true,
      };
    };
    const shown = () =>
      h.tasks.taskOwner.state!.tasks.find((task) => task.taskId === "thread");
    const cancel = () => h.run({ kind: "task.cancel", taskId: "thread" });
    const nextTurnRuns = async () => {
      await expect(h.turn("thread")).resolves.toEqual({ ok: true });
      expect(await stored()).toMatchObject({
        lifecycle: "running",
        turnInFlight: true,
      });
      await h.settled("thread", "completed");
      expect(await stored()).toMatchObject({
        lifecycle: "idle",
        turnInFlight: false,
      });
    };
    return { h, stored, shown, cancel, nextTurnRuns };
  }

  it("shows the turns Go writes, and leaves a task whose page did not open idle", async () => {
    const { h, stored, shown, nextTurnRuns } = await product();
    world.openFails = true;
    await expect(h.turn("thread")).resolves.toMatchObject({
      ok: false,
      code: "TASK_SURFACE_UNREACHABLE",
    });
    expect(await stored()).toMatchObject({
      lifecycle: "idle",
      turnInFlight: false,
    });
    world.openFails = false;
    await h.turn("thread");
    // No command read the tasks: Go announced its own writes.
    await expect.poll(() => shown()?.turnInFlight).toBe(true);
    await h.settled("thread", "completed");
    await expect.poll(() => shown()?.lifecycle).toBe("idle");
    await nextTurnRuns();
  });

  it.each([
    // The last column counts the clicks of two Cancels: one that may have run
    // is the turn's only one.
    ["cancelled", "ok", "cancelled", 1],
    ["page_changed", "TASK_CANCEL_PAGE_CHANGED", "running", 2],
    ["not_running", "TASK_NOT_RUNNING", "running", 2],
    ["outcome_unknown", "TASK_CANCEL_FAILED", "outcome_unknown", 1],
  ] as const)(
    "has Go stop its own turn when the page answers %s, and runs the next one",
    async (click, answer, lifecycle, clicks) => {
      world.pageEpochs = 40;
      world.click = click;
      const { h, stored, shown, cancel, nextTurnRuns } = await product();
      await h.turn("thread");
      const first = await cancel();
      expect(first.ok ? "ok" : first.error).toBe(answer);
      // Go's epoch reaches the page, never the page's own.
      expect(trace()).toContain("route click Codex task 1 turn 1");
      expect(await stored()).toMatchObject({ lifecycle });
      expect(shown()).toMatchObject({ lifecycle });
      // Asked twice: the second Cancel changes nothing that was written.
      await cancel();
      expect(await stored()).toMatchObject({ lifecycle });
      expect(trace().split("route click Codex task 1 turn 1")).toHaveLength(
        clicks + 1,
      );
      await h.settled("thread", "completed");
      await nextTurnRuns();
    },
  );

  it("takes a Cancel of a page's own work without spending the next turn's epoch", async () => {
    world.pageEpochs = 40;
    const { h, cancel, nextTurnRuns } = await product();
    // A page no Route B turn was admitted on: a Browser task's.
    const made = await h.run({ kind: "task.create-chatgpt" });
    const taskId = made.ok ? made.selectedTaskId! : "";
    await h.event("ChatGPT task 1", "onTaskActivityChanged", "running");
    await expect
      .poll(
        () =>
          h.tasks.taskOwner.state!.tasks.find((task) => task.taskId === taskId)
            ?.lifecycle,
      )
      .toBe("running");
    await expect(h.run({ kind: "task.cancel", taskId })).resolves.toMatchObject(
      { ok: true },
    );
    expect(trace()).toContain("route click ChatGPT task 1 epoch 40");
    // A thread's page that ran a turn clicks nothing for work of its own.
    await h.turn("thread");
    await h.settled("thread", "completed");
    await h.event("Codex task 1", "onTaskActivityChanged", "running");
    await expect(cancel()).resolves.toMatchObject({
      ok: false,
      error: "TASK_CANCEL_PAGE_CHANGED",
    });
    expect(trace()).not.toContain("route click Codex task");
    await nextTurnRuns();
  });

  it("holds Quit until Go wrote the end of the running turn", async () => {
    const { h, stored } = await product();
    await h.turn("thread");
    h.tasks.stopTaskAdmission();
    let sealed = false;
    const quit = h.tasks
      .closeLiveTaskSaves(Date.now() + 5_000)
      .then(() => (sealed = true));
    await new Promise((resolve) => setTimeout(resolve, 100));
    expect(sealed).toBe(false);
    await h.settled("thread", "completed");
    await quit;
    expect(await stored()).toMatchObject({
      lifecycle: "idle",
      turnInFlight: false,
    });
  });
});
