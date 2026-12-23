import type { BrowserWindow, OpenDialogOptions } from "electron";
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

const operationId = "7d9a9a52-5d7c-4d6b-9d1e-0c9c5a0f4a11";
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
    discard?: ChatGptSessionPorts<Failure>["operationLedger"]["discard"];
    window?: BrowserWindow | null;
    env?: Record<string, string | undefined>;
    dialog?: (
      window: BrowserWindow,
      options: OpenDialogOptions,
    ) => Promise<{ canceled: boolean; filePaths: string[] }>;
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
    window: options.window ?? null,
    env: options.env ?? {},
  };
  const retain = vi.fn(
    options.retain ?? (() => Promise.resolve("retained" as const)),
  );
  const dialog = vi.fn(
    options.dialog ??
      (() => Promise.resolve({ canceled: true, filePaths: [] as string[] })),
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
    operationLedger: {
      discard:
        options.discard ??
        (async () => ({ status: "done", value: {} as never })),
    },
    window: () => state.window,
    activeDesktopIdentity: { chatGptPartition: "persist:farol-test" },
    buildIdentity: { buildId: "build-7" },
    configurationFailure: (error) => ({ failure: error }),
    showOpenDialog: dialog,
    env: state.env,
  };
  return {
    state,
    events,
    dialog,
    retain,
    subject: createChatGptSession(ports),
  };
}

const ownerWindow = { id: "owner" } as unknown as BrowserWindow;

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
    expect(subject.preSubmitObservation(code)).toEqual({
      state: "authenticated",
      profile: "chatgpt.app-partition/1",
      runtimeGeneration: "persist:farol-test:build-7",
      buildId: "build-7",
      protocol: "chatgpt-page-app-binding-block/1",
    });
  });

  it.each([null, "CHATGPT_PAGE_UNREACHABLE", "", "chatgpt_app_selection_lost"])(
    "reports nothing for %o",
    (code) => {
      const { subject } = build();
      expect(subject.preSubmitObservation(code)).toBeNull();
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
  it.each([
    "completed",
    "outcome_unknown",
    "not_authenticated",
    "failed_before_submit",
  ] as const)(
    "tells Go how the task ended (%s) and what the page showed",
    async (outcome) => {
      const { subject, retain } = build();
      await expect(subject.retain(operationId, outcome)).resolves.toBe(
        "retained",
      );
      expect(retain.mock.calls).toEqual([
        [{ operationId, outcome, routed: true, address: conversationUrl }],
      ]);
    },
  );

  it("names no address the route does not have", async () => {
    const { subject, retain } = build({
      route: { currentConversationUrl: () => null },
    });
    await subject.retain(operationId, "completed");
    expect(retain.mock.calls).toEqual([
      [{ operationId, outcome: "completed", routed: true }],
    ]);
  });

  it("says that the page is gone", async () => {
    const { subject, retain } = build({
      route: null,
      retain: () => Promise.resolve("unavailable"),
    });
    await expect(subject.retain(operationId, "completed")).resolves.toBe(
      "unavailable",
    );
    expect(retain.mock.calls).toEqual([
      [{ operationId, outcome: "completed", routed: false }],
    ]);
  });

  it("lets a route that cannot answer reject, with Go not asked", async () => {
    const { subject, retain } = build({
      route: {
        currentConversationUrl: () => {
          throw new Error("ROUTE_GONE");
        },
      },
    });
    await expect(subject.retain(operationId, "completed")).rejects.toThrow(
      "ROUTE_GONE",
    );
    expect(retain).not.toHaveBeenCalled();
  });
});

describe("discarding a prepared task", () => {
  it("asks the ledger once and says that it was discarded", async () => {
    const discard = vi.fn(async () => ({
      status: "done" as const,
      value: {} as never,
    }));
    const { subject } = build({ discard });
    await expect(subject.discardPrepared(operationId)).resolves.toMatchObject({
      status: "done",
    });
    expect(discard).toHaveBeenCalledExactlyOnceWith(null, operationId);
  });

  it.each(["refused", "unknown"] as const)(
    "keeps the answer, and asks once, when the ledger answers %s",
    async (status) => {
      const discard = vi.fn(async () => ({
        status,
        code: "CHATGPT_TASK_JOURNAL_FAILED",
      }));
      const { subject } = build({ discard });
      await expect(subject.discardPrepared(operationId)).resolves.toEqual({
        status,
        code: "CHATGPT_TASK_JOURNAL_FAILED",
      });
      expect(discard).toHaveBeenCalledOnce();
    },
  );
});

describe("attachment selection", () => {
  const e2e = (attachments: string | undefined) => ({
    FAROL_E2E: "1",
    FAROL_E2E_ATTACHMENTS: attachments,
  });

  it("takes one to four absolute paths from the e2e fixture, without a dialog", async () => {
    for (const paths of [
      ["/tmp/a.txt"],
      ["/tmp/a.txt", "/tmp/b.png", "/tmp/c.pdf", "/tmp/d.md"],
    ]) {
      const { subject, dialog } = build({
        env: e2e(JSON.stringify(paths)),
        window: ownerWindow,
      });
      await expect(subject.selectedAttachmentPaths()).resolves.toEqual(paths);
      expect(dialog).not.toHaveBeenCalled();
    }
  });

  it.each([
    ["missing", undefined],
    ["not json", "{"],
    ["not an array", '"/tmp/a.txt"'],
    ["empty", "[]"],
    ["five", JSON.stringify(["/a", "/b", "/c", "/d", "/e"])],
    ["relative", JSON.stringify(["a.txt"])],
    ["one relative of two", JSON.stringify(["/a.txt", "b.txt"])],
    ["not strings", JSON.stringify([1])],
  ])("refuses an e2e fixture that is %s", async (_label, attachments) => {
    const { subject, dialog } = build({
      env: e2e(attachments),
      window: ownerWindow,
    });
    await expect(subject.selectedAttachmentPaths()).resolves.toBe("invalid");
    expect(dialog).not.toHaveBeenCalled();
  });

  it("uses the dialog when the e2e flag is not exactly 1", async () => {
    const { subject, dialog } = build({
      env: { FAROL_E2E: "0", FAROL_E2E_ATTACHMENTS: '["/tmp/a.txt"]' },
      window: ownerWindow,
    });
    await expect(subject.selectedAttachmentPaths()).resolves.toBe("cancelled");
    expect(dialog).toHaveBeenCalledOnce();
  });

  it("refuses without a window and never opens a dialog", async () => {
    const { subject, dialog } = build({ window: null });
    await expect(subject.selectedAttachmentPaths()).resolves.toBe("invalid");
    expect(dialog).not.toHaveBeenCalled();
  });

  it("asks the owner's window with the fixed options", async () => {
    const { subject, dialog } = build({
      window: ownerWindow,
      dialog: () =>
        Promise.resolve({ canceled: false, filePaths: ["/Users/o/a.png"] }),
    });
    await expect(subject.selectedAttachmentPaths()).resolves.toEqual([
      "/Users/o/a.png",
    ]);
    expect(dialog).toHaveBeenCalledExactlyOnceWith(ownerWindow, {
      title: "Choose up to four attachments",
      buttonLabel: "Review Attachments",
      properties: ["openFile", "multiSelections"],
      filters: [
        {
          name: "Supported images and documents",
          extensions: ["png", "jpg", "jpeg", "webp", "pdf", "txt", "md"],
        },
      ],
      securityScopedBookmarks: false,
    });
  });

  it("reports a cancelled dialog, even one that carries paths", async () => {
    const { subject } = build({
      window: ownerWindow,
      dialog: () =>
        Promise.resolve({ canceled: true, filePaths: ["/Users/o/a.png"] }),
    });
    await expect(subject.selectedAttachmentPaths()).resolves.toBe("cancelled");
  });

  it.each([
    [0, "invalid"],
    [5, "invalid"],
  ] as const)("refuses %i chosen files", async (count, expected) => {
    const { subject } = build({
      window: ownerWindow,
      dialog: () =>
        Promise.resolve({
          canceled: false,
          filePaths: Array.from({ length: count }, (_, i) => `/f${i}`),
        }),
    });
    await expect(subject.selectedAttachmentPaths()).resolves.toBe(expected);
  });

  it("accepts four chosen files", async () => {
    const files = ["/a", "/b", "/c", "/d"];
    const { subject } = build({
      window: ownerWindow,
      dialog: () => Promise.resolve({ canceled: false, filePaths: files }),
    });
    await expect(subject.selectedAttachmentPaths()).resolves.toBe(files);
  });

  it("reads the window and the environment afresh", async () => {
    const { subject, state } = build({
      dialog: () => Promise.resolve({ canceled: true, filePaths: [] }),
    });
    await expect(subject.selectedAttachmentPaths()).resolves.toBe("invalid");
    state.window = ownerWindow;
    await expect(subject.selectedAttachmentPaths()).resolves.toBe("cancelled");
  });
});

describe("attachment staging failure", () => {
  it.each([
    ["ATTACHMENT_TYPE_UNSUPPORTED", "CHATGPT_ATTACHMENT_TYPE_UNSUPPORTED"],
    ["ATTACHMENT_TOO_LARGE", "CHATGPT_ATTACHMENT_TOO_LARGE"],
    ["ATTACHMENT_TOTAL_TOO_LARGE", "CHATGPT_ATTACHMENT_TOO_LARGE"],
    ["ATTACHMENT_SOURCE_MISSING", "CHATGPT_ATTACHMENT_REFERENCE_MISSING"],
    ["ATTACHMENT_REFERENCE_MISSING", "CHATGPT_ATTACHMENT_REFERENCE_MISSING"],
    ["ATTACHMENT_REFERENCE_CHANGED", "CHATGPT_ATTACHMENT_REFERENCE_MISSING"],
    ["ATTACHMENT_SELECTION_INVALID", "CHATGPT_ATTACHMENT_SELECTION_INVALID"],
    ["ATTACHMENT_DUPLICATE_NAME", "CHATGPT_ATTACHMENT_SELECTION_INVALID"],
    ["ATTACHMENT_EMPTY", "CHATGPT_ATTACHMENT_SELECTION_INVALID"],
    ["ATTACHMENT_SOURCE_UNSAFE", "CHATGPT_ATTACHMENT_SELECTION_INVALID"],
    ["SOMETHING_ELSE", "CHATGPT_ATTACHMENT_STAGING_FAILED"],
    ["", "CHATGPT_ATTACHMENT_STAGING_FAILED"],
  ])("maps the error %s to %s", (message, failure) => {
    const { subject } = build();
    expect(subject.attachmentStagingFailure(new Error(message))).toEqual({
      failure,
    });
  });

  it.each([
    "ATTACHMENT_TYPE_UNSUPPORTED",
    null,
    undefined,
    { message: "ATTACHMENT_EMPTY" },
  ])("treats %o, which is not an Error, as a staging failure", (error) => {
    const { subject } = build();
    expect(subject.attachmentStagingFailure(error)).toEqual({
      failure: "CHATGPT_ATTACHMENT_STAGING_FAILED",
    });
  });
});
