import { describe, expect, it } from "vitest";
import {
  scriptedChatgptPorts,
  steadyRecord,
} from "../../../tests/support/chatgpt-configuration-ports";
import {
  failureOf,
  sliceScene,
} from "../../../tests/support/chatgpt-configuration-slice";
import { createChatgptAttachment } from "./attachment";
import {
  done,
  preparedBridge,
  preparedPorts,
  stands,
} from "../../../tests/support/prepared";
import type { PendingChatGptAttachmentTask } from "./ports";

// Refusal order and the order of the desktop's effects only; no real picker,
// Go core or private copy is involved.
const operationId = "00000000-0000-4000-8000-000000000001";

function scene() {
  const base = sliceScene();
  const state = {
    route: {} as unknown,
    pending: null as PendingChatGptAttachmentTask | null,
    pendingReadonly: null as unknown,
    conversationFailure: null as ReturnType<typeof base.failure> | null,
  };
  const go = preparedBridge({
    cancel: async (id, keepRecord) => {
      base.events.push(`go.cancel:${id}:${keepRecord ? "keep" : "discard"}`);
      return done({ removed: true });
    },
  });
  const ports = scriptedChatgptPorts({
    ...preparedPorts(go),
    retainedConversation: steadyRecord(),
    configuration: () => base.configuration as never,
    chatGptRoute: () => state.route as never,
    pendingChatGptReadonlyTask: () => state.pendingReadonly as never,
    pendingChatGptAttachmentTask: () => state.pending,
    setPendingChatGptAttachmentTask: (value) => {
      state.pending = value;
      base.events.push(`pending:${value === null ? "null" : "value"}`);
    },
    desktopAdmission: base.admission,
    configurationFailure: base.failure,
    chatGptConversationAdmissionFailure: () => state.conversationFailure,
  });
  return {
    ...base,
    state,
    go,
    handler: createChatgptAttachment(ports),
  };
}

function pending(): PendingChatGptAttachmentTask {
  return {
    operationId,
    attachments: { operationId, attachments: [] } as never,
    prompt: "prompt",
    expiresAt: "2026-12-23T00:10:00.000Z",
    conversationMark: 0,
  };
}

describe("attachment slice", () => {
  it("refuses a missing route before any other check", async () => {
    const s = scene();
    s.state.route = null;
    const result = await s.handler.configureAttachment({
      kind: "chatgpt.prepare-attachment-task",
    });
    expect(failureOf(result)).toBe("CHATGPT_ROUTE_UNAVAILABLE");
  });

  it("refuses an occupied chat lane before the conversation admission", async () => {
    const s = scene();
    s.state.conversationFailure = s.failure("CHATGPT_CONVERSATION_REFUSED");
    const lane = s.admission.reserveAdmitted("chatgpt-task");
    const result = await s.handler.configureAttachment({
      kind: "chatgpt.prepare-attachment-task",
    });
    lane.release();
    expect(failureOf(result)).toBe("CHATGPT_TASK_IN_PROGRESS");
  });

  it("tells Go's refusal, then refuses over a pending readonly preview", async () => {
    const s = scene();
    const prepare = () =>
      s.handler.configureAttachment({
        kind: "chatgpt.prepare-attachment-task",
      });
    s.state.pendingReadonly = { operationId };
    s.go.current.mockResolvedValueOnce(
      done({ ...stands, refusal: "CHATGPT_ATTACHMENT_STAGING_FAILED" }),
    );
    expect(failureOf(await prepare())).toBe(
      "CHATGPT_ATTACHMENT_STAGING_FAILED",
    );
    expect(failureOf(await prepare())).toBe(
      "CHATGPT_ATTACHMENT_PREVIEW_PENDING",
    );
  });

  it("refuses a submit without a matching preview", async () => {
    const s = scene();
    const result = await s.handler.configureAttachment({
      kind: "chatgpt.submit-attachment-task",
      operationId,
    });
    expect(failureOf(result)).toBe("CHATGPT_ATTACHMENT_PREVIEW_NOT_FOUND");
  });

  it("clears a preview Go calls expired, then has Go cancel it", async () => {
    const s = scene();
    s.state.pending = pending();
    s.go.current.mockResolvedValue(
      done({
        ...stands,
        code: "CHATGPT_ATTACHMENT_PREVIEW_EXPIRED",
        drop: true,
      }),
    );
    const result = await s.handler.configureAttachment({
      kind: "chatgpt.submit-attachment-task",
      operationId,
    });
    expect(failureOf(result)).toBe("CHATGPT_ATTACHMENT_PREVIEW_EXPIRED");
    expect(s.events).toEqual([
      "pending:null",
      `go.cancel:${operationId}:discard`,
    ]);
    expect(s.go.submit).not.toHaveBeenCalled();
  });

  it("cancels by clearing the preview, then asking Go", async () => {
    const s = scene();
    s.state.pending = pending();
    const result = await s.handler.configureAttachment({
      kind: "chatgpt.cancel-attachment-task",
      operationId,
    });
    expect(result).toMatchObject({ ok: true });
    expect(s.events).toEqual([
      "pending:null",
      `go.cancel:${operationId}:discard`,
    ]);
  });

  it("reports a copy that stayed on cancel", async () => {
    const s = scene();
    s.state.pending = pending();
    s.go.cancel.mockResolvedValue(done({ removed: false }));
    const result = await s.handler.configureAttachment({
      kind: "chatgpt.cancel-attachment-task",
      operationId,
    });
    expect(failureOf(result)).toBe("CHATGPT_ATTACHMENT_STAGING_FAILED");
    expect(s.state.pending).toBeNull();
  });
});
