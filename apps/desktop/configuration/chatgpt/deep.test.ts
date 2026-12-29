import { randomUUID } from "node:crypto";
import { CheckInterruption } from "../../chatgpt/turn/run";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  deepFixture,
  sendRequested,
  type DeepFixture,
  type DeepObserver,
  type DeepRouteResult,
} from "../../../../tests/support/deep-test-fixture";

// These scripted ports cover refusal order, the layout wait, ledger order and
// result handling only. The ledger is in memory; the route, connector and every
// main-owned helper are scripted. They do not qualify a ChatGPT page,
// a live provider, a native connector or an installation.
let consoleError: ReturnType<typeof vi.spyOn>;
beforeEach(() => {
  consoleError = vi.spyOn(console, "error").mockImplementation(() => {});
});
afterEach(async () => {
  consoleError.mockRestore();
  vi.useRealTimers();
});

const inProgress = { ok: false, error: "CHATGPT_TASK_IN_PROGRESS" };
// Each refusal of a Full check names its own cause, so the owner is told the
// one thing to do about it.
const refusal = (error: string) => ({ ok: false, error });
const offScreen = refusal("CHATGPT_ROUTE_UNAVAILABLE");
const unreadable = refusal("SETTINGS_UNAVAILABLE");
const journalFailed = { ok: false, error: "CHATGPT_TASK_JOURNAL_FAILED" };

// What the page answers when nothing was clicked.
const unsent: DeepRouteResult = {
  state: "failed_before_submit",
  code: "CHATGPT_SUBMIT_UNAVAILABLE",
  deltaCount: 0,
  observedCharacters: 0,
};

function expectNoSend(f: DeepFixture) {
  expect(f.send).not.toHaveBeenCalled();
  expect(f.route.runReadonlyTask).not.toHaveBeenCalled();
}

function phase(f: DeepFixture, id: string) {
  return f.ledger.record(id)?.phase ?? null;
}

describe("runManualDeepTest", () => {
  it("rejects a malformed operation id before touching any owner", async () => {
    const f = await deepFixture();
    expect(await f.run("not an id", "")).toEqual({
      ok: false,
      error: "SETTINGS_INPUT_INVALID",
    });
    expect(f.route.captureManualTaskTarget).not.toHaveBeenCalled();
    expectNoSend(f);
  });

  it("sends the deep prompt once, retains the result and releases both admissions", async () => {
    const f = await deepFixture();
    const id = randomUUID();
    expect(await f.run(id, "")).toMatchObject({
      ok: true,
      evidence: {
        kind: "chatgpt.deep-test-result",
        operationId: id,
        state: "send_requested",
        code: null,
      },
    });
    expect(f.send).toHaveBeenCalledTimes(1);
    const prompt = f.send.mock.calls[0]![0];
    // Go's message for this check, as it came.
    expect(prompt).toBe(`deep check through Farol: ${id}`);
    expect(f.route.runReadonlyTask).toHaveBeenCalledWith(
      prompt,
      [],
      expect.objectContaining({
        manualDeepTest: true,
        manualSubmissionOnly: true,
      }),
      "ordinary",
      { name: "Farol" },
    );
    expect(f.ledger.record(id)).toMatchObject({
      phase: "result_retained",
      result: { state: "send_requested", code: null },
    });
    expect(f.state.recoverable.map((record) => record.operationId)).toEqual([
      id,
    ]);
    expect(f.admission.occupied("chatgpt-task")).toBe(false);
    expect(f.admission.occupied("connector-task")).toBe(false);
  });

  it("asks for the connection prompt", async () => {
    const f = await deepFixture();
    expect(await f.run(randomUUID(), "", "connection")).toMatchObject({
      ok: true,
    });
    const prompt = f.send.mock.calls[0]![0];
    expect(prompt).toMatch(/^connection check through Farol: /u);
  });

  it("holds both host admissions, as a manual diagnostic, through the in-flight request", async () => {
    const f = await deepFixture();
    let release!: () => void;
    let entered!: () => void;
    const gate = new Promise<void>((resolve) => (release = resolve));
    const reached = new Promise<void>((resolve) => (entered = resolve));
    f.route.runReadonlyTask.mockImplementationOnce(async (_p, _a, observer) => {
      await (observer as DeepObserver).onDispatchIntent();
      entered();
      await gate;
      observer.onCheckPhase("submitted");
      return sendRequested;
    });
    const pending = f.run();
    await reached;
    expect(f.admission.occupied("chatgpt-task")).toBe(true);
    expect(f.admission.occupied("connector-task")).toBe(true);
    expect(f.admission.connectorTaskAdmissionPurpose).toBe("manual-diagnostic");
    release();
    await pending;
    expect(f.admission.occupied("chatgpt-task")).toBe(false);
    expect(f.admission.occupied("connector-task")).toBe(false);
  });

  describe("route and surface refusals", () => {
    it("refuses a different selected task before any wait", async () => {
      const f = await deepFixture();
      f.state.selectedTaskId = "task-a";
      expect(await f.run(randomUUID(), "")).toEqual({
        ok: false,
        error: "CHATGPT_ROUTE_UNAVAILABLE",
      });
      expectNoSend(f);
    });

    it("refuses a missing home route or live task route", async () => {
      const f = await deepFixture();
      f.state.route = null;
      expect(await f.run(randomUUID(), "")).toEqual({
        ok: false,
        error: "CHATGPT_ROUTE_UNAVAILABLE",
      });
      const g = await deepFixture();
      g.state.selectedTaskId = "task-a";
      expect(await g.run(randomUUID(), "task-a")).toEqual({
        ok: false,
        error: "CHATGPT_ROUTE_UNAVAILABLE",
      });
    });

    it("refuses when the route has no capturable target", async () => {
      const f = await deepFixture();
      f.route.captureManualTaskTarget.mockReturnValueOnce(
        undefined as never as () => boolean,
      );
      expect(await f.run(randomUUID(), "")).toEqual({
        ok: false,
        error: "CHATGPT_ROUTE_UNAVAILABLE",
      });
      expect(f.state.browserHome).toBe(true);
    });

    it("treats a loaded home document as the open home surface", async () => {
      const f = await deepFixture();
      f.state.browserHome = false;
      expect(await f.run(randomUUID(), "")).toMatchObject({ ok: true });
      expect(f.state.browserHome).toBe(true);
    });

    it("does not need the home surface for a live task route", async () => {
      const f = await deepFixture();
      f.state.browserHome = false;
      f.state.selectedTaskId = "task-a";
      f.state.liveRoutes.set("task-a", f.route);
      expect(await f.run(randomUUID(), "task-a")).toMatchObject({ ok: true });
      expect(f.state.browserHome).toBe(false);
    });

    const refusals: [string, object, (f: DeepFixture) => unknown][] = [
      [
        "no configuration owner",
        unreadable,
        (f) => void (f.state.owner = null),
      ],
      ["no go core", unreadable, (f) => void (f.state.core = null)],
      [
        "backend unavailable",
        unreadable,
        (f) => void (f.state.backendAvailable = false),
      ],
      [
        "settings not ready",
        unreadable,
        (f) =>
          void (f.state.snapshot = {
            status: "error",
            error: "SETTINGS_READ_FAILED",
          }),
      ],
      [
        "recovery not ready",
        journalFailed,
        (f) => void (f.state.recoveryReady = false),
      ],
      ["desktop closed", inProgress, (f) => f.admission.beginQuit()],
      [
        "chatgpt task occupied",
        inProgress,
        (f) => void f.admission.reserveAdmitted("chatgpt-task"),
      ],
      [
        "connector task occupied",
        inProgress,
        (f) => void f.admission.reserveAdmitted("connector-task"),
      ],
      [
        "pending readonly task",
        inProgress,
        (f) => void (f.state.pendingReadonly = { pending: true }),
      ],
      [
        "a direct chat starting",
        inProgress,
        (f) => void (f.state.directStart = { starting: true }),
      ],
      [
        "a conversation running",
        inProgress,
        (f) => void (f.state.readonlyConversation = { running: true }),
      ],
      [
        "connector start in flight",
        inProgress,
        (f) => void (f.state.connectorStart = Promise.resolve()),
      ],
      [
        "page not visible",
        offScreen,
        (f) => void (f.state.pageVisible = false),
      ],
      [
        "not the browser section",
        offScreen,
        (f) => void (f.state.section = "computer"),
      ],
      [
        "a shell overlay",
        offScreen,
        (f) => void (f.state.shellOverlay = "quick-switcher"),
      ],
      [
        "captured target gone",
        offScreen,
        (f) => void (f.state.targetValid = false),
      ],
    ];
    it.each(refusals)(
      "refuses with %s as its own cause and logs the refusal",
      async (_name, answer, arrange) => {
        const f = await deepFixture();
        arrange(f);
        expect(await f.run(randomUUID(), "")).toEqual(answer);
        expectNoSend(f);
        expect(consoleError).toHaveBeenCalledWith(
          expect.stringContaining("FAROL_DEEP_TEST_REFUSED"),
        );
        expect(f.ledger.calls).toEqual([]);
        expect(f.admission.occupied("chatgpt-task")).toBe(
          _name === "chatgpt task occupied",
        );
      },
    );
  });

  it("reports the previous task to Begin and shows its refusal", async () => {
    const f = await deepFixture();
    f.state.recoverableTask = { recoverable: true };
    const begin = vi.spyOn(f.ledger.bridge, "begin");
    expect(await f.run()).toEqual(refusal("CHATGPT_TASK_RESULT_UNREAD"));
    expect(begin).toHaveBeenCalledWith(
      expect.any(String),
      "deep",
      expect.objectContaining({ unread: true }),
    );
    expectNoSend(f);
    expect(f.state.recoveryReady).toBe(true);
  });

  describe("the layout wait", () => {
    it("waits for the overlay to close and reads the live state each iteration", async () => {
      const f = await deepFixture();
      f.state.shellOverlay = "task-menu";
      const pending = f.run();
      await new Promise((resolve) => setTimeout(resolve, 5));
      expect(f.send).not.toHaveBeenCalled();
      setTimeout(() => (f.state.shellOverlay = "none"), 30);
      expect(await pending).toMatchObject({
        ok: true,
        evidence: { state: "send_requested" },
      });
      expect(f.send).toHaveBeenCalledTimes(1);
    });

    it("stops waiting at the 1500 ms deadline and refuses a still-open overlay", async () => {
      const f = await deepFixture();
      vi.useFakeTimers({ toFake: ["setTimeout", "performance"] });
      f.state.shellOverlay = "task-menu";
      let settled = false;
      const pending = f.run().then((result) => {
        settled = true;
        return result;
      });
      await vi.advanceTimersByTimeAsync(1400);
      expect(settled).toBe(false);
      await vi.advanceTimersByTimeAsync(200);
      expect(await pending).toEqual(offScreen);
      expectNoSend(f);
    });

    it("sees a selected task that changed while waiting", async () => {
      const f = await deepFixture();
      f.state.shellOverlay = "task-menu";
      const pending = f.run();
      await new Promise((resolve) => setTimeout(resolve, 5));
      f.state.selectedTaskId = "task-b";
      f.state.shellOverlay = "none";
      expect(await pending).toEqual(offScreen);
      expectNoSend(f);
    });

    it("stops waiting when the section leaves the browser", async () => {
      const f = await deepFixture();
      f.state.shellOverlay = "task-menu";
      const pending = f.run();
      await new Promise((resolve) => setTimeout(resolve, 5));
      f.state.section = "computer";
      expect(await pending).toEqual(offScreen);
      expectNoSend(f);
    });

    it("stops waiting when the desktop closes", async () => {
      const f = await deepFixture();
      f.state.shellOverlay = "task-menu";
      const pending = f.run();
      await new Promise((resolve) => setTimeout(resolve, 5));
      f.admission.beginQuit();
      expect(await pending).toEqual(inProgress);
      expectNoSend(f);
    });

    it("sees a home surface that closed while waiting", async () => {
      const f = await deepFixture();
      f.state.shellOverlay = "task-menu";
      const pending = f.run();
      await new Promise((resolve) => setTimeout(resolve, 5));
      f.state.browserHome = false;
      f.state.shellOverlay = "none";
      expect(await pending).toEqual(offScreen);
      expectNoSend(f);
    });

    it("refuses when the captured document changed while waiting", async () => {
      const f = await deepFixture();
      f.state.shellOverlay = "task-menu";
      const pending = f.run();
      f.state.targetValid = false;
      f.state.shellOverlay = "none";
      expect(await pending).toEqual(offScreen);
      expectNoSend(f);
    });
  });

  // Whether the connector can carry the check is Go's to say, at the begin.
  describe("a check that Go refuses", () => {
    it.each([
      "CONNECTION_CHECK_HOST_NOT_READY",
      "CONNECTION_CHECK_SETUP_UNRESOLVED",
      "CONNECTION_CHECK_CONNECTOR_NOT_SET_UP",
      "CONNECTION_CHECK_RUNTIME_NOT_RUNNING",
      "CONNECTOR_APP_TARGET_REQUIRED",
      "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
    ])("answers %s as its own cause and may begin again", async (code) => {
      const f = await deepFixture();
      const id = randomUUID();
      const { begin } = f.ledger.bridge;
      f.ledger.bridge.begin = async () => ({ status: "refused", code });
      expect(await f.run(id)).toEqual(refusal(code));
      expect(consoleError).toHaveBeenCalledWith(
        expect.stringContaining(`FAROL_DEEP_TEST_REFUSED ${code} `),
      );
      expectNoSend(f);
      expect(f.ledger.calls).toEqual([]);
      expect(f.state.recoveryReady).toBe(true);
      expect(f.admission.occupied("chatgpt-task")).toBe(false);
      expect(f.admission.occupied("connector-task")).toBe(false);
      f.ledger.bridge.begin = begin;
      expect(await f.run(id)).toMatchObject({ ok: true });
      expect(f.send).toHaveBeenCalledOnce();
    });

    it("asks Go without an app too, and names none", async () => {
      const f = await deepFixture();
      f.state.appName = null;
      const begin = vi.fn(async () => ({
        status: "refused" as const,
        code: "CONNECTION_CHECK_RUNTIME_NOT_RUNNING",
      }));
      f.ledger.bridge.begin = begin;
      const id = randomUUID();
      expect(await f.run(id)).toEqual(
        refusal("CONNECTION_CHECK_RUNTIME_NOT_RUNNING"),
      );
      expect(begin).toHaveBeenCalledExactlyOnceWith(id, "deep", {
        appName: null,
        unread: false,
      });
      expectNoSend(f);
    });

    it("has the page pick the app that Go names", async () => {
      const f = await deepFixture();
      f.state.appName = null;
      expect(await f.run(randomUUID())).toMatchObject({ ok: true });
      expect(f.send).toHaveBeenCalledOnce();
      expect(f.route.runReadonlyTask).toHaveBeenCalledExactlyOnceWith(
        expect.any(String),
        [],
        expect.anything(),
        "ordinary",
        { name: "Farol" },
      );
    });

    it.each<[string, (f: DeepFixture) => unknown]>([
      ["no session", (f) => void (f.state.binding = null as never)],
      ["no connector", (f) => void (f.state.connector = null)],
      ["a stopped connector", (f) => void (f.state.running = false)],
      [
        "a client that exited",
        (f) => void (f.state.tunnelObservation = { state: "exited" }),
      ],
      ["an unresolved effect", (f) => void (f.state.unresolvedEffect = true)],
    ])(
      "keeps a check that began while the desktop sees %s as one that sent nothing",
      async (_name, arrange) => {
        const f = await deepFixture();
        const id = randomUUID();
        f.ledger.script(
          { phase: "not_attempted", event: "session" },
          {
            state: "failed_before_submit",
            code: "CHATGPT_SUBMIT_UNAVAILABLE",
            cause: "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
          },
        );
        arrange(f);
        expect(await f.run(id)).toMatchObject({
          ok: true,
          evidence: {
            state: "failed_before_submit",
            code: "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
          },
        });
        expect(consoleError).toHaveBeenCalledExactlyOnceWith(
          expect.stringContaining(
            "FAROL_DEEP_TEST_REFUSED CONNECTOR_APP_VERIFICATION_STATE_CHANGED ",
          ),
        );
        expectNoSend(f);
        expect(f.ledger.calls).toEqual(["begin", "finish"]);
        expect(f.ledger.record(id)).toMatchObject({
          phase: "result_retained",
          result: {
            state: "failed_before_submit",
            code: "CHATGPT_SUBMIT_UNAVAILABLE",
          },
        });
      },
    );
  });

  describe("ledger and dispatch order", () => {
    it("prepares, marks intent, then retains the result", async () => {
      const f = await deepFixture();
      const id = randomUUID();
      const seen: (string | null)[] = [];
      f.route.runReadonlyTask.mockImplementationOnce(
        async (_p, _a, observer) => {
          seen.push(phase(f, id));
          await (observer as DeepObserver).onDispatchIntent();
          seen.push(phase(f, id));
          observer.onCheckPhase("submitted");
          return sendRequested;
        },
      );
      expect(phase(f, id)).toBeNull();
      expect(await f.run(id)).toMatchObject({ ok: true });
      seen.push(phase(f, id));
      expect(seen).toEqual(["prepared", "dispatch_intent", "result_retained"]);
      expect(f.ledger.calls).toEqual(["begin", "intent", "finish"]);
    });

    it("refuses before preparing when the ledger refuses", async () => {
      const f = await deepFixture();
      const id = randomUUID();
      f.ledger.faults.set("begin", "refused");
      expect(await f.run(id)).toEqual(journalFailed);
      expect(phase(f, id)).toBeNull();
      expect(f.state.recoveryReady).toBe(true);
      expectNoSend(f);
      expect(f.admission.occupied("chatgpt-task")).toBe(false);
      expect(f.admission.occupied("connector-task")).toBe(false);
    });

    it("refuses before preparing when the page changed after admission", async () => {
      const f = await deepFixture();
      const id = randomUUID();
      const running = f.run(id);
      f.state.section = "computer";
      expect(await running).toEqual(
        refusal("CONNECTOR_APP_VERIFICATION_STATE_CHANGED"),
      );
      expect(phase(f, id)).toBeNull();
      expectNoSend(f);
    });

    it("keeps a known pre-submit refusal without claiming an intent", async () => {
      const f = await deepFixture();
      const id = randomUUID();
      f.ledger.script(
        { phase: "not_attempted", event: "CHATGPT_COMPOSER_DRAFT_PRESENT" },
        {
          state: "failed_before_submit",
          code: "CHATGPT_COMPOSER_DRAFT_PRESENT",
        },
      );
      f.route.runReadonlyTask.mockImplementationOnce(async () => ({
        state: "failed_before_submit",
        code: "CHATGPT_COMPOSER_DRAFT_PRESENT",
        deltaCount: 0,
        observedCharacters: 0,
      }));
      expect(await f.run(id)).toMatchObject({
        ok: true,
        evidence: {
          state: "failed_before_submit",
          code: "CHATGPT_COMPOSER_DRAFT_PRESENT",
        },
      });
      expect(f.ledger.record(id)).toMatchObject({
        phase: "result_retained",
        result: { state: "failed_before_submit" },
      });
      expect(f.ledger.calls).toEqual(["begin", "finish"]);
    });

    // The tunnel still counts as running until a Stop settles the client.
    it.each<[string, (f: DeepFixture) => unknown]>([
      [
        "the client exits",
        (f) => void (f.state.tunnelObservation = { state: "exited" }),
      ],
      [
        "an effect is unresolved",
        (f) => void (f.state.unresolvedEffect = true),
      ],
    ])(
      "sends nothing when %s between the intent and the click",
      async (_name, change) => {
        const f = await deepFixture();
        const id = randomUUID();
        f.ledger.script(
          { phase: "not_attempted", event: "CHATGPT_SUBMIT_UNAVAILABLE" },
          {
            state: "failed_before_submit",
            code: "CHATGPT_SUBMIT_UNAVAILABLE",
          },
        );
        let last: boolean | undefined;
        f.route.runReadonlyTask.mockImplementationOnce(
          async (prompt, _a, observer) => {
            await observer.onDispatchIntent();
            change(f);
            last = observer.beforeSend();
            if (last) {
              f.send(prompt);
              observer.onCheckPhase("submitted");
            }
            return last ? sendRequested : unsent;
          },
        );
        expect(await f.run(id)).toMatchObject({
          ok: true,
          evidence: { state: "failed_before_submit" },
        });
        expect(last).toBe(false);
        expect(f.state.running).toBe(true);
        expect(f.send).not.toHaveBeenCalled();
        expect(f.ledger.calls).toEqual(["begin", "intent", "finish"]);
      },
    );

    // The page answers every failure before its click alike.
    it.each([
      [
        "CONNECTION_CHECK_RUNTIME_NOT_RUNNING",
        "CONNECTION_CHECK_RUNTIME_NOT_RUNNING",
      ],
      [
        "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
        "CONNECTOR_APP_VERIFICATION_STATE_CHANGED",
      ],
      ["CHATGPT_TASK_JOURNAL_TRANSITION", "CHATGPT_TASK_JOURNAL_FAILED"],
    ])(
      "answers an intent that Go refused with %s as %s, and sends nothing",
      async (code, told) => {
        const f = await deepFixture();
        const id = randomUUID();
        const intent = vi.fn(async () => ({
          status: "refused" as const,
          code,
        }));
        f.ledger.bridge.intent = intent;
        f.ledger.script(
          {
            phase: "not_attempted",
            event: "CHATGPT_SUBMIT_UNAVAILABLE",
            intentRefused: true,
          },
          {
            state: "failed_before_submit",
            code: "CHATGPT_SUBMIT_UNAVAILABLE",
            cause: told,
          },
        );
        f.route.runReadonlyTask.mockImplementationOnce(
          async (prompt, _a, observer) => {
            try {
              await observer.onDispatchIntent();
            } catch {
              return unsent;
            }
            f.send(prompt);
            observer.onCheckPhase("submitted");
            return sendRequested;
          },
        );
        expect(await f.run(id)).toMatchObject({
          ok: true,
          evidence: {
            operationId: id,
            state: "failed_before_submit",
            code: told,
          },
        });
        expect(consoleError).toHaveBeenCalledExactlyOnceWith(
          expect.stringContaining(`FAROL_DEEP_TEST_REFUSED ${told} `),
        );
        expect(intent).toHaveBeenCalledOnce();
        expect(f.send).not.toHaveBeenCalled();
        expect(f.ledger.record(id)).toMatchObject({
          phase: "result_retained",
          result: {
            state: "failed_before_submit",
            code: "CHATGPT_SUBMIT_UNAVAILABLE",
          },
        });
        expect(f.state.recoveryReady).toBe(true);
      },
    );

    it("retains a refusal after intent when the session changes before the click", async () => {
      const f = await deepFixture();
      const id = randomUUID();
      f.ledger.script(
        { phase: "not_attempted", event: "CHATGPT_SUBMIT_UNAVAILABLE" },
        {
          state: "failed_before_submit",
          code: "CHATGPT_SUBMIT_UNAVAILABLE",
        },
      );
      f.route.runReadonlyTask.mockImplementationOnce(
        async (_p, _a, observer) => {
          await (observer as DeepObserver).onDispatchIntent();
          f.state.binding = { ...f.state.binding };
          expect((observer as DeepObserver).beforeSend()).toBe(false);
          return {
            state: "failed_before_submit",
            code: "CHATGPT_SUBMIT_UNAVAILABLE",
            deltaCount: 0,
            observedCharacters: 0,
          } satisfies DeepRouteResult;
        },
      );
      expect(await f.run(id)).toMatchObject({
        ok: true,
        evidence: { state: "failed_before_submit" },
      });
      expect(f.send).not.toHaveBeenCalled();
      expect(f.ledger.record(id)).toMatchObject({
        phase: "result_retained",
      });
      expect(f.ledger.calls).toEqual(["begin", "intent", "finish"]);
    });

    it("refuses the dispatch intent when the state changed after preparation", async () => {
      const f = await deepFixture();
      const id = randomUUID();
      f.route.runReadonlyTask.mockImplementationOnce(
        async (_p, _a, observer) => {
          f.state.shellOverlay = "task-menu";
          await (observer as DeepObserver).onDispatchIntent();
          observer.onCheckPhase("submitted");
          return sendRequested;
        },
      );
      expect(await f.run(id)).toEqual({
        ok: false,
        error: "CHATGPT_CONVERSATION_UNCONFIRMED",
      });
      expect(phase(f, id)).toBe("prepared");
      expect(f.state.recoveryReady).toBe(false);
      expect(f.send).not.toHaveBeenCalled();
      expect(f.admission.occupied("chatgpt-task")).toBe(false);
    });

    it.each([
      "not_attempted",
      "awaiting_acknowledgement",
      "submitted",
    ] as const)(
      "sends the raw phase of a document change at %s",
      async (step) => {
        const f = await deepFixture();
        const id = randomUUID();
        const finish = vi.spyOn(f.ledger.bridge, "finish");
        f.ledger.script(
          { phase: step, event: "document" },
          {
            state:
              step === "not_attempted"
                ? "failed_before_submit"
                : "outcome_unknown",
            code:
              step === "not_attempted"
                ? "CHATGPT_TASK_NAVIGATED_BEFORE_SUBMIT"
                : "CHATGPT_TASK_PAGE_LOST",
          },
        );
        f.route.runReadonlyTask.mockImplementationOnce(
          async (_prompt, _a, observer) => {
            await observer.onDispatchIntent();
            throw new CheckInterruption({
              phase: step,
              documentChanged: true,
              notDispatched: false,
            });
          },
        );
        expect(await f.run(id)).toMatchObject({ ok: true });
        expect(finish).toHaveBeenCalledExactlyOnceWith(id, {
          phase: step,
          event: "document",
          intentRefused: false,
          notDispatched: false,
          deltaCount: 0,
          observedCharacters: 0,
        });
        expect(f.send).not.toHaveBeenCalled();
      },
    );

    it("retains an unknown outcome and never re-sends the same operation", async () => {
      const f = await deepFixture();
      const id = randomUUID();
      f.ledger.script(
        { phase: "awaiting_acknowledgement", event: "CHATGPT_TASK_ERROR" },
        {
          state: "outcome_unknown",
          code: "CHATGPT_TASK_ERROR",
        },
      );
      f.route.runReadonlyTask.mockImplementationOnce(
        async (_p, _a, observer) => {
          await (observer as DeepObserver).onDispatchIntent();
          (observer as DeepObserver).onCheckPhase("awaiting_acknowledgement");
          return {
            state: "outcome_unknown",
            code: "CHATGPT_TASK_ERROR",
            deltaCount: 0,
            observedCharacters: 0,
          };
        },
      );
      expect(await f.run(id)).toMatchObject({
        ok: true,
        evidence: { state: "outcome_unknown", code: "CHATGPT_TASK_ERROR" },
      });
      expect(f.ledger.record(id)).toMatchObject({
        phase: "result_retained",
        result: { state: "outcome_unknown" },
      });
      expect(await f.run(id)).toEqual(journalFailed);
      expect(f.route.runReadonlyTask).toHaveBeenCalledTimes(1);
      expect(f.ledger.record(id)).toMatchObject({
        result: { state: "outcome_unknown" },
      });
    });

    it("stops the module after a failure behind a prepared journal", async () => {
      const f = await deepFixture();
      const id = randomUUID();
      f.route.runReadonlyTask.mockRejectedValueOnce(new Error("route failed"));
      expect(await f.run(id)).toEqual({
        ok: false,
        error: "CHATGPT_CONVERSATION_UNCONFIRMED",
      });
      expect(f.state.recoveryReady).toBe(false);
      expect(phase(f, id)).toBe("prepared");
      expect(f.admission.occupied("chatgpt-task")).toBe(false);
      expect(f.admission.occupied("connector-task")).toBe(false);
      expect(await f.run()).toEqual(journalFailed);
      expect(f.route.runReadonlyTask).toHaveBeenCalledTimes(1);
    });
  });
});

describe("deepTestStatus", () => {
  it("fails without an owner or while recovery is not ready", async () => {
    const f = await deepFixture();
    f.state.recoveryReady = false;
    expect(f.deep.deepTestStatus()).toEqual(journalFailed);
    const g = await deepFixture();
    g.state.owner = null;
    expect(g.deep.deepTestStatus()).toEqual(journalFailed);
  });

  it("lists only attempts whose result is retained", async () => {
    const f = await deepFixture();
    const id = randomUUID();
    await f.run(id);
    const retained = f.state.recoverable[0]!;
    f.state.recoverable = [
      retained,
      { ...retained, operationId: randomUUID(), phase: "dispatch_intent" },
      { ...retained, operationId: randomUUID(), result: null },
    ];
    expect(f.deep.deepTestStatus()).toMatchObject({
      ok: true,
      evidence: {
        kind: "chatgpt.deep-test-status",
        attempts: [{ operationId: id, state: "send_requested", code: null }],
      },
    });
  });
});

describe("acknowledgeDeepTest", () => {
  it.each([
    [
      "a chat task",
      (f: DeepFixture) => f.admission.reserveAdmitted("chatgpt-task"),
    ],
    [
      "a connector task",
      (f: DeepFixture) => f.admission.reserveAdmitted("connector-task"),
    ],
    [
      "unready recovery",
      (f: DeepFixture) => void (f.state.recoveryReady = false),
    ],
  ])("refuses while %s is active", async (_name, arrange) => {
    const f = await deepFixture();
    const id = randomUUID();
    await f.run(id);
    arrange(f);
    expect(await f.deep.acknowledgeDeepTest(id)).toEqual(inProgress);
    expect(phase(f, id)).toBe("result_retained");
  });

  it("reports an unknown or not-retained attempt as not found", async () => {
    const f = await deepFixture();
    const id = randomUUID();
    await f.run(id);
    expect(await f.deep.acknowledgeDeepTest(randomUUID())).toEqual({
      ok: false,
      error: "CHATGPT_TASK_RESULT_NOT_FOUND",
    });
    f.state.recoverable = f.state.recoverable.map((record) => ({
      ...record,
      phase: "dispatch_intent" as const,
    }));
    expect(await f.deep.acknowledgeDeepTest(id)).toEqual({
      ok: false,
      error: "CHATGPT_TASK_RESULT_NOT_FOUND",
    });
  });

  it("acknowledges delivery, drops the record and returns the status", async () => {
    const f = await deepFixture();
    const first = randomUUID();
    await f.run(first);
    f.ledger.calls.length = 0;
    const result = await f.deep.acknowledgeDeepTest(first);
    expect(result).toMatchObject({
      ok: true,
      evidence: { kind: "chatgpt.deep-test-status", attempts: [] },
    });
    expect(f.ledger.calls).toEqual(["acknowledge"]);
    expect(phase(f, first)).toBe("delivery_acknowledged");
    expect(f.state.recoverable).toEqual([]);
  });

  it("stops recovery when the acknowledgement cannot be written", async () => {
    const f = await deepFixture();
    const id = randomUUID();
    await f.run(id);
    f.ledger.faults.set("acknowledge", "refused");
    expect(await f.deep.acknowledgeDeepTest(id)).toEqual({
      ok: false,
      error: "CHATGPT_CONVERSATION_UNCONFIRMED",
    });
    expect(f.state.recoveryReady).toBe(false);
    expect(phase(f, id)).toBe("result_retained");
    expect(f.state.recoverable).toHaveLength(1);
  });
});

// What each answer of the ledger leaves: a Send goes out only on a granted
// intent, and nothing that may be stored is answered as refused.
describe("deep test against a ledger that does not answer done", () => {
  const unconfirmed = { ok: false, error: "CHATGPT_CONVERSATION_UNCONFIRMED" };
  it.each([
    ["begin", "refused", journalFailed, true, null, 0],
    ["begin", "unknown", unconfirmed, false, null, 0],
    ["begin", "lost", unconfirmed, false, "prepared", 0],
    ["intent", "refused", unconfirmed, false, "prepared", 0],
    ["intent", "unknown", unconfirmed, false, "prepared", 0],
    ["intent", "lost", unconfirmed, false, "dispatch_intent", 0],
    ["finish", "refused", unconfirmed, false, "dispatch_intent", 1],
    ["finish", "unknown", unconfirmed, false, "dispatch_intent", 1],
    ["finish", "lost", unconfirmed, false, "result_retained", 1],
  ] as const)(
    "%s answered %s",
    async (step, fault, answer, ready, held, sends) => {
      const f = await deepFixture();
      const id = randomUUID();
      f.ledger.faults.set(step, fault);
      expect(await f.run(id)).toEqual(answer);
      expect(f.state.recoveryReady).toBe(ready);
      expect(phase(f, id)).toBe(held);
      expect(f.send).toHaveBeenCalledTimes(sends);
      expect(f.state.recoverable).toEqual([]);
      expect(await f.operationLedger.saved()).toBe(fault === "refused");
    },
  );

  it("touches no route when the target changed while the attempt was stored", async () => {
    const f = await deepFixture();
    const id = randomUUID();
    f.ledger.script(
      { phase: "not_attempted", event: "session" },
      {
        state: "failed_before_submit",
        code: "CHATGPT_SUBMIT_UNAVAILABLE",
      },
    );
    const begin = f.ledger.bridge.begin;
    let release!: () => void;
    const held = new Promise<void>((resolve) => (release = resolve));
    f.ledger.bridge.begin = async (...args) => {
      await held;
      return begin(...args);
    };
    const running = f.run(id);
    await new Promise((resolve) => setTimeout(resolve, 10));
    f.state.section = "computer";
    release();
    expect(await running).toMatchObject({
      ok: true,
      evidence: { state: "failed_before_submit" },
    });
    expect(f.route.runReadonlyTask).not.toHaveBeenCalled();
    expect(f.ledger.calls).toEqual(["begin", "finish"]);
    expect(phase(f, id)).toBe("result_retained");
  });

  it("never finishes or re-asks when the permit call itself throws", async () => {
    const f = await deepFixture();
    const id = randomUUID();
    const permit = vi
      .spyOn(f.operationLedger, "permit")
      .mockRejectedValueOnce(new Error("lost"));
    f.route.runReadonlyTask.mockImplementationOnce(
      async (_prompt, _a, observer) => {
        await expect(
          (observer as DeepObserver).onDispatchIntent(),
        ).rejects.toThrow("lost");
        await expect(
          (observer as DeepObserver).onDispatchIntent(),
        ).rejects.toThrow("DEEP_TEST_UNAVAILABLE");
        return unsent;
      },
    );
    expect(await f.run(id)).toEqual(unconfirmed);
    expect(permit).toHaveBeenCalledOnce();
    expect(f.ledger.calls).toEqual(["begin"]);
    expect(f.send).not.toHaveBeenCalled();
  });

  it("sends nothing on an intent that another call stored", async () => {
    const f = await deepFixture();
    const id = randomUUID();
    f.route.runReadonlyTask.mockImplementationOnce(async (_p, _a, observer) => {
      await f.operationLedger.permit(id);
      await (observer as DeepObserver).onDispatchIntent();
      f.send("never");
      observer.onCheckPhase("submitted");
      return sendRequested;
    });
    expect(await f.run(id)).toEqual(unconfirmed);
    expect(f.send).not.toHaveBeenCalled();
    expect(phase(f, id)).toBe("dispatch_intent");
  });
});
