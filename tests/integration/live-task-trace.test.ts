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
import { spawnCore, type Client } from "../../apps/desktop/bridge/client";
import { TaskRegistryBridge } from "../../apps/desktop/bridge/registry";

// The order of effects of the task state, as the assembled owners run it: what
// reaches the live-task file, the cross-process lease, the window and a task's
// route. It drives only what `assembleTasks` hands main. The registry and its
// file are the Go owner's, played here by the tests' fake of it; the last
// suite runs the same composition over the real Go registry.

const world = vi.hoisted(() => ({
  lines: [] as string[],
  ids: new Map<string, string>(),
  root: "",
  renameFails: false,
  // The registry's file of each root.
  files: new Map<string, import("../support/tasks").TestRegistry["held"]>(),
  lease: "free" as "free" | "busy" | "lost",
  click: "cancelled" as string,
  holdClick: null as Promise<void> | null,
  holdSave: null as Promise<void> | null,
  routes: [] as Array<{ name: string; options: Record<string, unknown> }>,
  // The page-turn number of every route.
  pageEpochs: 0,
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

// The admission lease the registry's writes are fenced with, over the
// scripted world.
const admissionLease = (..._inputs: unknown[]) => ({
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
});

vi.mock("../../src/apps/desktop/chatgpt/route", () => ({
  ChatGptRoute: class {
    private readonly name: string;
    constructor(options: Record<string, unknown>) {
      this.name = String(options.title).split(" · ")[0]!;
      world.routes.push({ name: this.name, options });
      world.log(`route new ${this.name}`);
    }
    pageTurnEpoch() {
      return world.pageEpochs;
    }
    holdSend() {
      return () => undefined;
    }
    setTitle(title: string) {
      world.log(`route title ${title}`);
    }
    async cancelActiveTask(epoch?: number) {
      world.log(`route click ${this.name} epoch ${epoch}`);
      if (world.holdClick) await world.holdClick;
      return world.click;
    }
    async open() {
      world.log(`route open ${this.name}`);
      return { status: "opened" };
    }
    dispose() {
      world.log(`route dispose ${this.name}`);
    }
  },
}));

// Go's context owner is scripted: it holds a context for the tasks named in
// `world.contexts` and shows it at a start.
vi.mock("../../apps/desktop/provider/context", async (original) => ({
  ...(await original<typeof import("../../apps/desktop/provider/context")>()),
  createCodexContextController: (options: {
    onContextView: (taskId: string, context: unknown) => Promise<void>;
  }) => {
    world.contextChanged = options.onContextView;
    return {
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
      delete: async () => "deleted",
    };
  },
}));

import { createPromotionFence } from "../support/fence";
import {
  assembleTasks,
  type TaskAssemblyPorts,
} from "../../apps/desktop/task/assembly";
import { fakeRegistry, TestRegistry } from "../support/tasks";

function summary(task: Record<string, unknown>) {
  const context = task.context as { phase: string } | null | undefined;
  return [
    String(task.label).replace(" task ", ""),
    task.lifecycle,
    task.pinned ? "pinned" : "",
    context ? `context=${context.phase}` : "",
    typeof task.conversationUrl === "string" ? "url" : "",
  ]
    .filter(Boolean)
    .join(":");
}
const buildId = "5".repeat(64);
const roots: string[] = [];

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date("2026-09-20T12:00:00.000Z"));
  Object.assign(world, {
    lines: [],
    ids: new Map(),
    renameFails: false,
    files: new Map(),
    lease: "free",
    click: "cancelled",
    holdClick: null,
    holdSave: null,
    routes: [],
    pageEpochs: 0,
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

function main(root: string, real?: TaskRegistryBridge) {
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
      if (world.holdSave) await world.holdSave;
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
      });
      world.log(
        `file commit live-tasks r${stored.revision} ` +
          stored.tasks.map((task) => summary(task)).join(" "),
      );
    },
  });
  const ports = {
    desktopGoCore: () => ({ liveTasks: real ?? go }),
    env: {},
    demoMode: false,
    expectedTasks: [],
    agentChanged: () => undefined,
    contextOwnerId: "owner",
    contextProviderProfileId: "profile",
    contextModel: "model",
    agentInputs: () => "/nonexistent/product-agent-inputs",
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
    desktopAdmission: () => ({
      closed: () => false,
      engineDown: () => false,
      hurry: () => () => undefined,
    }),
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
      await tasks.taskOwner.cancelled("idle probe", "cancelled");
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
    idle,
    run,
    start,
    context,
    event,
  };
}

function temporaryRoot(): string {
  const root = sync.mkdtempSync(path.join(os.tmpdir(), "farol-trace-"));
  roots.push(root);
  world.root = root;
  return root;
}

const trace = () => world.lines.join("\n");

describe("the order of effects of the task state", () => {
  it("holds through commands, route events and writes", async () => {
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

    // A page that ends while its Cancel's click is out.
    const second = await h.run({ kind: "task.create-chatgpt" });
    const other = second.ok ? second.selectedTaskId! : "";
    await h.event("ChatGPT task 1", "onTaskActivityChanged", "running");
    world.click = "cancelled";
    let released!: () => void;
    world.holdClick = new Promise<void>((resolve) => (released = resolve));
    const cancelling = h.run({ kind: "task.cancel", taskId: other });
    // The click is out before the page's end is reported: an event of its own,
    // never in the tick of the request.
    await new Promise((resolve) => setImmediate(resolve));
    await h.event("ChatGPT task 1", "onTaskActivityChanged", "idle");
    released();
    world.holdClick = null;
    await cancelling;

    // Context writes: one change, and the restart's many in one save.
    await h.context(other, "quiescing");
    await h.context("nobody", "active");
    world.contexts.add(other).add(id);
    world.log("> reconcile");
    await h.tasks.contextHost.reconcileContextAfterRestart();
    await h.idle();

    // A promotion holds the lease, or the lease is lost under the write.
    for (const lease of ["busy", "lost"] as const) {
      world.lease = lease;
      world.log(`= lease ${lease}`);
      await h.run({ kind: "task.create-chatgpt" });
    }
    world.lease = "free";

    // Saves that fail.
    world.renameFails = true;
    world.log("= save fails");
    await h.run({ kind: "task.create-chatgpt" });
    await h.run({ kind: "task.rename", taskId: id, label: "Lost" });
    await h.run({ kind: "task.pin", taskId: id, pinned: false });
    await h.run({ kind: "task.close", taskId: id });
    await h.context(id, "validated");
    await h.event(
      "ChatGPT task 1",
      "onConversationChanged",
      "https://chatgpt.com/c/three",
    );
    await h.event("ChatGPT task 1", "onTaskActivityChanged", "running");
    world.renameFails = false;
    world.log("= save works");

    await h.run({ kind: "task.close", taskId: id });
    await h.run({ kind: "task.close", taskId: id });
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
      > task.create-chatgpt 
      lease acquire
      file commit live-tasks r10 Renamed:completed:pinned:url ChatGPT1:idle
      lease release
      publish r10 Renamed:completed:pinned ChatGPT1:idle
      route new ChatGPT task 1
      select id2
      publish r10 Renamed:completed:pinned ChatGPT1:idle
      route open ChatGPT task 1
      surface ready
      < ok r10
      > onTaskActivityChanged ChatGPT task 1 running
      file commit live-tasks r11 Renamed:completed:pinned:url ChatGPT1:running
      publish r11 Renamed:completed:pinned ChatGPT1:running
      > task.cancel id2
      route click ChatGPT task 1 epoch 0
      > onTaskActivityChanged ChatGPT task 1 idle
      file commit live-tasks r12 Renamed:completed:pinned:url ChatGPT1:completed
      publish r12 Renamed:completed:pinned ChatGPT1:completed
      file commit live-tasks r13 Renamed:completed:pinned:url ChatGPT1:cancelled
      publish r13 Renamed:completed:pinned ChatGPT1:cancelled
      < ok r13
      > context id2 quiescing
      file commit live-tasks r14 Renamed:completed:pinned:url ChatGPT1:cancelled:context=quiescing
      publish r14 Renamed:completed:pinned ChatGPT1:cancelled:context=quiescing
      publish r14 Renamed:completed:pinned ChatGPT1:cancelled:context=quiescing
      < context ok
      > context nobody active
      < context ok
      > reconcile
      file commit live-tasks r15 Renamed:completed:pinned:context=active:url ChatGPT1:cancelled:context=quiescing
      publish r15 Renamed:completed:pinned:context=active ChatGPT1:cancelled:context=quiescing
      file commit live-tasks r16 Renamed:completed:pinned:context=active:url ChatGPT1:cancelled:context=active
      publish r16 Renamed:completed:pinned:context=active ChatGPT1:cancelled:context=active
      publish r16 Renamed:completed:pinned:context=active ChatGPT1:cancelled:context=active
      = lease busy
      > task.create-chatgpt 
      lease busy
      < TASK_ROUTE_UNAVAILABLE r16
      = lease lost
      > task.create-chatgpt 
      lease acquire
      lease release
      < TASK_ROUTE_UNAVAILABLE r16
      = save fails
      > task.create-chatgpt 
      lease acquire
      file commit FAILED live-tasks
      lease release
      < TASK_STATE_UNAVAILABLE r16
      > task.rename id1
      file commit FAILED live-tasks
      < TASK_STATE_UNAVAILABLE r16
      > task.pin id1
      file commit FAILED live-tasks
      < TASK_STATE_UNAVAILABLE r16
      > task.close id1
      file commit FAILED live-tasks
      < TASK_STATE_UNAVAILABLE r16
      > context id1 validated
      file commit FAILED live-tasks
      < context ok
      > onConversationChanged ChatGPT task 1 https://chatgpt.com/c/three
      file commit FAILED live-tasks
      publish r17 Renamed:completed:pinned:context=active ChatGPT1:outcome_unknown:context=active
      > onTaskActivityChanged ChatGPT task 1 running
      file commit FAILED live-tasks
      = save works
      > task.close id1
      file commit live-tasks r17 ChatGPT1:cancelled:context=active
      publish r18 ChatGPT1:outcome_unknown:context=active
      route dispose ChatGPT task 1
      select id2
      publish r18 ChatGPT1:outcome_unknown:context=active
      < ok r18
      > task.close id1
      < TASK_NOT_FOUND r18
      > task.rename gone
      < TASK_NOT_FOUND r18
      > task.pin gone
      < TASK_NOT_FOUND r18"
    `);
  });

  it("holds through a restart, a Cancel whose save fails and Quit", async () => {
    const root = temporaryRoot();
    const before = main(root);
    await before.start();
    const first = await before.run({ kind: "task.create-chatgpt" });
    const id = first.ok ? first.selectedTaskId! : "";
    await before.event("ChatGPT task 1", "onTaskActivityChanged", "running");
    const second = await before.run({ kind: "task.create-chatgpt" });
    const other = second.ok ? second.selectedTaskId! : "";

    world.log("= restart");
    const h = main(root);
    await h.start();

    // Quit while a page works: it waits for what the closed page reports.
    await h.event("ChatGPT task 1", "onTaskActivityChanged", "running");
    world.log("> quit");
    const quit = h.tasks.closeLiveTaskSaves(Date.now() + 5_000).then(
      () => world.log("< quit sealed"),
      (error: Error) => world.log(`< quit ${error.message}`),
    );
    await h.event(
      "ChatGPT task 1",
      "onClosed",
      "https://chatgpt.com/c/one",
      true,
    );
    await quit;
    // N58: what arrives after the file is sealed is not written.
    await h.event(
      "ChatGPT task 2",
      "onConversationChanged",
      "https://chatgpt.com/c/late",
    );
    await h.context(id, "active");
    await h.run({ kind: "task.rename", taskId: other, label: "Late" });

    world.log("= restart");
    const next = main(root);
    await next.start();
    await next.event("ChatGPT task 2", "onTaskActivityChanged", "running");
    world.renameFails = true;
    world.click = "cancelled";
    await next.run({ kind: "task.cancel", taskId: other });
    await next.run({ kind: "task.cancel", taskId: other });
    await next.run({ kind: "task.create-chatgpt" });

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
      > onTaskActivityChanged ChatGPT task 1 running
      file commit live-tasks r2 ChatGPT1:running
      publish r2 ChatGPT1:running
      > task.create-chatgpt 
      lease acquire
      file commit live-tasks r3 ChatGPT1:running ChatGPT2:idle
      lease release
      publish r3 ChatGPT1:running ChatGPT2:idle
      route new ChatGPT task 2
      select id2
      publish r3 ChatGPT1:running ChatGPT2:idle
      route open ChatGPT task 2
      surface ready
      < ok r3
      = restart
      file commit live-tasks r4 ChatGPT1:outcome_unknown ChatGPT2:idle
      route new ChatGPT task 1
      route new ChatGPT task 2
      select id1
      publish r4 ChatGPT1:outcome_unknown ChatGPT2:idle
      > onTaskActivityChanged ChatGPT task 1 running
      file commit live-tasks r5 ChatGPT1:running ChatGPT2:idle
      publish r5 ChatGPT1:running ChatGPT2:idle
      > quit
      > onClosed ChatGPT task 1 https://chatgpt.com/c/one true
      file commit live-tasks r5 ChatGPT1:running:url ChatGPT2:idle
      file commit live-tasks r6 ChatGPT1:outcome_unknown:url ChatGPT2:idle
      publish r6 ChatGPT1:outcome_unknown ChatGPT2:idle
      < quit sealed
      > onConversationChanged ChatGPT task 2 https://chatgpt.com/c/late
      publish r7 ChatGPT1:outcome_unknown ChatGPT2:outcome_unknown
      publish r7 ChatGPT1:outcome_unknown ChatGPT2:outcome_unknown
      > context id1 active
      < context ok
      > task.rename id2
      < TASK_STATE_UNAVAILABLE r7
      = restart
      route new ChatGPT task 1
      route new ChatGPT task 2
      select id1
      publish r6 ChatGPT1:outcome_unknown ChatGPT2:idle
      > onTaskActivityChanged ChatGPT task 2 running
      file commit live-tasks r7 ChatGPT1:outcome_unknown:url ChatGPT2:running
      publish r7 ChatGPT1:outcome_unknown ChatGPT2:running
      > task.cancel id2
      route click ChatGPT task 2 epoch 0
      file commit FAILED live-tasks
      publish r8 ChatGPT1:outcome_unknown ChatGPT2:outcome_unknown
      < ok r8
      > task.cancel id2
      file commit FAILED live-tasks
      < TASK_STATE_UNAVAILABLE r8
      > task.create-chatgpt 
      lease acquire
      file commit FAILED live-tasks
      lease release
      < TASK_STATE_UNAVAILABLE r8"
    `);
  });

  it("holds when Quit finds the last save failed, or gives up on it", async () => {
    const h = main(temporaryRoot());
    await h.start();
    await h.run({ kind: "task.create-chatgpt" });
    await h.event("ChatGPT task 1", "onTaskActivityChanged", "running");
    world.renameFails = true;
    await h.event("ChatGPT task 1", "onTaskActivityChanged", "idle");
    await h.tasks.closeLiveTaskSaves(Date.now() + 5_000).then(
      () => world.log("< quit sealed"),
      (error: Error) => world.log(`< quit ${error.message}`),
    );

    world.log("= restart");
    world.renameFails = false;
    const next = main(temporaryRoot());
    await next.start();
    await next.run({ kind: "task.create-chatgpt" });
    // A save that does not end: Quit stops waiting at its deadline.
    let saved!: () => void;
    world.holdSave = new Promise<void>((resolve) => (saved = resolve));
    const reported = next.event(
      "ChatGPT task 1",
      "onTaskActivityChanged",
      "running",
    );
    await next.tasks.closeLiveTaskSaves(Date.now() + 50).then(
      () => world.log("< quit sealed"),
      (error: Error) => world.log(`< quit ${error.message}`),
    );
    saved();
    await reported;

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
      > onTaskActivityChanged ChatGPT task 1 running
      file commit live-tasks r2 ChatGPT1:running
      publish r2 ChatGPT1:running
      > onTaskActivityChanged ChatGPT task 1 idle
      file commit FAILED live-tasks
      publish r3 ChatGPT1:outcome_unknown
      file commit FAILED live-tasks
      < quit LIVE_TASK_SAVE_FAILED
      = restart
      publish r0 
      > task.create-chatgpt 
      lease acquire
      file commit live-tasks r1 ChatGPT1:idle
      lease release
      publish r1 ChatGPT1:idle
      route new ChatGPT task 1
      select id2
      publish r1 ChatGPT1:idle
      route open ChatGPT task 1
      surface ready
      < ok r1
      > onTaskActivityChanged ChatGPT task 1 running
      < quit LIVE_TASK_SAVE_UNCONFIRMED
      file commit live-tasks r2 ChatGPT1:running
      publish r2 ChatGPT1:running"
    `);
  });
});

describe("the assembled owners over the Go registry", () => {
  let directory = "";
  let executable = "";
  let states = 0;
  const open: Client[] = [];
  beforeAll(() => {
    directory = sync.realpathSync(
      sync.mkdtempSync(path.join(os.tmpdir(), "farol-product-tasks-")),
    );
    executable = path.join(directory, "task-registry");
    execFileSync(
      "go",
      ["build", "-o", executable, "./tests/fixtures/task-registry"],
      { cwd: process.cwd() },
    );
  }, 300_000);
  afterAll(() => sync.rmSync(directory, { recursive: true, force: true }));
  afterEach(async () => {
    for (const client of open.splice(0)) await client.closeAndObserve();
  });

  async function product() {
    const client = await spawnCore(
      executable,
      "profile",
      "task-registry-peer",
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
    const h = main(temporaryRoot(), registry);
    await h.start();
    return { h, registry };
  }

  it.each([
    ["cancelled", "ok", "cancelled"],
    ["page_changed", "TASK_CANCEL_PAGE_CHANGED", "running"],
    ["not_running", "TASK_NOT_RUNNING", "running"],
    ["outcome_unknown", "TASK_CANCEL_FAILED", "outcome_unknown"],
  ] as const)(
    "stops the page's own work, answered %s, and stores what became of it",
    async (click, answer, lifecycle) => {
      world.pageEpochs = 40;
      world.click = click;
      const { h, registry } = await product();
      const made = await h.run({ kind: "task.create-chatgpt" });
      const taskId = made.ok ? made.selectedTaskId! : "";
      const shown = () =>
        h.tasks.taskOwner.state!.tasks.find((task) => task.taskId === taskId);
      await h.event("ChatGPT task 1", "onTaskActivityChanged", "running");
      await expect.poll(() => shown()?.lifecycle).toBe("running");
      const cancelled = await h.run({ kind: "task.cancel", taskId });
      expect(cancelled.ok ? "ok" : cancelled.error).toBe(answer);
      expect(trace()).toContain("route click ChatGPT task 1 epoch 40");
      expect(shown()).toMatchObject({ lifecycle });
      const read = await registry.read();
      if (read.status !== "done") throw new Error(read.code);
      expect(read.value.tasks).toMatchObject([{ taskId, lifecycle }]);
    },
  );
});
