import { admissionFixture } from "../support/desktop-admission";
import {
  scriptedChatgptPorts,
  steadyRecord,
} from "../support/chatgpt-configuration-ports";
import { deepFixture, type DeepObserver } from "../support/deep-test-fixture";
import { randomUUID } from "node:crypto";
import { expect, it, vi } from "vitest";
import { createOperationLedger } from "../../apps/desktop/chat/task/ledger";
import { ledgerBridge } from "../support/ledger";
import { guidedSettingsFixture } from "../fixtures/guided-onboarding";
import { preparedBridge } from "../support/prepared";
import { ReadConversationClient } from "../../apps/desktop/bridge/chat/conversation";
import type { GoReadonlyConversation } from "../../apps/desktop/configuration/ports";
import { createPreparedTasks } from "../../apps/desktop/chat/task/prepared";
import { createCleanups } from "../../apps/desktop/host/quit/cleanups";
import { createConfigurationChatgpt } from "../../apps/desktop/configuration/chatgpt";

// Exercises the production deep-test host module against a ledger in memory and
// a scripted route. The Go ledger's own rules, its history bound included, are
// its tests'. This does not qualify an Electron view, provider, native connector
// or installation.
const fixture = deepFixture;

it("sends the connection prompt that Go wrote", async () => {
  const f = await fixture();
  expect(await f.run(randomUUID(), "", "connection")).toMatchObject({
    ok: true,
    evidence: { state: "send_requested" },
  });
  expect(f.send).toHaveBeenCalledTimes(1);
  const prompt = f.send.mock.calls[0]![0];
  expect(prompt).toMatch(/^connection check through Farol: /u);
});

it("sends the prompt that Go wrote once and retains the exact result", async () => {
  const f = await fixture();
  const id = randomUUID();
  expect(await f.run(id, "")).toMatchObject({
    ok: true,
    evidence: { state: "send_requested" },
  });
  expect(f.send).toHaveBeenCalledTimes(1);
  const prompt = f.send.mock.calls[0]![0];
  expect(prompt).toBe(`deep check through Farol: ${id}`);
  expect(f.ledger.record(id)).toMatchObject({
    phase: "result_retained",
    result: { state: "send_requested" },
  });
  expect((await f.run(id, "")).ok).toBe(false);
  expect(f.send).toHaveBeenCalledTimes(1);
});
it("refuses a changed connector binding before any send", async () => {
  const f = await fixture();
  f.route.runReadonlyTask.mockImplementationOnce(async (_p, _a, observer) => {
    f.state.binding = { ...f.state.binding };
    await (observer as DeepObserver).onDispatchIntent();
    observer.onCheckPhase("submitted");
    return {
      state: "send_requested",
      code: null,
      deltaCount: 0,
      observedCharacters: 0,
    };
  });
  expect((await f.run(randomUUID(), "")).ok).toBe(false);
  expect(f.send).not.toHaveBeenCalled();
});
it("retains a known refusal when the connector changes after intent but before click", async () => {
  const f = await fixture();
  f.ledger.script(
    { phase: "not_attempted", event: "CHATGPT_SUBMIT_UNAVAILABLE" },
    {
      state: "failed_before_submit",
      code: "CHATGPT_SUBMIT_UNAVAILABLE",
    },
  );
  f.route.runReadonlyTask.mockImplementationOnce(
    async (_prompt, _attachments, observer) => {
      await observer.onDispatchIntent();
      f.state.binding = { ...f.state.binding };
      if (!observer.beforeSend())
        return {
          state: "failed_before_submit",
          code: "CHATGPT_SUBMIT_UNAVAILABLE",
          deltaCount: 0,
          observedCharacters: 0,
        };
      throw Error("unexpected send");
    },
  );
  const id = randomUUID();
  expect(await f.run(id, "")).toMatchObject({
    ok: true,
    evidence: { state: "failed_before_submit" },
  });
  expect(f.send).not.toHaveBeenCalled();
  expect(f.ledger.record(id)).toMatchObject({
    result: { state: "failed_before_submit" },
  });
});
it("waits for the original overlay dismissal before sending exactly once", async () => {
  const f = await fixture();
  f.state.shellOverlay = "task-menu";
  const pending = f.run(randomUUID(), "");
  expect(f.send).not.toHaveBeenCalled();
  setTimeout(() => {
    f.state.shellOverlay = "none";
  }, 30);
  expect(await pending).toMatchObject({
    ok: true,
    evidence: { state: "send_requested" },
  });
  expect(f.send).toHaveBeenCalledTimes(1);
});
it("refuses if the captured document changes while waiting for layout", async () => {
  const f = await fixture();
  f.state.shellOverlay = "task-menu";
  const pending = f.run(randomUUID(), "");
  f.state.targetValid = false;
  f.state.shellOverlay = "none";
  expect((await pending).ok).toBe(false);
  expect(f.route.runReadonlyTask).not.toHaveBeenCalled();
});
it("holds both host admissions through the original in-flight request", async () => {
  const f = await fixture();
  let release!: () => void;
  let started!: () => void;
  const gate = new Promise<void>((resolve) => {
    release = resolve;
  });
  const entered = new Promise<void>((resolve) => {
    started = resolve;
  });
  f.route.runReadonlyTask.mockImplementationOnce(
    async (_prompt, _attachments, observer) => {
      await observer.onDispatchIntent();
      started();
      await gate;
      observer.onCheckPhase("submitted");
      return {
        state: "send_requested",
        code: null,
        deltaCount: 0,
        observedCharacters: 0,
      };
    },
  );
  const pending = f.run(randomUUID(), "");
  await entered;
  expect(f.admission.occupied("chatgpt-task")).toBe(true);
  expect(f.admission.occupied("connector-task")).toBe(true);
  release();
  await pending;
  expect(f.admission.occupied("chatgpt-task")).toBe(false);
  expect(f.admission.occupied("connector-task")).toBe(false);
});
it.each([false, true])(
  "retains a known pre-submit refusal after intent=%s without claiming a send",
  async (intent) => {
    const f = await fixture();
    f.ledger.script(
      { phase: "not_attempted", event: "CHATGPT_COMPOSER_DRAFT_PRESENT" },
      {
        state: "failed_before_submit",
        code: "CHATGPT_COMPOSER_DRAFT_PRESENT",
      },
    );
    f.route.runReadonlyTask.mockImplementationOnce(
      async (_prompt, _attachments, observer) => {
        if (intent) await observer.onDispatchIntent();
        return {
          state: "failed_before_submit",
          code: "CHATGPT_COMPOSER_DRAFT_PRESENT",
          deltaCount: 0,
          observedCharacters: 0,
        };
      },
    );
    const id = randomUUID();
    expect(await f.run(id, "")).toMatchObject({
      ok: true,
      evidence: {
        state: "failed_before_submit",
        code: "CHATGPT_COMPOSER_DRAFT_PRESENT",
      },
    });
    expect(f.send).not.toHaveBeenCalled();
    expect(f.ledger.record(id)).toMatchObject({
      phase: "result_retained",
      result: { state: "failed_before_submit" },
    });
  },
);
it("retains an unknown result without re-sending", async () => {
  const f = await fixture();
  f.ledger.script(
    { phase: "awaiting_acknowledgement", event: "CHATGPT_TASK_ERROR" },
    {
      state: "outcome_unknown",
      code: "CHATGPT_TASK_ERROR",
    },
  );
  f.route.runReadonlyTask.mockImplementationOnce(
    async (_prompt, _attachments, observer) => {
      await observer.onDispatchIntent();
      observer.onCheckPhase("awaiting_acknowledgement");
      return {
        state: "outcome_unknown",
        code: "CHATGPT_TASK_ERROR",
        deltaCount: 0,
        observedCharacters: 0,
      };
    },
  );
  const id = randomUUID();
  expect(await f.run(id, "")).toMatchObject({
    ok: true,
    evidence: { state: "outcome_unknown" },
  });
  expect(f.ledger.record(id)).toMatchObject({
    result: { state: "outcome_unknown" },
  });
  expect((await f.run(id, "")).ok).toBe(false);
  expect(f.route.runReadonlyTask).toHaveBeenCalledTimes(1);
  f.ledger.script(
    { phase: "submitted", event: "click" },
    { state: "send_requested", code: null },
  );
  const freshId = randomUUID();
  expect(await f.run(freshId, "")).toMatchObject({
    ok: true,
    evidence: { state: "send_requested" },
  });
  expect(f.route.runReadonlyTask).toHaveBeenCalledTimes(2);
  expect(f.ledger.record(id)).toMatchObject({
    result: { state: "outcome_unknown" },
  });
});

// The production ChatGPT command handler with a controlled refusal by Go: the
// judgement of a read-only task. No Send.
it("reserves the chat lane before Go is asked for chatgpt.submit-readonly-task", async () => {
  const kind = "chatgpt.submit-readonly-task";
  let reached!: () => void;
  const asked = new Promise<void>((resolve) => {
    reached = resolve;
  });
  let answer!: () => void;
  const answered = new Promise<void>((resolve) => {
    answer = resolve;
  });
  const refusal = async () => {
    reached();
    await answered;
    return {
      status: "refused",
      code: "CHATGPT_TASK_JOURNAL_FAILED",
    } as const;
  };
  const pending = {
    operationId: "controlled-operation",
    conversationMark: 0,
  };
  const route = { runReadonlyTask: vi.fn() };
  const context = admissionFixture({
    pendingChatGptReadonlyTask: pending,
  });
  const operationLedger = createOperationLedger(() => ledgerBridge());
  const go = preparedBridge();
  const profile = { snapshot: { configSHA256: "a".repeat(64) } } as never;
  let conversation: GoReadonlyConversation | null = null;
  const handler = createConfigurationChatgpt(
    scriptedChatgptPorts({
      retainedConversation: steadyRecord(),
      chatGptConversationAdmissionFailure: () => null,
      chatGptRoute: () => route as never,
      desktopAdmission: context.desktopAdmission,
      pendingChatGptReadonlyTask: () => pending as never,
      configuration: () =>
        ({
          snapshot: () => ({
            status: "ready",
            settings: guidedSettingsFixture(),
          }),
        }) as never,
      chatGptE2eOrigin: () => null,
      readonlyAccountConfirmations: new WeakMap(),
      desktopGoCore: () =>
        ({ chat: {}, readonlyTask: { submit: refusal } }) as never,
      goChatStartupProfile: () => profile,
      captureChatStartupProfile: () => profile,
      goReadonlyConversation: () => conversation,
      setGoReadonlyConversation: (value) => {
        conversation = value;
      },
      ReadConversationClient,
      buildIdentity: { buildId: "controlled-build" },
      operationLedger,
      preparedTasks: createPreparedTasks(() => go, createCleanups()),
      configurationFailure: (error: string) => ({ ok: false, error }) as never,
    }),
  );
  const submit = (command: { kind: string; operationId: string }) =>
    handler.configureAdmittedChatgpt(command as never);
  const first = submit({ kind, operationId: pending.operationId });
  await Promise.race([
    asked,
    first.then(() => {
      throw Error("Barrier not reached");
    }),
  ]);
  const competingCheck = context.desktopAdmission.acquire("chatgpt-task");
  try {
    expect(competingCheck).toBeNull();
  } finally {
    competingCheck?.release();
    answer();
    await expect(first).resolves.toEqual({
      ok: false,
      error: "CHATGPT_TASK_JOURNAL_FAILED",
    });
  }
  expect(route.runReadonlyTask).not.toHaveBeenCalled();
  expect(context.desktopAdmission.occupied("chatgpt-task")).toBe(false);
});
