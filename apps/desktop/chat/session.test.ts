import { describe, expect, it, vi } from "vitest";
import type { ChatGptTaskJournalResult } from "../../../src/apps/desktop/chatgpt/record";
import {
  createChatGptSession,
  type ChatGptSessionFailureCode,
  type ChatGptSessionPorts,
} from "./session";
import type { RetainedConversation } from "./retained";

// The ChatGPT session state over scripted owners. Main's `let`s are fields the
// ports read afresh and write through the setters, Go's saved conversation,
// route, journal and dialog are fakes, and every effect appends to one ordered
// log. No window, provider, journal file or installed profile runs.
type Failure = Readonly<{ failure: ChatGptSessionFailureCode }>;
type Saved = Pick<
  RetainedConversation,
  "view" | "continuity" | "refusal" | "retain"
>;
type View = ReturnType<Saved["view"]>;

const conversationUrl = "https://chatgpt.com/c/abc";

function journalResult(
  state: ChatGptTaskJournalResult["state"],
  code: string | null = null,
): ChatGptTaskJournalResult {
  return {
    state,
    code,
    deltaCount: 0,
    observedCharacters: 0,
    attachmentCount: 0,
    totalBytes: 0,
    stagingCleanup: null,
  };
}

function build(
  options: Readonly<{
    view?: View;
    continuity?: ReturnType<Saved["continuity"]>;
    refusal?: ReturnType<Saved["refusal"]>;
    retain?: Saved["retain"];
    route?: { currentConversationUrl: () => string | null } | null;
    readonly?: boolean;
    direct?: boolean;
  }> = {},
) {
  const events: string[] = [];
  const state = {
    view: options.view ?? ("new" as View),
    route:
      options.route === undefined
        ? { currentConversationUrl: () => conversationUrl as string | null }
        : options.route,
    readonly: options.readonly ?? false,
    direct: options.direct ?? false,
  };
  const retain = vi.fn(
    options.retain ?? (() => Promise.resolve("retained" as const)),
  );
  const ports: ChatGptSessionPorts<Failure> = {
    retainedConversation: {
      view: () => state.view,
      continuity: () => options.continuity ?? "not_observed",
      refusal: () => options.refusal ?? null,
      retain,
    },
    chatGptRoute: () => state.route,
    goReadonlyConversation: () => (state.readonly ? {} : null),
    directChatStart: () => (state.direct ? {} : null),
    activeDesktopIdentity: { chatGptPartition: "persist:farol-test" },
    buildIdentity: { buildId: "build-7" },
    configurationFailure: (error) => ({ failure: error }),
  };
  return {
    state,
    events,
    retain,
    subject: createChatGptSession(ports),
  };
}

describe("conversation state", () => {
  it("shows what Go last answered, read afresh at every call", () => {
    const { subject, state } = build({ continuity: "retained" });
    expect(subject.conversationState()).toBe("new");
    state.view = "retained";
    expect(subject.conversationState()).toBe("retained");
    state.view = "unavailable";
    expect(subject.conversationState()).toBe("unavailable");
    expect(subject.continuity()).toBe("retained");
  });
});

describe("conversation admission failure", () => {
  it.each([{ readonly: true }, { direct: true }])(
    "puts a running conversation %o before the record",
    (busy) => {
      const { subject } = build({
        ...busy,
        refusal: "CHATGPT_CONVERSATION_STATE_FAILED",
      });
      expect(subject.admissionFailure()).toEqual({
        failure: "CHATGPT_TASK_IN_PROGRESS",
      });
    },
  );

  it.each([
    "CHATGPT_CONVERSATION_STATE_FAILED",
    "CHATGPT_CONVERSATION_REVIEW_REQUIRED",
  ] as const)("refuses as Go says: %s", (refusal) => {
    const { subject } = build({ refusal });
    expect(subject.admissionFailure()).toEqual({ failure: refusal });
  });

  it("admits where Go refuses nothing", () => {
    const { subject, state } = build();
    expect(subject.admissionFailure()).toBeNull();
    state.readonly = true;
    expect(subject.admissionFailure()).toEqual({
      failure: "CHATGPT_TASK_IN_PROGRESS",
    });
  });
});

describe("app pre-submit observation", () => {
  it.each([
    "CHATGPT_APP_SELECTION_MISSING",
    "CHATGPT_APP_SELECTION_AMBIGUOUS",
    "CHATGPT_APP_SELECTION_CONFLICT",
    "CHATGPT_APP_SELECTION_LOST",
    "CHATGPT_COMPOSER_DRAFT_PRESENT",
  ])("reports %s as an authenticated binding block", (code) => {
    const { subject } = build();
    expect(
      subject.journalObservation(journalResult("failed_before_submit", code)),
    ).toEqual({
      state: "authenticated",
      profile: "chatgpt.app-partition/1",
      runtimeGeneration: "persist:farol-test:build-7",
      buildId: "build-7",
      protocol: "chatgpt-page-app-binding-block/1",
    });
  });

  it.each([null, "CHATGPT_PAGE_UNREACHABLE", "", "chatgpt_app_selection_lost"])(
    "reports no binding block for %o",
    (code) => {
      const { subject } = build();
      expect(
        subject.journalObservation(journalResult("failed_before_submit", code))
          .state,
      ).not.toBe("authenticated");
    },
  );
});

describe("journal observation", () => {
  it("reports a completed task as authenticated recovery", () => {
    const { subject } = build();
    expect(subject.journalObservation(journalResult("completed"))).toEqual({
      state: "authenticated",
      profile: "chatgpt.app-partition/1",
      runtimeGeneration: "persist:farol-test:build-7",
      buildId: "build-7",
      protocol: "chatgpt-page-task-recovery/1",
    });
  });

  it("reports a task that found no account as signed out", () => {
    const { subject } = build();
    expect(
      subject.journalObservation(journalResult("not_authenticated")),
    ).toEqual({ state: "signed_out" });
  });

  it("keeps an unknown outcome unknown whatever the code", () => {
    const { subject } = build();
    expect(
      subject.journalObservation(
        journalResult("outcome_unknown", "CHATGPT_APP_SELECTION_LOST"),
      ),
    ).toEqual({ state: "outcome_unknown" });
  });

  it("reports a binding block before the submit as the binding block", () => {
    const { subject } = build();
    expect(
      subject.journalObservation(
        journalResult("failed_before_submit", "CHATGPT_COMPOSER_DRAFT_PRESENT"),
      ),
    ).toMatchObject({
      state: "authenticated",
      protocol: "chatgpt-page-app-binding-block/1",
    });
  });

  it("reports an unreachable page", () => {
    const { subject } = build();
    expect(
      subject.journalObservation(
        journalResult("failed_before_submit", "CHATGPT_PAGE_UNREACHABLE"),
      ),
    ).toEqual({ state: "unreachable" });
  });

  it.each([
    ["failed_before_submit", "CHATGPT_SOMETHING_ELSE"],
    ["failed_before_submit", null],
    ["send_requested", null],
    ["send_requested", "CHATGPT_PAGE_UNREACHABLE"],
  ] as const)(
    "reports %s / %s as unsupported or unreachable by code",
    (state, code) => {
      const { subject } = build();
      expect(subject.journalObservation(journalResult(state, code))).toEqual(
        code === "CHATGPT_PAGE_UNREACHABLE"
          ? { state: "unreachable" }
          : { state: "unsupported" },
      );
    },
  );
});

describe("conversation retention", () => {
  // The one command that finishes the task, with the page it is given.
  const finishing = () => vi.fn(async () => null);

  it.each([
    "completed",
    "outcome_unknown",
    "not_authenticated",
    "failed_before_submit",
  ] as const)(
    "finishes a task that ended %s with what the page shows",
    async (outcome) => {
      const { subject, retain } = build({
        retain: async (_outcome, send) => (await send(true), "retained"),
      });
      const finish = finishing();
      await expect(subject.retain(outcome, finish)).resolves.toBe("retained");
      expect(retain).toHaveBeenCalledExactlyOnceWith(
        outcome,
        expect.any(Function),
      );
      expect(finish).toHaveBeenCalledExactlyOnceWith({
        routed: true,
        address: conversationUrl,
      });
    },
  );

  it.each([
    [
      "names no address the route does not have",
      { currentConversationUrl: () => null },
      { routed: true },
    ],
    ["says that the page is gone", null, { routed: false }],
    [
      "takes a route that cannot answer for a page that is gone",
      {
        currentConversationUrl: () => {
          throw new Error("ROUTE_GONE");
        },
      },
      { routed: false },
    ],
  ])("%s", async (_name, route, page) => {
    const { subject } = build({
      route,
      retain: async (_outcome, send) => (await send(true), "unavailable"),
    });
    const finish = finishing();
    await expect(subject.retain("completed", finish)).resolves.toBe(
      "unavailable",
    );
    expect(finish).toHaveBeenCalledExactlyOnceWith(page);
  });

  it("gives no page where the conversation may not be changed", async () => {
    const { subject } = build({
      retain: async (_outcome, send) => (await send(false), "unavailable"),
    });
    const finish = finishing();
    await subject.retain("completed", finish);
    expect(finish).toHaveBeenCalledExactlyOnceWith(null);
  });
});
