// The page side of a turn whose owner is elsewhere: one grant for each press,
// one report for each grant, and a Stop that proves nothing until both are
// done. The page and the owner are scripted; nothing here is evidence about
// ChatGPT or about the Go service.
import { afterEach, describe, expect, it, vi } from "vitest";

vi.mock("electron", () => ({
  BrowserWindow: class {},
  session: { fromPartition: vi.fn() },
  systemPreferences: {
    askForMediaAccess: vi.fn(),
    getMediaAccessStatus: vi.fn(),
  },
}));

import {
  ChatGptRoute,
  type ChatGptTaskObserver,
} from "../../src/apps/desktop/chatgpt/route";
import type {
  SendActivation,
  SendGrant,
  TaskCancelOutcome,
} from "../../apps/desktop/chat/conversation";
import type { RouteTurnCallbacks } from "../../apps/desktop/bridge/route";
import {
  remoteOwner,
  type RouteTurnLink,
} from "../../apps/desktop/provider/remote";

const HOME = "https://chatgpt.com/";
const CONVERSATION = "https://chatgpt.com/c/turn-0000-aaaa";

const answered = {
  assistantCount: 1,
  assistantCharacters: 4,
  assistantText: "Done",
  userCount: 1,
  turnUserId: "user-current",
  turnAssistantId: "assistant-current",
  busy: false,
  sendVisible: true,
  signInVisible: false,
  errorVisible: false,
};
const working = { ...answered, busy: true, sendVisible: false };
const prepared = {
  ready: true,
  baselineAssistantCount: 0,
  baselineUserCount: 0,
  baselineMessageIds: [],
};

// What the page does when a Send script reaches it.
type Press =
  "pressed" | "nothing" | "declined" | "lost" | "unreadable" | "never";

// `throws` is thrown by the call itself, `rejects` by its promise.
type Permit = "go" | "refused" | "lost" | "rejects" | "throws";
type Taken = "taken" | "not taken" | "rejects" | "throws";

function gate() {
  let open!: () => void;
  const closed = new Promise<void>((resolve) => {
    open = resolve;
  });
  return { open, closed };
}

type Script = Readonly<{
  presses?: readonly Press[];
  // The answer to the k-th ask; `go` past the end.
  permits?: readonly Permit[];
  reports?: readonly Taken[];
  // Held before an ask or a report answers.
  asking?: Promise<void>;
  reporting?: Promise<void>;
  url?: string;
  working?: boolean;
  onProbe?: () => void;
  onBind?: () => void;
}>;

function harness(script: Script = {}) {
  const trace: string[] = [];
  const presses = [...(script.presses ?? ["pressed" as const])];
  const permits = [...(script.permits ?? [])];
  const reports = [...(script.reports ?? [])];
  const reported: SendActivation[] = [];
  const route = new ChatGptRoute({
    homeUrl: HOME,
    initialUrl: script.url ?? HOME,
    e2eOrigin: null,
    parent: () => null,
    taskPollMs: 1,
  });
  vi.spyOn(route, "open").mockResolvedValue({ status: "opened" });
  Reflect.set(route, "load", "loaded");
  Reflect.set(route, "routeWindow", {
    isDestroyed: () => false,
    webContents: {
      isDestroyed: () => false,
      getURL: () => script.url ?? HOME,
      executeJavaScript: async (code: string) => {
        if (code.includes("return { composerVisible: composer, signInVisible:"))
          return { composerVisible: true, signInVisible: false };
        if (code.includes("stop.click()")) {
          trace.push("stop");
          return { activated: true };
        }
        if (code.includes("bound: true")) {
          trace.push("bind");
          script.onBind?.();
          return { bound: true, path: CONVERSATION };
        }
        if (code.includes("const running = [")) return { running: false };
        if (code.includes("preparationStartedAt")) return prepared;
        if (code.includes("send.click()")) {
          trace.push("press");
          switch (presses.shift() ?? "nothing") {
            case "pressed":
              return { activated: true };
            case "nothing":
              return { activated: false };
            case "declined":
              return { navigated: true };
            case "lost":
              throw new Error("ANSWER_LOST");
            case "unreadable":
              return {};
            case "never":
              return new Promise(() => undefined);
          }
        }
        if (code.includes("CHATGPT_PUBLIC_USER_AMBIGUOUS")) {
          script.onProbe?.();
          return script.working ? working : answered;
        }
        return true;
      },
    },
  });
  const report = (activation: SendActivation): Promise<boolean> => {
    reported.push(activation);
    trace.push(`report:${activation}`);
    const taken = reports.shift() ?? "taken";
    if (taken === "throws") throw new Error("REPORT_THREW");
    return (async () => {
      await script.reporting;
      if (taken === "rejects") throw new Error("REPORT_LOST");
      return taken === "taken";
    })();
  };
  const grant: SendGrant = {
    ask: () => {
      trace.push("ask");
      if (permits[0] === "throws") {
        permits.shift();
        throw new Error("ASK_THREW");
      }
      return (async () => {
        await script.asking;
        const permit = permits.shift() ?? "go";
        if (permit === "rejects" || permit === "throws") {
          throw new Error("ASK_LOST");
        }
        trace.push(`answer:${permit}`);
        return permit === "go" ? { kind: permit, report } : { kind: permit };
      })();
    },
  };
  const run = async (observer: ChatGptTaskObserver = {}) => {
    const { state, code } = await route.runReadonlyTask("hello", [], {
      grant,
      ...observer,
    });
    trace.push("returned");
    return { state, code };
  };
  const cancel = (
    ...args: Parameters<ChatGptRoute["cancelActiveTask"]>
  ): Promise<TaskCancelOutcome> =>
    route.cancelActiveTask(...args).then((outcome) => {
      trace.push(`cancel:${outcome}`);
      return outcome;
    });
  return { route, trace, reported, grant, run, cancel };
}

const completed = { state: "completed", code: null };
const unsent = {
  state: "failed_before_submit",
  code: "CHATGPT_SUBMIT_UNAVAILABLE",
};
const unknown = { state: "outcome_unknown", code: "CHATGPT_TASK_ERROR" };
const cancelled = {
  state: "failed_before_submit",
  code: "CHATGPT_TASK_CANCELLED",
};

const count = (trace: readonly string[], call: string) =>
  trace.filter((entry) => entry === call).length;

describe("a Send pressed by grant", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("asks in the step of the intent, presses once and reports before it returns", async () => {
    const h = harness();
    const result = await h.run({
      onDispatchIntent: () => {
        h.trace.push("intent");
      },
      beforeSend: () => {
        h.trace.push("gate");
        return true;
      },
    });
    expect(result).toEqual(completed);
    expect(h.trace).toEqual([
      "intent",
      "ask",
      "answer:go",
      "gate",
      "press",
      "report:pressed",
      "returned",
    ]);
  });

  it("asks again for each press and reports the earlier one first", async () => {
    const h = harness({ presses: ["nothing", "pressed"] });
    expect(await h.run()).toEqual(completed);
    expect(h.trace).toEqual([
      "ask",
      "answer:go",
      "press",
      "report:nothing",
      "ask",
      "answer:go",
      "press",
      "report:pressed",
      "returned",
    ]);
  });

  it.each([
    ["refused", unsent],
    ["lost", unknown],
    ["rejects", unknown],
    ["throws", unknown],
  ] as const)("presses nothing when the ask is %s", async (permit, result) => {
    const h = harness({ permits: [permit] });
    expect(await h.run()).toEqual(result);
    expect(count(h.trace, "press")).toBe(0);
    expect(h.reported).toEqual([]);
  });

  it.each([
    ["refused", unsent],
    ["lost", unknown],
  ] as const)(
    "presses no more when a second ask is %s",
    async (permit, result) => {
      const h = harness({ presses: ["nothing"], permits: ["go", permit] });
      expect(await h.run()).toEqual(result);
      expect(count(h.trace, "press")).toBe(1);
      expect(h.reported).toEqual(["nothing"]);
    },
  );

  it("presses nothing on a grant that arrives past the submit window", async () => {
    const asking = gate();
    const h = harness({ asking: asking.closed });
    const running = h.run();
    await vi.waitFor(() => expect(h.trace).toContain("ask"));
    const read = performance.now.bind(performance);
    vi.spyOn(performance, "now").mockImplementation(() => read() + 6_000);
    asking.open();
    expect(await running).toEqual(unsent);
    expect(count(h.trace, "press")).toBe(0);
    expect(h.reported).toEqual(["withheld"]);
  });

  it.each([
    ["denies", (): boolean => false, unsent],
    [
      "fails",
      (): boolean => {
        throw new Error("GATE_FAILED");
      },
      unsent,
    ],
  ] as const)(
    "reports an unused grant when the last gate %s",
    async (_name, beforeSend, result) => {
      const h = harness();
      expect(await h.run({ beforeSend })).toEqual(result);
      expect(count(h.trace, "press")).toBe(0);
      expect(h.reported).toEqual(["withheld"]);
    },
  );

  it.each([
    [
      "declined",
      "declined",
      {
        state: "failed_before_submit",
        code: "CHATGPT_TASK_NAVIGATED_BEFORE_SUBMIT",
      },
    ],
    ["lost", "lost", unknown],
    ["unreadable", "unreadable", unknown],
  ] as const)(
    "reports a press that is %s as %s",
    async (press, activation, result) => {
      const h = harness({ presses: [press] });
      expect(await h.run()).toEqual(result);
      expect(h.reported).toEqual([activation]);
    },
  );

  it("reports a press that never answers as lost", async () => {
    const h = harness({ presses: ["never"] });
    // The submit window passes while the Send script is out.
    const read = performance.now.bind(performance);
    const running = h.run({
      beforeSend: () => {
        vi.spyOn(performance, "now").mockImplementation(() => read() + 4_990);
        return true;
      },
    });
    expect(await running).toEqual(unknown);
    expect(h.reported).toEqual(["lost"]);
  });

  it.each(["not taken", "rejects"] as const)(
    "does not call a turn unsent when the report of a press that was none is %s",
    async (taken) => {
      const h = harness({ presses: ["declined"], reports: [taken] });
      expect(await h.run()).toEqual(unknown);
    },
  );

  it("presses nothing on a grant Go answers after its channel is lost", async () => {
    const done = <T>(value: T) => ({ status: "done", value }) as const;
    const answer = gate();
    const grant = vi.fn(async () => {
      await answer.closed;
      return done({ permit: "granted", grant: 1 } as const);
    });
    const report = vi.fn();
    let callbacks!: RouteTurnCallbacks;
    const owner = remoteOwner({
      connect: (heard) => {
        callbacks = heard;
        return {
          poll: async () => undefined,
          receive: async () => done({ turn: 1, round: 1, continuation: false }),
          admit: async () => done(null),
          begin: async () => done({ epoch: 1, admission: "task" }),
          start: async () => done({ epoch: 1 }),
          grant,
          report,
        } as unknown as RouteTurnLink;
      },
      desktop: {
        stop: async () => "cancelled",
        tasksChanged: () => undefined,
      },
    });
    await owner.receive({
      thread: "thread",
      identity: "turn",
      key: "a".repeat(64),
      binding: "b".repeat(64),
      mentions: [],
    });
    await owner.admit(1, "c".repeat(64));
    await owner.claim(1);
    const started = await owner.start(1);
    if (started.kind !== "started") throw new Error("FIXTURE_NOT_STARTED");

    const h = harness();
    const running = h.run({ grant: started.sends! });
    await vi.waitFor(() => expect(grant).toHaveBeenCalled());
    callbacks.lost();
    answer.open();
    expect(await running).toEqual(unknown);
    expect(count(h.trace, "press")).toBe(0);
    expect(report).not.toHaveBeenCalled();
  });

  it.each(["not taken", "rejects", "throws"] as const)(
    "keeps a completed turn whose report %s",
    async (taken) => {
      const h = harness({ reports: [taken] });
      expect(await h.run()).toEqual(completed);
    },
  );

  // The report of an unused grant leaves as the run ends.
  it.each([
    ["ask", { permits: ["throws"] }, {}],
    ["report", { reports: ["throws"] }, { beforeSend: () => false }],
  ] as const)(
    "starts the next page turn after a %s that throws",
    async (_name, script, observer) => {
      const h = harness({ ...script, presses: ["pressed", "pressed"] });
      expect(await h.run(observer)).toEqual(unknown);
      expect(await h.run()).toEqual(completed);
    },
  );
});

describe("a Stop of a turn that presses by grant", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("is cancelled before the ask, which is then never made", async () => {
    const h = harness();
    h.route.admitRouteBTurn();
    const result = await h.run({
      onDispatchIntent: async () => {
        await h.cancel();
      },
    });
    expect(result).toEqual(cancelled);
    expect(h.trace).toEqual(["cancel:cancelled", "returned"]);
  });

  // Between the ask and the press.
  async function stoppedWhileAsking(script: Script) {
    const asking = gate();
    const h = harness({ ...script, asking: asking.closed });
    h.route.admitRouteBTurn();
    const running = h.run();
    await vi.waitFor(() => expect(h.trace).toContain("ask"));
    const stopping = h.cancel();
    await new Promise((resolve) => setImmediate(resolve));
    // No answer yet: the Stop proves nothing.
    expect(h.trace).toEqual(["ask"]);
    asking.open();
    return { h, result: await running, outcome: await stopping };
  }

  it("is cancelled once the grant it left unused is reported", async () => {
    const { h, result, outcome } = await stoppedWhileAsking({});
    expect(outcome).toBe("cancelled");
    expect(result).toEqual(cancelled);
    expect(count(h.trace, "press")).toBe(0);
    expect(h.reported).toEqual(["withheld"]);
    expect(h.trace.indexOf("report:withheld")).toBeLessThan(
      h.trace.indexOf("cancel:cancelled"),
    );
  });

  // The Cancel keeps its hold until this Stop has answered, so the Send must not
  // wait for the hold's end: the submit window it has left is up to 5 seconds.
  it("is cancelled while its own hold keeps the granted Send back", async () => {
    const h = harness();
    h.route.admitRouteBTurn();
    const release = h.route.holdSend(h.route.pageTurnEpoch());
    const running = h.run();
    await vi.waitFor(() => expect(h.trace).toContain("answer:go"));
    await new Promise((resolve) => setImmediate(resolve));
    expect(h.trace).toEqual(["ask", "answer:go"]);
    const outcome = await h.cancel();
    release();
    expect(outcome).toBe("cancelled");
    expect(await running).toEqual(cancelled);
    expect(h.reported).toEqual(["withheld"]);
    expect(count(h.trace, "press")).toBe(0);
  }, 2_000);

  it("is cancelled when the ask it waited for is refused", async () => {
    const { outcome, h } = await stoppedWhileAsking({ permits: ["refused"] });
    expect(outcome).toBe("cancelled");
    expect(count(h.trace, "press")).toBe(0);
  });

  it.each([
    ["the ask is lost", { permits: ["lost"] }],
    ["the report is not taken", { reports: ["not taken"] }],
    ["the report is lost", { reports: ["rejects"] }],
    ["the report throws", { reports: ["throws"] }],
  ] as const)("is unknown when %s", async (_name, script) => {
    const { outcome, result, h } = await stoppedWhileAsking(script);
    expect(outcome).toBe("outcome_unknown");
    expect(result.state).toBe("outcome_unknown");
    expect(count(h.trace, "press")).toBe(0);
  });

  it("ends when its caller's bound ends", async () => {
    const h = harness({ asking: new Promise(() => undefined) });
    h.route.admitRouteBTurn();
    void h.run();
    await vi.waitFor(() => expect(h.trace).toContain("ask"));
    const bound = new AbortController();
    const stopping = h.cancel(undefined, bound.signal);
    bound.abort();
    expect(await stopping).toBe("outcome_unknown");
    expect(await h.cancel(undefined, bound.signal)).toBe("outcome_unknown");
  });

  it("is unknown when the grant stays open past one page call", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    try {
      const h = harness({ asking: new Promise(() => undefined) });
      h.route.admitRouteBTurn();
      void h.run();
      await vi.waitFor(() => expect(h.trace).toContain("ask"));
      const stopping = h.cancel();
      await vi.advanceTimersByTimeAsync(5_000);
      expect(await stopping).toBe("outcome_unknown");
    } finally {
      vi.useRealTimers();
    }
  });

  it("touches nothing after the press while the turn is not yet bound", async () => {
    const reporting = gate();
    const h = harness({ reporting: reporting.closed, url: CONVERSATION });
    h.route.admitRouteBTurn();
    const running = h.run();
    await vi.waitFor(() => expect(h.trace).toContain("report:pressed"));
    expect(await h.cancel()).toBe("not_yet_bound");
    expect(count(h.trace, "stop")).toBe(0);
    reporting.open();
    expect(await running).toEqual(completed);
  });

  // During the confirmation of a sent turn's Stop.
  async function stoppedWhileConfirming(script: Script) {
    let probes = 0;
    let stopping: Promise<TaskCancelOutcome> | null = null;
    const h = harness({
      ...script,
      url: CONVERSATION,
      working: true,
      onProbe: () => {
        if ((probes += 1) === 2) stopping = h.cancel();
      },
    });
    h.route.admitRouteBTurn();
    const result = await h.run();
    return { h, result, outcome: await stopping! };
  }

  it("is cancelled once the page shows the stop and the press is reported", async () => {
    const { h, result, outcome } = await stoppedWhileConfirming({});
    expect(outcome).toBe("cancelled");
    expect(result).toEqual(unknown);
    expect(h.reported).toEqual(["pressed"]);
    expect(count(h.trace, "press")).toBe(1);
  });

  it("is unknown when the owner did not take the press it confirmed", async () => {
    const { outcome } = await stoppedWhileConfirming({
      reports: ["not taken"],
    });
    expect(outcome).toBe("outcome_unknown");
  });

  it("sends no further click once nobody waits", async () => {
    const bound = new AbortController();
    let probes = 0;
    let stopping: Promise<TaskCancelOutcome> | null = null;
    const h = harness({
      url: CONVERSATION,
      working: true,
      onProbe: () => {
        if ((probes += 1) === 2) stopping = h.cancel(undefined, bound.signal);
      },
      // The caller gives up once the page is bound, before any click.
      onBind: () => bound.abort(),
    });
    h.route.admitRouteBTurn();
    // The turn runs on: the abandoned Stop never ends its observation.
    const read = performance.now.bind(performance);
    const running = h.run();
    await vi.waitFor(() => expect(stopping).not.toBeNull());
    expect(await stopping!).toBe("outcome_unknown");
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(count(h.trace, "bind")).toBe(1);
    expect(count(h.trace, "stop")).toBe(0);
    vi.spyOn(performance, "now").mockImplementation(() => read() + 3_600_000);
    await running;
  });
});

describe("the epoch a turn's owner gave it", () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  // Held before the Send, so a Stop that is accepted ends it locally.
  async function held(owner?: number) {
    const intent = gate();
    const h = harness();
    h.route.admitRouteBTurn(owner);
    const running = h.run({ onDispatchIntent: () => intent.closed });
    await new Promise((resolve) => setTimeout(resolve, 5));
    const page = h.route.pageTurnEpoch();
    return {
      h,
      page,
      async end() {
        intent.open();
        return running;
      },
    };
  }

  it("never matches a number of the other kind", async () => {
    const turn = await held(7);
    expect(turn.page).not.toBe(7);
    expect(await turn.h.cancel(7)).toBe("page_changed");
    expect(await turn.h.cancel({ owner: turn.page })).toBe("page_changed");
    expect(await turn.h.cancel({ owner: 6 })).toBe("page_changed");
    expect(await turn.h.cancel({ owner: 7 })).toBe("cancelled");
    expect(await turn.end()).toEqual(cancelled);
  });

  it("is not there for a turn admitted without one", async () => {
    const turn = await held();
    expect(await turn.h.cancel({ owner: turn.page })).toBe("page_changed");
    expect(await turn.h.cancel(turn.page)).toBe("cancelled");
    await turn.end();
  });

  it("leaves with the next page turn", async () => {
    const h = harness({ presses: ["pressed", "pressed"] });
    h.route.admitRouteBTurn(7);
    await h.run();
    // A turn no thread admitted: a summary on the same route.
    await h.run();
    expect(await h.cancel({ owner: 7 })).toBe("page_changed");
  });

  it("answers page_changed for an ended turn and clicks nothing", async () => {
    const h = harness();
    h.route.admitRouteBTurn(7);
    await h.run();
    expect(await h.cancel({ owner: 7 })).toBe("page_changed");
    expect(count(h.trace, "stop")).toBe(0);
  });
});
