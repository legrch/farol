// One turn of the page driver, step by step: what leaves for the page in which
// order, what a Cancel can still stop, how a throw is classified and what shape
// each result has. The page is a double that answers named scripts; nothing
// here is evidence about ChatGPT.
import { afterEach, describe, expect, it, vi } from "vitest";

const upload = vi.hoisted(() => vi.fn());

vi.mock("electron", () => ({
  BrowserWindow: class {},
  session: { fromPartition: vi.fn() },
  systemPreferences: {
    askForMediaAccess: vi.fn(),
    getMediaAccessStatus: vi.fn(),
  },
}));
vi.mock("../../apps/desktop/chatgpt/attachment/upload", () => ({
  uploadChatGptAttachments: upload,
}));
// Each script is only its name here, so a trace reads as the steps of a turn.
vi.mock("../../apps/desktop/chatgpt/scripts", async (original) => ({
  ...(await original<object>()),
  readinessProbe: "readiness",
  activityProbe: "activity",
  stampTurnScript: () => "stamp",
  bindChatGptAppScript: () => "bind",
  prepareTaskScript: () => "prepare",
  verifyChatGptAppScript: () => "verify",
  activateTaskScript: () => "send",
  taskProbeScript: () => "probe",
}));

import { ChatGptRoute } from "../../apps/desktop/chatgpt/route";
import type { ChatGptRouteOptions } from "../../apps/desktop/chatgpt/options";
import type { ChatGptTaskObserver } from "../../apps/desktop/chatgpt/turn/observer";

import type { StagedChatGptAttachment } from "../../apps/desktop/chatgpt/attachment/staging";

const HOME = "https://chatgpt.com/";
const APP = { name: "Farol DEV" };
const attachment: StagedChatGptAttachment = {
  name: "evidence.md",
  mimeType: "text/markdown",
  bytes: 8,
  sha256: "a".repeat(64),
  stagedPath: "/private/tmp/evidence.md",
};
const composed = {
  ready: true,
  preparedComposerText: "hello",
  baselineAssistantCount: 0,
  baselineUserCount: 0,
  baselineMessageIds: [],
};
const reply = (text: string, over: object = {}) => ({
  assistantCount: 1,
  assistantCharacters: text.length,
  assistantText: text,
  userCount: 1,
  turnUserId: "u",
  turnAssistantId: "a",
  busy: false,
  sendVisible: true,
  signInVisible: false,
  errorVisible: false,
  ...over,
});
const correlated = { turnUserId: "u", turnAssistantId: "a" };

// The n-th time a script reaches the page (from 1) it gets this answer.
type Page = Partial<
  Record<
    "readiness" | "activity" | "bind" | "prepare" | "verify" | "send" | "probe",
    (n: number) => unknown
  >
>;

function pageRoute(
  page: Page = {},
  options: Partial<ChatGptRouteOptions> = {},
) {
  const trace: string[] = [];
  const asked = new Map<string, number>();
  let url = HOME;
  const answers: Required<Page> = {
    readiness: () => ({ composerVisible: true, signInVisible: false }),
    activity: () => ({ running: false }),
    bind: () => ({ state: "bound" }),
    prepare: () => composed,
    verify: () => ({ state: "bound" }),
    send: () => ({ activated: true }),
    probe: () => reply("Done"),
    ...page,
  };
  const route = new ChatGptRoute({
    homeUrl: HOME,
    initialUrl: HOME,
    e2eOrigin: null,
    parent: () => null,
    taskPollMs: 1,
    taskTimeoutMs: 2_000,
    ...options,
  });
  vi.spyOn(route, "open").mockResolvedValue({ status: "opened" });
  Reflect.set(Reflect.get(route, "document"), "load", "loaded");
  Reflect.set(route, "routeWindow", {
    isDestroyed: () => false,
    webContents: {
      isDestroyed: () => false,
      getURL: () => url,
      executeJavaScript: async (script: string) => {
        trace.push(script);
        const n = (asked.get(script) ?? 0) + 1;
        asked.set(script, n);
        return answers[script as keyof Page]?.(n);
      },
    },
  });
  Reflect.set(route, "prepareTemporaryInstantProfile", async () => {
    trace.push("profile");
    return null;
  });
  Reflect.set(route, "prepareConnectionCheckProfile", async () => {
    trace.push("profile");
    return { refusal: null, steps: {} };
  });
  return {
    route,
    trace,
    moveTo: (next: string) => (url = next),
    sends: () => trace.filter((step) => step === "send").length,
    dispatched: (): boolean | undefined =>
      Reflect.get(Reflect.get(route, "turns"), "activeTurn")?.dispatched,
  };
}

const thrown = (message: string) => () => {
  throw new Error(message);
};

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
  upload.mockReset();
});

describe("the order of one turn", () => {
  it("reaches the page and the observer in one fixed order, and waits for each write", async () => {
    upload.mockImplementation(async () => {
      h.trace.push("upload");
      return { status: "uploaded" };
    });
    const h = pageRoute(
      { probe: (n) => reply(n === 1 ? "Do" : "Done") },
      { requiredAppName: APP.name },
    );
    // A write that takes a while: whatever follows it comes after its end.
    const written = (name: string) => async () => {
      h.trace.push(`${name}(`);
      await new Promise((resolve) => setTimeout(resolve, 5));
      h.trace.push(`)${name}`);
    };
    const result = await h.route.runReadonlyTask("hello", [attachment], {
      onDispatchIntent: written("intent"),
      beforeSend: () => {
        h.trace.push("beforeSend");
        return true;
      },
      onSendAcknowledged: written("acknowledged"),
      onCorrelation: written("correlation"),
      onTextDelta: written("delta"),
    });
    expect(result.state).toBe("completed");
    expect(h.trace).toEqual([
      "readiness",
      "activity",
      "bind",
      "prepare",
      "upload",
      ...["intent(", ")intent"],
      "verify",
      "beforeSend",
      "send",
      ...["acknowledged(", ")acknowledged"],
      "probe",
      // The user's turn, then the answer beside it.
      ...["correlation(", ")correlation", "correlation(", ")correlation"],
      ...["delta(", ")delta"],
      "probe",
      ...["delta(", ")delta"],
      ...["probe", "probe", "probe"],
    ]);
  });

  it("reads readiness again after a prepared profile, and times the stages", async () => {
    const h = pageRoute();
    const result = await h.route.runReadonlyTask(
      "hello",
      [],
      {
        onConnectorTiming: ({ stage }) => h.trace.push(`time:${stage}`),
        onDispatchIntent: () => void h.trace.push("intent"),
        beforeSend: () => h.trace.push("beforeSend") > 0,
        onSendAcknowledged: () => void h.trace.push("acknowledged"),
        readConnectorReceipt: async () => h.trace.push("receipt") > 0,
      },
      "connector-instant",
      APP,
    );
    expect(result.state).toBe("receipt_confirmed");
    expect(h.trace).toEqual([
      "time:started",
      "readiness",
      "activity",
      "profile",
      "time:profile_ready",
      "readiness",
      "activity",
      "bind",
      "prepare",
      "intent",
      "verify",
      "time:send_requested",
      "beforeSend",
      "send",
      "time:send_acknowledged",
      "acknowledged",
      "receipt",
      "time:receipt_confirmed",
      "time:finished",
    ]);
  });

  it("keeps every exception of the explicit connection check", async () => {
    // A page that is running something, and moves before the Send.
    const h = pageRoute({ activity: () => ({ running: true }) });
    const result = await h.route.runReadonlyTask(
      "ping",
      [],
      {
        connectionCheck: true,
        onDispatchIntent: () => {
          h.trace.push("intent");
          // Another document at another address: no fence of a ping.
          h.moveTo("https://chatgpt.com/c/moved-by-the-owner");
          Reflect.set(
            Reflect.get(h.route, "document"),
            "routeDocumentGeneration",
            7,
          );
        },
        readConnectorReceipt: async () => true,
      },
      "temporary-instant",
      APP,
    );
    expect(result.state).toBe("receipt_confirmed");
    expect(h.trace).toEqual([
      ...["readiness", "profile", "readiness"],
      ...["bind", "prepare", "intent", "verify", "send"],
    ]);
  });

  it("still refuses a connection check whose page signed out while it was prepared", async () => {
    const h = pageRoute({
      readiness: (n) => ({ composerVisible: n === 1, signInVisible: n > 1 }),
    });
    const result = await h.route.runReadonlyTask(
      "ping",
      [],
      { connectionCheck: true, readConnectorReceipt: async () => true },
      "temporary-instant",
      APP,
    );
    expect(result).toMatchObject({
      state: "not_authenticated",
      code: "CHATGPT_SIGN_IN_REQUIRED",
    });
    expect(h.trace).toEqual(["readiness", "profile", "readiness"]);
  });

  it("lets a connection check press Send once, even where nothing was clicked", async () => {
    const h = pageRoute({ send: () => ({ activated: false }) });
    const result = await h.route.runReadonlyTask(
      "ping",
      [],
      { connectionCheck: true, readConnectorReceipt: async () => true },
      "temporary-instant",
      APP,
    );
    expect(result).toMatchObject({
      state: "failed_before_submit",
      code: "CHATGPT_SUBMIT_UNAVAILABLE",
    });
    expect(h.sends()).toBe(1);
  });
});

describe("the stretch before the Send script leaves", () => {
  it.each(["the last checks", "the owner's gate"])(
    "awaits nothing between %s and the hand-over",
    async (from) => {
      const h = pageRoute();
      const seen: unknown[] = [];
      // The first thing that can run once the turn lets go of the thread.
      const watch = () =>
        queueMicrotask(() => seen.push([h.sends(), h.dispatched()]));
      await h.route.runReadonlyTask(
        "hello",
        [],
        {
          onConnectorTiming: ({ stage }) => {
            if (stage === "send_requested" && from === "the last checks")
              watch();
          },
          beforeSend: () => {
            // Up to its answer nothing counts as sent.
            expect([h.sends(), h.dispatched()]).toEqual([0, false]);
            if (from === "the owner's gate") watch();
            return true;
          },
          readConnectorReceipt: async () => true,
        },
        "connector-instant",
        APP,
      );
      expect(seen).toEqual([[1, true]]);
    },
  );

  // A Cancel in every microtask of a turn, one turn for each: wherever it
  // lands, a turn it found unsent never reaches the page again.
  it.each([
    ["an ordinary turn", "ordinary", {}],
    ["a connector turn", "connector-instant", {}],
    ["a ping", "temporary-instant", { connectionCheck: true }],
  ] as const)("cancels %s at any microtask", async (_name, profile, extra) => {
    upload.mockImplementation(async (_contents, _files, { cancelled }) => {
      await Promise.resolve();
      if (cancelled())
        return { status: "failed", code: "CHATGPT_ATTACHMENT_UPLOAD_FAILED" };
      return { status: "uploaded" };
    });
    // The page's readiness is only read, and the profile stubbed here fences
    // its own steps: neither is an effect of this turn.
    // The intent spends the owner's permit, so it counts as an effect.
    const steps = ["activity", "bind", "prepare", "intent", "verify", "send"];
    const reached = new Set<number>();
    let after = 0;
    for (let at = 0; at < 200 && after < 5; at += 1) {
      const h = pageRoute({ probe: () => reply("", { busy: true }) });
      const settled = h.route.runReadonlyTask(
        "hello",
        profile === "ordinary" ? [attachment] : [],
        {
          ...extra,
          onDispatchIntent: async () => void h.trace.push("intent"),
          readConnectorReceipt: async () => false,
        },
        profile,
        APP,
      );
      for (let tick = 0; tick < at; tick += 1) await Promise.resolve();
      const sent = h.dispatched();
      const before = h.trace.filter((step) => steps.includes(step));
      expect(sent, `microtask ${at}`).toBe(h.sends() === 1);
      const cancel = h.route.cancelActiveTask();
      if (sent) {
        after += 1;
        // Its Send has left: only what the page says can end it now.
        Reflect.set(
          Reflect.get(h.route, "turns"),
          "taskObservationGeneration",
          99,
        );
        await settled;
        await cancel;
        expect(h.sends(), `microtask ${at}`).toBe(1);
        continue;
      }
      reached.add(before.length);
      const result = await settled;
      expect(await cancel, `microtask ${at}`).toBe("cancelled");
      expect(result, `microtask ${at}`).toMatchObject({
        state: "failed_before_submit",
        code: "CHATGPT_TASK_CANCELLED",
      });
      expect(
        h.trace.filter((step) => steps.includes(step)),
        `microtask ${at}`,
      ).toEqual(before);
    }
    // The sweep passed the Send, and met the turn between all its steps.
    expect(after).toBe(5);
    expect(reached.size).toBeGreaterThanOrEqual(4);
  });

  it("asks for no second permit once a Cancel came in the pause between two tries", async () => {
    const h = pageRoute({ send: () => ({ activated: false }) });
    let intents = 0;
    const settled = h.route.runReadonlyTask("hello", [], {
      onDispatchIntent: () => void (intents += 1),
    });
    await vi.waitFor(() => {
      expect([h.sends(), h.dispatched()]).toEqual([1, false]);
    });
    expect(await h.route.cancelActiveTask()).toBe("cancelled");
    await expect(settled).resolves.toMatchObject({
      state: "failed_before_submit",
      code: "CHATGPT_TASK_CANCELLED",
    });
    expect(intents).toBe(1);
  });

  // The page is found signed out in the very ticks a Cancel lands in.
  it("reports the Cancel of a turn that also found the page signed out", async () => {
    let cancelled = 0;
    for (let at = 0; at < 60; at += 1) {
      const h = pageRoute({
        readiness: () => ({ composerVisible: false, signInVisible: true }),
      });
      const settled = h.route.runReadonlyTask("hello");
      for (let tick = 0; tick < at; tick += 1) await Promise.resolve();
      const running = h.dispatched() !== undefined;
      const cancel = h.route.cancelActiveTask();
      const result = await settled;
      if (!running) {
        expect(result.state, `microtask ${at}`).toBe("not_authenticated");
        await cancel;
        continue;
      }
      cancelled += 1;
      expect(await cancel, `microtask ${at}`).toBe("cancelled");
      expect(result, `microtask ${at}`).toMatchObject({
        state: "failed_before_submit",
        code: "CHATGPT_TASK_CANCELLED",
      });
    }
    expect(cancelled).toBeGreaterThan(3);
    expect(cancelled).toBeLessThan(60);
  });

  // The owner's answer may come after the turn it is about has ended.
  it.each([
    ["unsent", false],
    ["sent", true],
  ])(
    "touches the page for a held Cancel only of a turn that was sent: %s",
    async (_name, send) => {
      const h = pageRoute();
      let release: () => void = () => undefined;
      let epoch = 0;
      const settled = h.route.runReadonlyTask("hello", [], {
        beforeSend: () => {
          epoch = h.route.pageTurnEpoch();
          release = h.route.holdSend(epoch);
          return send;
        },
      });
      await expect(settled).resolves.toMatchObject({
        state: send ? "completed" : "failed_before_submit",
      });
      const bind = vi.fn(async (script: string) =>
        script.includes("activated")
          ? { activated: false }
          : { path: "/", bound: true },
      );
      Reflect.get(h.route, "routeWindow").webContents.executeJavaScript = bind;
      const cancelled = await h.route.cancelActiveTask(epoch);
      release();
      // A Stop the page shows now belongs to an older generation, unless the
      // turn was sent.
      expect(bind.mock.calls.length > 0).toBe(send);
      if (!send) expect(cancelled).toBe("cancelled");
      // Without the hold a Cancel is for the page as it is.
      bind.mockClear();
      await h.route.cancelActiveTask(epoch);
      expect(bind).toHaveBeenCalled();
    },
  );

  // The same for a Cancel that still has to ask its owner: it only holds.
  it("holds the Send for a hold taken at any microtask before it leaves", async () => {
    let after = 0;
    let held = 0;
    for (let at = 0; at < 200 && after < 3; at += 1) {
      const h = pageRoute();
      const settled = h.route.runReadonlyTask("hello", [], {}, "ordinary", APP);
      for (let tick = 0; tick < at; tick += 1) await Promise.resolve();
      const release = h.route.holdSend(h.route.pageTurnEpoch());
      const sent = h.sends();
      for (let tick = 0; tick < 100; tick += 1) await Promise.resolve();
      expect(h.sends(), `microtask ${at}`).toBe(sent);
      if (sent) after += 1;
      else held += 1;
      release();
      await expect(settled).resolves.toMatchObject({ state: "completed" });
      expect(h.sends(), `microtask ${at}`).toBe(1);
    }
    expect(after).toBe(3);
    expect(held).toBeGreaterThan(10);
  });

  it("is a proven non-send where the window ends before the script is handed over", async () => {
    let clock = 0;
    vi.spyOn(performance, "now").mockImplementation(() => clock);
    const h = pageRoute();
    const contents = Reflect.get(h.route, "routeWindow").webContents;
    // The runner's own reads outlast the window; the gate still refuses.
    Object.defineProperty(contents, "mainFrame", {
      get: () => {
        if (h.dispatched()) clock = 6_000;
        return undefined;
      },
    });
    Reflect.get(h.route, "options").taskTimeoutMs = 60_000;
    const result = await h.route.runReadonlyTask("hello");
    expect(h.sends()).toBe(0);
    expect(result).toMatchObject({ state: "failed_before_submit" });
  });
});

describe("a throw in each phase", () => {
  const refused = {
    state: "failed_before_submit",
    code: "CHATGPT_SUBMIT_UNAVAILABLE",
    deltaCount: 0,
    observedCharacters: 0,
    outputText: "",
  };
  const unknown = {
    ...refused,
    state: "outcome_unknown",
    code: "CHATGPT_TASK_ERROR",
  };
  const cases: [string, Page, ChatGptTaskObserver, object][] = [
    ["the prepared composer", { prepare: thrown("x") }, {}, refused],
    ["the intent", {}, { onDispatchIntent: thrown("x") }, refused],
    ["the owner's gate", {}, { beforeSend: thrown("x") }, refused],
    ["the Send script", { send: thrown("x") }, {}, unknown],
    [
      "the page under the Send script",
      { send: thrown("ChatGPT task document unavailable") },
      {},
      { ...unknown, code: "CHATGPT_TASK_PAGE_LOST" },
    ],
    ["the acknowledgement", {}, { onSendAcknowledged: thrown("x") }, unknown],
    ["the first probe", { probe: thrown("x") }, {}, unknown],
    [
      "the first correlation",
      {},
      { onCorrelation: thrown("x") },
      { ...unknown, turnUserId: "u", turnAssistantId: null },
    ],
    [
      "a text delta",
      {},
      { onTextDelta: thrown("x") },
      {
        ...unknown,
        deltaCount: 1,
        observedCharacters: 4,
        outputText: "Done",
        ...correlated,
      },
    ],
  ];
  it.each(cases)("of %s", async (_name, page, observer, expected) => {
    const h = pageRoute(page);
    await expect(
      h.route.runReadonlyTask("hello", [], observer),
    ).resolves.toStrictEqual(expected);
    expect(h.sends()).toBeLessThanOrEqual(1);
    expect(Reflect.get(h.route, "taskInFlight")).toBe(false);
    expect(Reflect.get(Reflect.get(h.route, "turns"), "activeTurn")).toBeNull();
  });

  it("is a refusal again after the page found nothing to click", async () => {
    const h = pageRoute({ send: () => ({ activated: false }) });
    const seen: unknown[] = [];
    let intents = 0;
    await expect(
      h.route.runReadonlyTask("hello", [], {
        onDispatchIntent: () => {
          seen.push(h.dispatched());
          if (++intents === 2) throw new Error("x");
        },
      }),
    ).resolves.toStrictEqual(refused);
    expect(seen).toEqual([false, false]);
    expect(h.sends()).toBe(1);
  });

  it("ends only what is its own", async () => {
    const other = { epoch: 99, dispatched: false };
    const local = { cancelled: false };
    const h = pageRoute();
    await h.route.runReadonlyTask("hello", [], {
      onSendAcknowledged: () => {
        Reflect.set(Reflect.get(h.route, "turns"), "activeTurn", other);
        Reflect.set(Reflect.get(h.route, "turns"), "activeTurnLocal", local);
      },
    });
    expect(Reflect.get(Reflect.get(h.route, "turns"), "activeTurn")).toBe(
      other,
    );
    expect(Reflect.get(Reflect.get(h.route, "turns"), "activeTurnLocal")).toBe(
      local,
    );
    expect(Reflect.get(h.route, "taskInFlight")).toBe(false);
  });
});

describe("the shape of each result", () => {
  const nothing = { deltaCount: 0, observedCharacters: 0 };

  it("has no text where the call itself, or the composer, was refused", async () => {
    const call = pageRoute();
    await expect(
      call.route.runReadonlyTask("hello", [], { manualSubmissionOnly: true }),
    ).resolves.toStrictEqual({
      state: "failed_before_submit",
      code: "CHATGPT_SUBMIT_UNAVAILABLE",
      ...nothing,
    });
    expect(call.trace).toEqual([]);
    for (const answer of [null, { ...composed, ready: false }]) {
      const h = pageRoute({ prepare: () => answer });
      await expect(h.route.runReadonlyTask("hello")).resolves.toStrictEqual({
        state: "failed_before_submit",
        code: "CHATGPT_COMPOSER_UNAVAILABLE",
        ...nothing,
      });
    }
  });

  it("has an empty text for every other refusal", async () => {
    const empty = { state: "failed_before_submit", ...nothing, outputText: "" };
    const target = pageRoute();
    await expect(
      target.route.runReadonlyTask("hello", [], {}, "ordinary", { name: "/" }),
    ).resolves.toStrictEqual({ ...empty, code: "CHATGPT_APP_TARGET_INVALID" });
    const busy = pageRoute();
    Reflect.set(busy.route, "taskInFlight", true);
    await expect(busy.route.runReadonlyTask("hello")).resolves.toStrictEqual({
      ...empty,
      code: "CHATGPT_TASK_IN_PROGRESS",
    });
    const drafted = pageRoute({ prepare: () => ({ draftPresent: true }) });
    await expect(drafted.route.runReadonlyTask("hello")).resolves.toStrictEqual(
      { ...empty, code: "CHATGPT_COMPOSER_DRAFT_PRESENT" },
    );
    const signedOut = pageRoute({
      readiness: () => ({ composerVisible: false, signInVisible: true }),
    });
    await expect(
      signedOut.route.runReadonlyTask("hello"),
    ).resolves.toStrictEqual({
      ...empty,
      state: "not_authenticated",
      code: "CHATGPT_SIGN_IN_REQUIRED",
    });
  });

  it("has no text for a manual submission", async () => {
    const h = pageRoute();
    await expect(
      h.route.runReadonlyTask(
        "hello",
        [],
        { manualDeepTest: true, manualSubmissionOnly: true },
        "ordinary",
        APP,
      ),
    ).resolves.toStrictEqual({
      state: "send_requested",
      code: null,
      ...nothing,
    });
  });

  it("names the turn it saw, and the conversation once completed", async () => {
    const h = pageRoute({
      probe: () => {
        h.moveTo("https://chatgpt.com/c/abcdefgh-1234");
        return reply("Done");
      },
    });
    await expect(h.route.runReadonlyTask("hello")).resolves.toStrictEqual({
      state: "completed",
      code: null,
      deltaCount: 1,
      observedCharacters: 4,
      outputText: "Done",
      ...correlated,
      conversationUrl: "https://chatgpt.com/c/abcdefgh-1234",
    });
  });

  it("names no turn for a Send whose answer cannot be read, nor for a text that was rewritten", async () => {
    const unread = pageRoute({ send: () => ({}) });
    await expect(unread.route.runReadonlyTask("hello")).resolves.toStrictEqual({
      state: "outcome_unknown",
      code: "CHATGPT_TASK_ERROR",
      ...nothing,
      outputText: "",
    });
    const rewritten = pageRoute({
      probe: (n) => reply(n === 1 ? "Done" : "Other"),
    });
    await expect(
      rewritten.route.runReadonlyTask("hello"),
    ).resolves.toStrictEqual({
      state: "outcome_unknown",
      code: "CHATGPT_TASK_OUTPUT_CHANGED",
      deltaCount: 1,
      observedCharacters: 4,
      outputText: "Done",
    });
  });

  it("names the turn where the answer changed its author", async () => {
    const h = pageRoute({
      probe: (n) => reply("Done", n === 1 ? {} : { turnAssistantId: "b" }),
    });
    await expect(h.route.runReadonlyTask("hello")).resolves.toStrictEqual({
      state: "outcome_unknown",
      code: "CHATGPT_TASK_OUTPUT_CHANGED",
      deltaCount: 1,
      observedCharacters: 4,
      outputText: "Done",
      ...correlated,
    });
  });
});

describe("the wait for the connector's receipt", () => {
  it.each(["true", "false", "throws", "never", "superseded"])(
    "leaves no timer behind and one probe at most: %s",
    async (receipt) => {
      vi.useFakeTimers({
        toFake: [
          "setTimeout",
          "clearTimeout",
          "setInterval",
          "clearInterval",
          "performance",
        ],
      });
      let probes = 0;
      const h = pageRoute(
        {
          probe: () => {
            probes += 1;
            return new Promise(() => {});
          },
        },
        { taskTimeoutMs: 200 },
      );
      let settled: unknown;
      void h.route
        .runReadonlyTask(
          "hello",
          [],
          {
            readConnectorReceipt: () => {
              if (receipt === "throws") throw new Error("x");
              if (receipt === "superseded")
                Reflect.set(
                  Reflect.get(h.route, "turns"),
                  "taskObservationGeneration",
                  99,
                );
              return receipt === "never" || receipt === "superseded"
                ? new Promise(() => {})
                : Promise.resolve(receipt === "true");
            },
          },
          "connector-instant",
          APP,
        )
        .then((result) => (settled = result.code ?? result.state));
      await vi.advanceTimersByTimeAsync(30);
      if (receipt === "true") expect(settled).toBe("receipt_confirmed");
      if (receipt === "throws") expect(settled).toBe("CHATGPT_TASK_ERROR");
      if (receipt === "superseded")
        expect(settled).toBe("CHATGPT_TASK_PAGE_LOST");
      await vi.advanceTimersByTimeAsync(400);
      if (receipt === "never" || receipt === "false")
        expect(settled).toBe("CHATGPT_TASK_TIMEOUT");
      expect(probes).toBe(receipt === "false" ? 1 : 0);
      // The hung probe keeps its own deadline timer until it fires.
      expect(vi.getTimerCount()).toBe(0);
    },
  );
});
