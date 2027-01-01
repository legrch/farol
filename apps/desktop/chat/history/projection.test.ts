import { describe, expect, it } from "vitest";
import type { ReadConversationProjection } from "../../engine/bridge/chat/conversation.ts";
import { projectReadConversation } from "./projection.ts";

const handle = {
  handleId: "handle",
  binding: {
    profileId: "profile",
    backendGeneration: "backend",
    ownerId: "owner",
    sessionId: "session",
    taskId: "task",
    taskEpoch: "1",
    participantId: "participant",
    turnId: "turn",
    operationId: "operation",
    turnGeneration: "1",
  },
};
const projection = (change: object = {}) =>
  ({
    handle,
    state: {
      handle,
      conversationId: "conversation",
      phase: "settled",
      hasResult: true,
      deliveryAcknowledged: false,
      lifecycleSettled: true,
      released: false,
      followReady: true,
    },
    cursor: "1",
    frames: [
      {
        sequence: "1",
        kind: "response.output_text.delta",
        data: { delta: "text", secret: "private" },
      },
    ],
    ...change,
  }) as unknown as ReadConversationProjection;

describe("read conversation view", () => {
  it("marks a result as held in memory only and drops other fields", () => {
    const view = projectReadConversation(
      "original",
      projection({
        result: {
          resultId: "result",
          outcome: "unknown",
          code: "LOST",
          text: "partial",
          complete: false,
          acknowledged: false,
          extra: "private",
        },
      }),
    );
    expect(view.result).toEqual({
      resultId: "result",
      outcome: "unknown",
      code: "LOST",
      text: "partial",
      complete: false,
      acknowledged: false,
      retention: "memory_only",
    });
    expect(JSON.stringify(view)).not.toContain("private");
  });

  it.each([
    { cursor: "01" },
    {
      frames: [
        { sequence: "1", kind: "response.output_text.delta", data: null },
      ],
    },
  ])("keeps the invalid projection %o unknown", (change) => {
    expect(() =>
      projectReadConversation("original", projection(change)),
    ).toThrow(
      expect.objectContaining({
        state: "unknown",
        code: "read_chat_projection_invalid",
      }),
    );
  });
});
