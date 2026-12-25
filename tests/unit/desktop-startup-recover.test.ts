import { afterEach, describe, expect, it, vi } from "vitest";
import {
  recoverChat,
  recoverEngineContext,
  recoverEngineRecords,
} from "../../apps/desktop/boot/recover";

// The order of startup's recovery over scripted owners: each step, and each
// point where a Quit can end startup, is recorded as it is reached. No core,
// window or route exists here.

// The order is that of a model route that is on; the switch is off in a build.
const modelRoute = vi.hoisted(() => ({ on: true }));
vi.mock("../../apps/desktop/host/features", async (original) => ({
  ...(await original<typeof import("../../apps/desktop/host/features")>()),
  get FAROL_MODEL_ENABLED() {
    return modelRoute.on;
  },
}));
afterEach(() => {
  modelRoute.on = true;
});

type Args = Parameters<typeof recoverChat>;

const retained = "https://chat.example/c/retained";

function setup({
  url = retained as string | null,
  fail = "",
}: { url?: string | null; fail?: string } = {}) {
  const log: string[] = [];
  const routes: { initialUrl: string }[] = [];
  const step = (name: string) => {
    log.push(name);
    if (name === fail) throw new Error("STEP_FAILED");
  };
  const later =
    <T>(name: string, value: T) =>
    async () => {
      step(name);
      return value;
    };
  const set = (name: string) => ({ set: () => step(name) });
  const base = {
    cells: {
      chat: {
        homeUrl: { get: () => "https://chat.example/" },
        e2eOrigin: { get: () => null },
        route: set("route.publish"),
      },
      recovery: {
        task: set("task.publish"),
        observationPersisted: set("observation.publish"),
        deepTests: set("deeptests.publish"),
        deepTestsReady: set("deeptests.ready"),
      },
      view: { window: { get: () => null } },
      signIn: {},
    },
    environment: { runtimeEnvironment: "preview" },
    embeddedBrowserEnabled: () => false,
  };
  const done = {
    operationLedger: {
      recover: async (deep: boolean, fresh: boolean) => {
        step(`ledger.recover deep=${deep} fresh=${fresh}`);
        return { status: "done", value: [{ result: {} }] };
      },
    },
    chatGptJournalObservation: () => ({}),
    preparedTasks: { recover: later("prepared.recover", undefined) },
    retainedConversation: { recover: later("retained.recover", url) },
    createManagedChatGptRoute: (options: { initialUrl: string }) => {
      step("route.create");
      routes.push(options);
      return {};
    },
    chatGptWindowPresentationOption: () => ({}),
    initializeLiveTaskState: later("tasks.live", undefined),
    recoverProductAgentExpiry: later("agent.expiry", undefined),
    contextHost: {
      fenceRecorded: later("context.fence", false),
      leaveContextStore: () => step("context.leave"),
      initializeCodexContextController: later("context.controller", undefined),
      reconcileContextAfterRestart: later("context.reconcile", undefined),
      initializeRouteBRuntime: later("routeb.runtime", undefined),
    },
    bridge: { initializeCallerRelay: later("relay.initialize", undefined) },
  };
  const configuration = {
    custody: later("custody.settle", undefined),
    recordChatGptObservation: later("observation.record", { ok: true }),
  };
  const args: Args = [
    base as unknown as Args[0],
    done as unknown as Args[1],
    { freshStartup: true } as Args[2],
    configuration as unknown as Args[3],
    () => step("proceed"),
  ];
  const run = () => recoverChat(...args);
  return { log, routes, args, run };
}

const records = [
  "custody.settle",
  "proceed",
  "ledger.recover deep=false fresh=true",
  "task.publish",
  "observation.record",
  "observation.publish",
  "proceed",
  "ledger.recover deep=true fresh=true",
  "deeptests.publish",
  "deeptests.ready",
  "proceed",
  "prepared.recover",
  "proceed",
  "retained.recover",
  "proceed",
];
const route = ["route.create", "route.publish"];
const owners = [
  "tasks.live",
  "proceed",
  "agent.expiry",
  "proceed",
  "context.controller",
  "proceed",
  "context.reconcile",
  "proceed",
  "relay.initialize",
  "proceed",
  "routeb.runtime",
];

describe("startup recovery", () => {
  it("reads the records, opens the route, then starts the owners", async () => {
    const { log, routes, run } = setup();
    await run();
    expect(log).toEqual([...records, ...route, ...owners]);
    expect(routes).toEqual([expect.objectContaining({ initialUrl: retained })]);
  });

  it("gives a later engine its own steps and none of the run's", async () => {
    const { log, args } = setup();
    const [base, done, admission, configuration, proceed] = args;
    // The later engine's own reads stand in for the two of the first.
    const reads = {
      ledger: {
        recover: async (deep: boolean) => {
          log.push(`later.ledger deep=${deep}`);
          return { status: "done" as const, value: [] };
        },
      },
      conversation: {
        recover: async () => {
          log.push("later.conversation");
          return null;
        },
      },
    };
    await expect(
      recoverEngineRecords(
        base,
        done,
        reads,
        admission,
        configuration,
        proceed,
      ),
    ).resolves.toBeNull();
    await recoverEngineContext(done, proceed);
    expect(log).toEqual([
      "custody.settle",
      "proceed",
      "later.ledger deep=false",
      "task.publish",
      "proceed",
      "later.ledger deep=true",
      "deeptests.publish",
      "deeptests.ready",
      "proceed",
      "prepared.recover",
      "proceed",
      "later.conversation",
      "proceed",
      "context.controller",
      "proceed",
      "context.reconcile",
      "proceed",
    ]);
  });

  it("starts nothing of the model route while it is off, in any engine", async () => {
    modelRoute.on = false;
    const { log, args, run } = setup();
    await run();
    expect(log).toEqual([
      ...records,
      ...route,
      ...owners.slice(0, owners.indexOf("context.controller")),
      "context.fence",
      "proceed",
      "context.leave",
    ]);
    log.length = 0;
    const [, done, , , proceed] = args;
    await recoverEngineContext(done, proceed);
    expect(log).toEqual(["context.fence", "proceed", "context.leave"]);
  });

  // A wait of the recovery can end after its engine was given up on, and then
  // another one may be there.
  it.each([
    ["custody.settle", []],
    ["ledger.recover deep=false fresh=true", []],
    ["observation.record", ["task.publish"]],
    ["ledger.recover deep=true fresh=true", ["task.publish", "observation"]],
  ])("publishes nothing after it was given up on at %s", async (at, before) => {
    const { log, args } = setup();
    const [base, done, admission, configuration, proceed] = args;
    await expect(
      recoverEngineRecords(
        base,
        done,
        {
          ledger: done.operationLedger,
          conversation: done.retainedConversation,
        },
        admission,
        configuration,
        proceed,
        () => {
          if (log.includes(at)) throw new Error("GIVEN_UP");
        },
      ),
    ).rejects.toThrow("GIVEN_UP");
    expect(log.filter((step) => step !== "proceed").at(-1)).toBe(at);
    expect(
      log
        .filter((step) => step.includes("publish"))
        .map((step) => step.replace("observation.publish", "observation")),
    ).toEqual(before);
  });

  it("opens the route at home when nothing is retained", async () => {
    const { routes, run } = setup({ url: null });
    await run();
    expect(routes[0]?.initialUrl).toBe("https://chat.example/");
  });

  it.each([
    ["tasks.live", "task-state"],
    ["agent.expiry", "task-state"],
    ["context.controller", "context"],
    ["context.reconcile", "context"],
    ["relay.initialize", "context"],
    ["routeb.runtime", "context"],
  ])("ends at a failed %s under its boundary", async (fail, phase) => {
    const { log, run } = setup({ fail });
    await expect(run()).rejects.toMatchObject({ phase });
    expect(log.at(-1)).toBe(fail);
  });
});
