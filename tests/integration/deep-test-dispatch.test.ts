import { admissionFixture } from "../support/desktop-admission";
import {
  scriptedChatgptPorts,
  steadyRecord,
} from "../support/chatgpt-configuration-ports";
import { deepFixture, type DeepObserver } from "../support/deep-test-fixture";
import { randomUUID } from "node:crypto";
import { expect, it, vi } from "vitest";
import { createOperationLedger } from "../../apps/desktop/chat/ledger";
import { ledgerBridge } from "../support/ledger";
import { guidedSettingsFixture } from "../fixtures/guided-onboarding";
import { preparedBridge } from "../support/prepared";
import { ReadConversationClient } from "../../apps/desktop/bridge/conversation";
import type { GoReadonlyConversation } from "../../apps/desktop/configuration/ports";
import { createPreparedTasks } from "../../apps/desktop/chat/prepared";
import { createCleanups } from "../../apps/desktop/host/cleanups";
import { createConfigurationChatgpt } from "../../apps/desktop/configuration/chatgpt";

// Exercises the production deep-test host module against a ledger in memory and
// a scripted route. The Go ledger's own rules, its history bound included, are
// its tests'. This does not qualify an Electron view, provider, native connector
// or installation.
const fixture = deepFixture;

it("sends a connection prompt without file operations", async () => {
  const f = await fixture();
  expect(await f.run(randomUUID(), "", "connection")).toMatchObject({
    ok: true,
    evidence: { state: "send_requested" },
  });
  expect(f.send).toHaveBeenCalledTimes(1);
  const prompt = f.send.mock.calls[0]![0];
  expect(prompt).toContain("computer_connection_status");
  expect(prompt).toContain("do not read or change files");
  expect(prompt).not.toContain("computer_workspace_write");
});

it("sends the bounded prompt once and retains the exact result", async () => {
  const f = await fixture();
  const id = randomUUID();
  expect(await f.run(id, "")).toMatchObject({
    ok: true,
    evidence: { state: "send_requested" },
  });
  expect(f.send).toHaveBeenCalledTimes(1);
  const prompt = f.send.mock.calls[0]![0];
  expect(prompt).toContain(`farol-deep-test-${id}.txt`);
  expect(prompt).toContain("expectedSha256: null (create-only)");
  expect(prompt).toContain(
    "Do not list or read that nonexistent test path before creating it",
  );
  expect(prompt).toContain("Never clean up after an unknown effect");
  expect(prompt).toContain("For shell smoke");
  expect(prompt).toContain("Treat cleanup as a separate case");
  expect(prompt).toContain("write:true and pinned /bin/rm");
  expect(prompt).toContain("do not use globs or recursive removal");
  expect(prompt).toContain("not an atomic compare-and-delete");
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
    f.state.bindingCurrent = false;
    await (observer as DeepObserver).onDispatchIntent();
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
  f.route.runReadonlyTask.mockImplementationOnce(
    async (_prompt, _attachments, observer) => {
      await observer.onDispatchIntent();
      f.state.bindingCurrent = false;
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
  f.route.runReadonlyTask.mockImplementationOnce(
    async (_prompt, _attachments, observer) => {
      await observer.onDispatchIntent();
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
// permit of an attachment task, the judgement of a read-only one. No Send.
it.each(["chatgpt.submit-attachment-task", "chatgpt.submit-readonly-task"])(
  "reserves the chat lane before Go is asked for %s",
  async (kind) => {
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
      attachments: { attachments: [] },
    };
    const route = { runReadonlyTask: vi.fn() };
    const context = admissionFixture({
      pendingChatGptAttachmentTask:
        kind === "chatgpt.submit-attachment-task" ? pending : null,
      pendingChatGptReadonlyTask:
        kind === "chatgpt.submit-readonly-task" ? pending : null,
    });
    const operationLedger = createOperationLedger(() => ledgerBridge());
    const go = preparedBridge(
      kind === "chatgpt.submit-attachment-task" ? { submit: refusal } : {},
    );
    const profile = { snapshot: { configSHA256: "a".repeat(64) } } as never;
    let conversation: GoReadonlyConversation | null = null;
    const handler = createConfigurationChatgpt(
      scriptedChatgptPorts({
        retainedConversation: steadyRecord(),
        chatGptConversationAdmissionFailure: () => null,
        chatGptRoute: () => route as never,
        desktopAdmission: context.desktopAdmission,
        pendingChatGptAttachmentTask: () =>
          (kind === "chatgpt.submit-attachment-task" ? pending : null) as never,
        pendingChatGptReadonlyTask: () =>
          (kind === "chatgpt.submit-readonly-task" ? pending : null) as never,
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
        preparedTasks: createPreparedTasks(
          () => go,
          operationLedger,
          createCleanups(),
        ),
        configurationFailure: (error: string) =>
          ({ ok: false, error }) as never,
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
  },
);
