import { describe, expect, it } from "vitest";
import {
  DEFAULT_TASK_TIMEOUT_MS,
  PING_BUDGET_MS,
  SUBMIT_WINDOW_MS,
  activationDecision,
  appBindingRefusal,
  appVerificationRefusal,
  initialReadinessRefusal,
  isTaskDocumentUnavailable,
  isValidAppTargetName,
  preparedTaskDecision,
  readinessRefusal,
  remainingMs,
  submissionMayHaveOccurred,
  taskCallRefusal,
  taskDeadline,
  taskInProgressRefusal,
  taskThrowOutcome,
  type SubmissionPhase,
  type TaskCallFacts,
} from "./task";

describe("budgets", () => {
  it("keeps the documented constants", () => {
    expect(PING_BUDGET_MS).toBe(15_000);
    expect(DEFAULT_TASK_TIMEOUT_MS).toBe(180_000);
    expect(SUBMIT_WINDOW_MS).toBe(5_000);
  });

  it.each([
    [1_000, true, undefined, 16_000],
    [1_000, true, 60_000, 16_000],
    [1_000, false, undefined, 181_000],
    [1_000, false, 60_000, 61_000],
    [1_000, false, 0, 1_000],
  ])(
    "taskDeadline(now=%i, manual=%s, timeout=%s) is %i",
    (now, manual, timeout, expected) => {
      expect(taskDeadline(now, manual, timeout)).toBe(expected);
    },
  );

  it.each([
    [100, 99, 1],
    [100, 100, 0],
    [100, 101, 0],
    [100, 1_000, 0],
  ])("remainingMs(%i, %i) is %i and never negative", (deadline, now, out) => {
    expect(remainingMs(deadline, now)).toBe(out);
  });

  it("rounds a fractional remaining time up to a whole timer delay", () => {
    expect(remainingMs(100, 0.4)).toBe(100);
    expect(remainingMs(100, 99.9)).toBe(1);
    expect(remainingMs(100, 100.4)).toBe(0);
  });
});

describe("taskCallRefusal", () => {
  const ping: TaskCallFacts = {
    hasAppTarget: true,
    attachmentCount: 0,
    ping: true,
  };
  const ordinary: TaskCallFacts = {
    hasAppTarget: false,
    attachmentCount: 2,
    ping: false,
  };

  it("accepts the two well-formed shapes", () => {
    expect(taskCallRefusal(ping)).toBeNull();
    expect(taskCallRefusal(ordinary)).toBeNull();
  });

  it.each([
    ["no app target", { hasAppTarget: false }],
    ["one attachment", { attachmentCount: 1 }],
  ])("refuses a Ping with %s", (_name, change) => {
    expect(taskCallRefusal({ ...ping, ...change })).toBe(
      "CHATGPT_SUBMIT_UNAVAILABLE",
    );
  });
});

describe("app target and admission", () => {
  it.each([
    ["Farol", true],
    ["a", true],
    ["0", true],
    ["My App_1.2-x", true],
    ["a".repeat(64), true],
    ["a".repeat(65), false],
    ["", false],
    [" lead", false],
    [".dot", false],
    ["-dash", false],
    ["bad/name", false],
    ["line\nbreak", false],
    ["tail\n", false],
    ["émoji", false],
  ])("isValidAppTargetName(%j) is %s", (name, ok) => {
    expect(isValidAppTargetName(name)).toBe(ok);
  });

  it.each([
    [false, null],
    [true, "CHATGPT_TASK_IN_PROGRESS"],
  ])("taskInProgressRefusal(inFlight=%s) is %s", (taskInFlight, out) => {
    expect(taskInProgressRefusal({ taskInFlight })).toBe(out);
  });
});

describe("readiness", () => {
  it("passes an authenticated page", () => {
    expect(
      initialReadinessRefusal({ state: "authenticated", code: null }),
    ).toBeNull();
  });

  it("answers a signed-out page as not authenticated", () => {
    expect(
      initialReadinessRefusal({
        state: "signed_out",
        code: "CHATGPT_SIGN_IN_REQUIRED",
      }),
    ).toEqual({
      state: "not_authenticated",
      code: "CHATGPT_SIGN_IN_REQUIRED",
    });
  });

  it("keeps the unreachable code and reads anything else as unrecognized", () => {
    expect(
      initialReadinessRefusal({
        state: "unreachable",
        code: "CHATGPT_PAGE_UNREACHABLE",
      }),
    ).toEqual({
      state: "failed_before_submit",
      code: "CHATGPT_PAGE_UNREACHABLE",
    });
    expect(
      initialReadinessRefusal({
        state: "unsupported",
        code: "CHATGPT_UI_UNRECOGNIZED",
      }),
    ).toEqual({
      state: "failed_before_submit",
      code: "CHATGPT_UI_UNRECOGNIZED",
    });
    // An unreachable state without the unreachable code is not that code.
    expect(
      initialReadinessRefusal({ state: "unreachable", code: null }),
    ).toEqual({
      state: "failed_before_submit",
      code: "CHATGPT_UI_UNRECOGNIZED",
    });
  });

  it.each([
    ["signed_out", "not_authenticated", "CHATGPT_SIGN_IN_REQUIRED"],
    ["unreachable", "failed_before_submit", "CHATGPT_UI_UNRECOGNIZED"],
    ["unsupported", "failed_before_submit", "CHATGPT_UI_UNRECOGNIZED"],
    ["authenticated", "failed_before_submit", "CHATGPT_UI_UNRECOGNIZED"],
    [undefined, "failed_before_submit", "CHATGPT_UI_UNRECOGNIZED"],
  ] as const)("readinessRefusal(%s) is %s / %s", (observed, state, code) => {
    expect(readinessRefusal(observed)).toEqual({ state, code });
  });
});

describe("app binding", () => {
  const blocked = (
    reason:
      | "missing"
      | "ambiguous"
      | "conflict"
      | "draft_present"
      | "selection_not_observed",
  ) => ({ state: "blocked" as const, reason });

  it.each([
    [{ state: "bound" as const }, null],
    [{ state: "navigated" as const }, "CHATGPT_TASK_NAVIGATED_BEFORE_SUBMIT"],
    [blocked("missing"), "CHATGPT_APP_SELECTION_MISSING"],
    [blocked("ambiguous"), "CHATGPT_APP_SELECTION_AMBIGUOUS"],
    [blocked("conflict"), "CHATGPT_APP_SELECTION_CONFLICT"],
    [blocked("draft_present"), "CHATGPT_COMPOSER_DRAFT_PRESENT"],
    [blocked("selection_not_observed"), "CHATGPT_APP_SELECTION_LOST"],
  ])("appBindingRefusal(%j) is %s", (binding, out) => {
    expect(appBindingRefusal(binding)).toBe(out);
  });

  it.each([
    [{ state: "bound" as const }, null],
    [{ state: "navigated" as const }, "CHATGPT_TASK_NAVIGATED_BEFORE_SUBMIT"],
    [blocked("missing"), "CHATGPT_APP_SELECTION_LOST"],
    [blocked("selection_not_observed"), "CHATGPT_APP_SELECTION_LOST"],
    [blocked("ambiguous"), "CHATGPT_APP_SELECTION_AMBIGUOUS"],
    [blocked("conflict"), "CHATGPT_APP_SELECTION_CONFLICT"],
    [blocked("draft_present"), "CHATGPT_COMPOSER_DRAFT_PRESENT"],
  ])("appVerificationRefusal(%j) is %s", (binding, out) => {
    expect(appVerificationRefusal(binding)).toBe(out);
  });
});

describe("preparedTaskDecision", () => {
  const snapshot = {
    ready: true,
    preparedComposerText: "hello",
    baselineAssistantCount: 0,
    baselineUserCount: 0,
    baselineMessageIds: [],
  };
  const plain = { requiresComposerText: false };
  const fenced = { requiresComposerText: true };

  it.each([
    [{ navigated: true as const }, "CHATGPT_TASK_NAVIGATED_BEFORE_SUBMIT"],
    [{ appSelectionLost: true as const }, "CHATGPT_APP_SELECTION_LOST"],
    [{ draftPresent: true as const }, "CHATGPT_COMPOSER_DRAFT_PRESENT"],
  ])("a page refusal %j refuses as %s", (prepared, code) => {
    expect(preparedTaskDecision(prepared, plain)).toEqual({
      kind: "refused",
      code,
    });
    expect(preparedTaskDecision(prepared, fenced)).toEqual({
      kind: "refused",
      code,
    });
  });

  it("is unavailable when the composer is not ready", () => {
    expect(preparedTaskDecision({ ...snapshot, ready: false }, plain)).toEqual({
      kind: "unavailable",
    });
  });

  it("requires the text fence only when asked to", () => {
    const { preparedComposerText: _text, ...unfenced } = snapshot;
    expect(preparedTaskDecision(unfenced, fenced)).toEqual({
      kind: "unavailable",
    });
    expect(preparedTaskDecision(unfenced, plain)).toEqual({
      kind: "ready",
      task: unfenced,
    });
    // An empty fence is still a fence.
    expect(
      preparedTaskDecision({ ...snapshot, preparedComposerText: "" }, fenced),
    ).toEqual({
      kind: "ready",
      task: { ...snapshot, preparedComposerText: "" },
    });
  });

  it("hands back the snapshot when ready", () => {
    expect(preparedTaskDecision(snapshot, fenced)).toEqual({
      kind: "ready",
      task: snapshot,
    });
  });
});

describe("the Send click", () => {
  it.each([
    [{ navigated: true as const }, "CHATGPT_TASK_NAVIGATED_BEFORE_SUBMIT"],
    [{ appSelectionLost: true as const }, "CHATGPT_APP_SELECTION_LOST"],
    [{ draftPresent: true as const }, "CHATGPT_COMPOSER_DRAFT_PRESENT"],
  ])("an in-page refusal %j refuses as %s", (activated, code) => {
    expect(activationDecision(activated)).toEqual({ kind: "refused", code });
  });

  it("is activated only on a positive acknowledgement", () => {
    expect(activationDecision({ activated: true })).toEqual({
      kind: "activated",
    });
    expect(activationDecision({ activated: false })).toEqual({
      kind: "not_activated",
    });
  });
});

describe("a throw never undoes a send", () => {
  const phases: SubmissionPhase[] = [
    "not_attempted",
    "awaiting_acknowledgement",
    "submitted",
  ];

  it.each([
    ["not_attempted", false],
    ["awaiting_acknowledgement", true],
    ["submitted", true],
  ] as const)("submissionMayHaveOccurred(%s) is %s", (phase, may) => {
    expect(submissionMayHaveOccurred(phase)).toBe(may);
  });

  it.each(["awaiting_acknowledgement", "submitted"] as const)(
    "is outcome_unknown, never failed_before_submit, in phase %s",
    (phase) => {
      expect(taskThrowOutcome({ phase, documentChanged: false })).toEqual({
        state: "outcome_unknown",
        code: "CHATGPT_TASK_ERROR",
      });
      expect(taskThrowOutcome({ phase, documentChanged: true })).toEqual({
        state: "outcome_unknown",
        code: "CHATGPT_TASK_PAGE_LOST",
      });
    },
  );

  it("is failed_before_submit only while nothing was attempted", () => {
    expect(
      taskThrowOutcome({ phase: "not_attempted", documentChanged: false }),
    ).toEqual({
      state: "failed_before_submit",
      code: "CHATGPT_SUBMIT_UNAVAILABLE",
    });
    expect(
      taskThrowOutcome({ phase: "not_attempted", documentChanged: true }),
    ).toEqual({
      state: "failed_before_submit",
      code: "CHATGPT_TASK_NAVIGATED_BEFORE_SUBMIT",
    });
  });

  // `notDispatched` is the runner's own refusal to issue a script: nothing
  // reached the page. It lowers only the awaiting window, never a Send that
  // was already acknowledged, and never anything else.
  it.each([
    ["not_attempted", false, "failed_before_submit"],
    ["not_attempted", true, "failed_before_submit"],
    ["awaiting_acknowledgement", false, "outcome_unknown"],
    ["awaiting_acknowledgement", true, "failed_before_submit"],
    ["submitted", false, "outcome_unknown"],
    ["submitted", true, "outcome_unknown"],
  ] as const)(
    "phase %s with notDispatched=%s is %s",
    (phase, notDispatched, state) => {
      for (const documentChanged of [false, true]) {
        const outcome = taskThrowOutcome({
          phase,
          documentChanged,
          notDispatched,
        });
        expect(outcome.state).toBe(state);
        if (state === "failed_before_submit")
          expect(outcome.code).toBe(
            documentChanged
              ? "CHATGPT_TASK_NAVIGATED_BEFORE_SUBMIT"
              : "CHATGPT_SUBMIT_UNAVAILABLE",
          );
      }
    },
  );

  it("only the attempted phases ever classify as unknown", () => {
    for (const phase of phases) {
      for (const documentChanged of [false, true]) {
        const outcome = taskThrowOutcome({ phase, documentChanged });
        expect(outcome.state === "outcome_unknown").toBe(
          phase !== "not_attempted",
        );
      }
    }
  });

  it.each([
    [new Error("ChatGPT task document unavailable"), true],
    [new Error("ChatGPT task document unavailable."), false],
    [new Error("CHATGPT_TASK_CANCELLED"), false],
    ["ChatGPT task document unavailable", false],
    [{ message: "ChatGPT task document unavailable" }, false],
    [null, false],
  ])("isTaskDocumentUnavailable(%j) is %s", (error, out) => {
    expect(isTaskDocumentUnavailable(error)).toBe(out);
  });
});
