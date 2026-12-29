import { describe, expect, it, vi } from "vitest";
import {
  scriptedChatgptPorts,
  steadyRecord,
} from "../../../tests/support/chatgpt-configuration-ports";
import { ledgerBridge } from "../../../tests/support/ledger";
import { createOperationLedger } from "../chat/task/ledger";
import {
  failureOf,
  sliceScene,
} from "../../../tests/support/chatgpt-configuration-slice";
import {
  openAdmission,
  openFacts,
} from "../../../tests/support/desktop-admission";
import type { Entry } from "../host/computer/facts";
import type { RetainedConversation } from "../chat/history/retained";
import { createChatgptConversation } from "./conversation";
import type { GoReadonlyConversation } from "./ports";

// Command routing, refusal order and effect order only; no Go core, ledger or
// real ChatGPT page is involved.
const operationId = "00000000-0000-4000-8000-000000000001";
const handleId = "00000000-0000-4000-8000-000000000004";

function scene(admission?: ReturnType<typeof openAdmission>) {
  const own = sliceScene();
  const base = { ...own, admission: admission ?? own.admission };
  const state = {
    route: null as unknown,
    core: { id: "core" } as unknown,
    active: null as GoReadonlyConversation | null,
    recoverable: null as { operationId: string; result: unknown } | null,
    persisted: false,
    pendingReadonly: null as unknown,
  };
  const route = {
    resetConversation: vi.fn(() => {
      base.events.push("route.reset");
    }),
  };
  const retained = {
    remove: vi.fn<RetainedConversation["remove"]>(async () => {
      base.events.push("record.remove");
      return { dismissed: null };
    }),
  };
  const ledger = ledgerBridge({
    acknowledge: async (_attempt, id) => {
      base.events.push(`ledger.ack:${id}`);
      return { status: "done", value: {} as never };
    },
  });
  state.route = route;
  const ports = scriptedChatgptPorts({
    configuration: () => base.configuration as never,
    chatGptRoute: () => state.route as never,
    desktopGoCore: () => state.core as never,
    directChatStart: () => null,
    goReadonlyConversation: () => state.active,
    setGoReadonlyConversation: (value) => {
      state.active = value;
    },
    pendingChatGptReadonlyTask: () => state.pendingReadonly as never,
    recoverableChatGptTask: () => state.recoverable as never,
    setRecoverableChatGptTask: (value) => {
      state.recoverable = value as never;
      base.events.push("recoverable:cleared");
    },
    recoverableChatGptObservationPersisted: () => state.persisted,
    setRecoverableChatGptObservationPersisted: (value) => {
      state.persisted = value;
    },
    retainedConversation: steadyRecord(retained.remove),
    operationLedger: createOperationLedger(() => ledger),
    desktopAdmission: base.admission,
    configurationFailure: base.failure,
    chatGptConversationContinuity: () => "not_observed",
    chatGptJournalObservation: (result) => ({ journal: result }),
  });
  return {
    ...base,
    state,
    route,
    retained,
    ledger,
    handler: createChatgptConversation(ports),
  };
}

describe("conversation slice", () => {
  it("refuses a start without a retained inspection", async () => {
    const s = scene();
    const result = await s.handler.configureConversation({
      kind: "chatgpt.start-conversation",
      operationId,
      confirmationId: "00000000-0000-4000-8000-000000000003",
      prompt: "hello",
    });
    expect(failureOf(result)).toBe("CHATGPT_CONVERSATION_REFUSED");
  });

  it("refuses a readonly conversation command for another operation", async () => {
    const s = scene();
    s.state.active = {
      pending: null,
      operationId: "00000000-0000-4000-8000-000000000009",
      core: s.state.core as never,
      client: {} as never,
      start: Promise.resolve(s.failure("SETTINGS_UNAVAILABLE")),
    };
    const result = await s.handler.configureConversation({
      kind: "chatgpt.observe-readonly-conversation",
      operationId,
      handleId,
      cursor: "0",
    });
    expect(failureOf(result)).toBe("CHATGPT_CONVERSATION_REFUSED");
  });

  it("refuses recovery without a retained result", async () => {
    const s = scene();
    const result = await s.handler.configureConversation({
      kind: "chatgpt.recover-task-result",
    });
    expect(failureOf(result)).toBe("CHATGPT_TASK_RESULT_NOT_FOUND");
  });

  it("refuses a reset while the chat lane is occupied", async () => {
    const s = scene();
    const lane = s.admission.reserveAdmitted("chatgpt-task");
    expect(
      failureOf(
        await s.handler.configureConversation({
          kind: "chatgpt.reset-conversation",
        }),
      ),
    ).toBe("CHATGPT_TASK_IN_PROGRESS");
    expect(s.retained.remove).not.toHaveBeenCalled();
    lane.release();
  });

  it.each([
    "CHATGPT_TASK_IN_PROGRESS",
    "CHATGPT_TASK_PREVIEW_PENDING",
    "CHATGPT_TASK_REQUIRES_REVIEW",
  ] as const)(
    "shows Go's reset refusal %s and stays on the page",
    async (code) => {
      const s = scene();
      s.state.pendingReadonly = { operationId };
      s.snapshot.settings.setup.chatgpt.outcomeUnknown = true;
      s.retained.remove.mockResolvedValueOnce(code);
      expect(
        failureOf(
          await s.handler.configureConversation({
            kind: "chatgpt.reset-conversation",
          }),
        ),
      ).toBe(code);
      expect(s.retained.remove).toHaveBeenCalledOnce();
      expect(s.route.resetConversation).not.toHaveBeenCalled();
      expect(s.admission.occupied("chatgpt-task")).toBe(false);
    },
  );

  it("keeps the page and the result when removal is unconfirmed", async () => {
    const s = scene();
    s.state.recoverable = { operationId, result: {} };
    s.retained.remove.mockResolvedValueOnce(null);
    const result = await s.handler.configureConversation({
      kind: "chatgpt.reset-conversation",
    });
    expect(failureOf(result)).toBe("CHATGPT_CONVERSATION_STATE_FAILED");
    expect(s.state.recoverable?.operationId).toBe(operationId);
    expect(s.route.resetConversation).not.toHaveBeenCalled();
    expect(s.retained.remove).toHaveBeenCalledOnce();
  });

  it("removes the record, then leaves the page", async () => {
    const s = scene();
    const result = await s.handler.configureConversation({
      kind: "chatgpt.reset-conversation",
    });
    expect(result).toMatchObject({
      ok: true,
      evidence: { kind: "chatgpt.conversation-reset", state: "new" },
    });
    expect(s.events).toEqual(["record.remove", "route.reset"]);
  });

  it("refuses an acknowledgement that the ledger refuses", async () => {
    const s = scene();
    s.ledger.acknowledge.mockResolvedValue({
      status: "refused",
      code: "CHATGPT_TASK_JOURNAL_FAILED",
    });
    const result = await s.handler.configureConversation({
      kind: "chatgpt.ack-task-result",
      operationId,
    });
    expect(failureOf(result)).toBe("CHATGPT_TASK_JOURNAL_FAILED");
  });

  it("records the retained observation once before acknowledging delivery", async () => {
    const s = scene();
    s.state.recoverable = { operationId, result: { text: "done" } };
    await s.handler.configureConversation({
      kind: "chatgpt.ack-task-result",
      operationId,
    });
    expect(s.events).toEqual([
      'recordChatGptObservation:{"journal":{"text":"done"}}',
      `ledger.ack:${operationId}`,
      "recoverable:cleared",
    ]);
    expect(s.state.persisted).toBe(false);
  });

  describe("a follow-up", () => {
    const follow = {
      kind: "chatgpt.follow-readonly-conversation",
      operationId,
      handleId,
      prompt: "and then?",
    } as const;
    const idle = {
      chatGptReadonlyTask: () => false,
      directChatStart: () => false,
      workspaceEdit: () => false,
      connectorStart: () => false,
      engineRestart: () => false,
      engineDown: () => false,
    };
    // Go's entry of the task, and what the page was asked.
    function asked(entry: Entry) {
      const enter = vi.fn(async () => entry);
      const s = scene(openAdmission(idle, { ...openFacts(), enter }));
      const page = vi.fn(async (): Promise<never> => {
        throw new Error("the page was not to answer");
      });
      s.state.active = {
        pending: null,
        operationId,
        core: s.state.core as never,
        client: { follow: page } as never,
        start: Promise.resolve(s.failure("SETTINGS_UNAVAILABLE")),
      };
      return { ...s, enter, page };
    }

    it("reaches nothing while Go holds tasks off, and may be asked again", async () => {
      const s = asked({ entered: false, code: "AUTHORITY_CHANGE_IN_PROGRESS" });
      for (let times = 0; times < 2; times += 1)
        expect(failureOf(await s.handler.configureConversation(follow))).toBe(
          "AUTHORITY_CHANGE_IN_PROGRESS",
        );
      expect(s.enter).toHaveBeenCalledTimes(2);
      expect(s.page).not.toHaveBeenCalled();
      expect(s.admission.occupied("chatgpt-task")).toBe(false);
      // The conversation stays, and with it the prompt in the window.
      expect(s.state.active).not.toBeNull();
    });

    it("is found by a drain that begins while it runs", async () => {
      const leave = vi.fn(async () => undefined);
      const s = asked({ entered: true, leave });
      let fail!: () => void;
      s.page.mockImplementation(
        () =>
          new Promise<never>((_, reject) => {
            fail = () => reject(new Error("lost"));
          }),
      );
      const running = s.handler.configureConversation(follow);
      await vi.waitFor(() => expect(s.page).toHaveBeenCalledOnce());
      expect(s.enter).toHaveBeenCalledWith("chatgpt-task");
      // Go has it, and an update asks Go.
      await s.admission.settled();
      expect(leave).not.toHaveBeenCalled();
      // One turn at a time.
      expect(failureOf(await s.handler.configureConversation(follow))).toBe(
        "CHATGPT_TASK_IN_PROGRESS",
      );
      fail();
      expect(failureOf(await running)).toBe("CHATGPT_CONVERSATION_UNCONFIRMED");
      expect(s.page).toHaveBeenCalledOnce();
      await s.admission.settled();
      expect(leave).toHaveBeenCalledOnce();
    });
  });
});
