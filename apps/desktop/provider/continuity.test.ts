import { describe, expect, it, vi } from "vitest";

import type {
  CheckpointContent,
  CheckpointEnvelopeV1,
} from "../../../src/modules/chat/domain/checkpoint";
import {
  buildHostCompactionHandoff,
  parseHostCompactionRequest,
  type ParsedHostCompaction,
} from "../../../src/modules/chat/infra/client/codec";
import limits from "../../../tests/fixtures/handoff-limits.json";
import { CodexContextContinuity, HANDOFF_LIMITS } from "./continuity";

// The host's wire shapes over a scripted context owner: what is asked of Go,
// and how each of its three answers reaches the host.

type Session = ConstructorParameters<
  typeof CodexContextContinuity
>[0]["session"];

const thread = "thread-atlantic";
const request = {
  endpoint: "responses_compact" as const,
  body: {
    model: "chatgpt",
    input: [
      {
        type: "message",
        role: "user",
        content: [{ type: "input_text", text: "Keep the constraint." }],
      },
    ],
  },
  metadataHeader: JSON.stringify({ thread_id: thread, turn_id: "turn-1" }),
};

function parsed(): ParsedHostCompaction {
  const result = parseHostCompactionRequest(
    request.endpoint,
    request.body,
    request.metadataHeader,
  );
  if (!result.ok) throw new Error(result.error.code);
  return result.value;
}

const content: CheckpointContent = {
  goal: "Continue the task.",
  activeConstraints: ["Never publish."],
  latestCorrections: [],
  keyDecisions: [],
  completedWork: [],
  unfinishedWork: ["Continue."],
  unresolvedQuestions: [],
  unknownOutcomes: [],
  artifactRefs: [],
  attachmentRefs: [],
  nextSafeStep: "Continue.",
};

function checkpoint(): CheckpointEnvelopeV1 {
  const source = parsed();
  return {
    schemaVersion: 1,
    checkpointId: "checkpoint-1",
    operationId: "compact-1",
    providerOperationId: "provider-1",
    binding: {
      ownerId: "owner",
      taskId: thread,
      hostThreadId: thread,
      sessionId: thread,
      providerProfileId: "profile",
      modelId: "chatgpt",
      mode: "chatgpt",
    },
    epoch: 1,
    source: "canonical_history",
    sourceBoundary: source.sourceBoundary,
    sourceCursor: "turn-1:tail",
    parentCheckpointId: null,
    provider: { profileId: "profile", modelId: "chatgpt", mode: "chatgpt" },
    createdAt: 1_000,
    validation: "validated",
    content,
  };
}

const base64 = (value: unknown) =>
  Buffer.from(JSON.stringify(value), "utf8").toString("base64");

const done = <T>(value: T) => ({ status: "done" as const, value });
const refused = (code: string) => ({ status: "refused" as const, code });
const lost = { status: "lost" as const, code: "context_session_lost" };

function fake(
  answers: Partial<Record<"compact" | "prepare" | "confirm", unknown>> = {},
  liveTask?: (taskId: string) => boolean,
) {
  const session = {
    compact: vi.fn(async () => answers.compact ?? done({})),
    prepare: vi.fn(async () => answers.prepare ?? done({})),
    confirm: vi.fn(async () => answers.confirm ?? done({})),
    deliver: vi.fn(async () => done(null)),
  };
  return {
    session,
    continuity: new CodexContextContinuity({
      session: session as unknown as Session,
      ...(liveTask ? { liveTask } : {}),
    }),
  };
}

// Go applies the same limits; its test reads the same file.
it("bounds a handoff by the limits both sides share", () => {
  expect(HANDOFF_LIMITS).toEqual(limits);
});

describe("a compaction request of the host", () => {
  it("is asked of Go as parsed and answered with the stored checkpoint's handoff", async () => {
    const h = fake({ compact: done({ checkpoint: base64(checkpoint()) }) });
    const result = await h.continuity.compact(request);
    const source = parsed();
    expect(h.session.compact).toHaveBeenCalledExactlyOnceWith({
      thread,
      turn: "turn-1",
      model: "chatgpt",
      boundary: source.sourceBoundary,
      variant: source.variant,
      history: source.history,
    });
    expect(result).toEqual(
      buildHostCompactionHandoff(source, checkpoint(), {
        maximumCheckpointContentBytes: 256 * 1_024,
        retainedTailMaximumBytes: 64 * 1_024,
        maximumHandoffBytes: 128 * 1_024,
        maximumNextPromptCharacters: 1_000_000,
      }),
    );
    expect(result.ok).toBe(true);
  });

  it("asks nothing for a request the codec refuses", async () => {
    const h = fake();
    await expect(
      h.continuity.compact({ ...request, metadataHeader: undefined }),
    ).resolves.toMatchObject({
      error: { code: "HOST_COMPACTION_IDENTITY_MISSING" },
    });
    expect(h.session.compact).not.toHaveBeenCalled();
  });

  it.each([
    ["Go's refusal", done({ code: "X_CODE" }), "X_CODE"],
    ["no checkpoint", done({}), "HOST_CHECKPOINT_NOT_FOUND"],
    [
      "a source that was not uploaded",
      refused("context_upload_refused"),
      "FAROL_COMPACTION_SOURCE_STORE_FAILED",
    ],
    [
      "a refused call",
      refused("context_draining"),
      "FAROL_COMPACTION_STATE_FAILED",
    ],
    ["a lost answer", lost, "FAROL_COMPACTION_STATE_FAILED"],
  ])("answers the host for %s", async (_name, compact, code) => {
    await expect(
      fake({ compact }).continuity.compact(request),
    ).resolves.toMatchObject({ ok: false, error: { code } });
  });

  it("answers Go's question about a handoff only while the request is open", async () => {
    let answer = (_value: unknown): void => undefined;
    const h = fake();
    h.session.compact.mockImplementation(
      () => new Promise((resolve) => (answer = resolve)) as never,
    );
    // The operation name Go asks by: a digest of thread, turn and boundary.
    const operation = `compact-${await sha([thread, "turn-1", parsed().sourceBoundary])}`;
    expect(h.continuity.handoff(operation, base64(checkpoint()))).toBe(
      "HOST_COMPACTION_REQUEST_INVALID",
    );
    const open = h.continuity.compact(request);
    let idle = false;
    const waited = h.continuity.idle().then(() => (idle = true));
    expect(h.continuity.handoff(operation, base64(checkpoint()))).toBe("");
    expect(
      h.continuity.handoff(
        operation,
        base64({ ...checkpoint(), sourceBoundary: "other" }),
      ),
    ).not.toBe("");
    expect(idle).toBe(false);
    answer(done({}));
    await open;
    await waited;
    expect(h.continuity.handoff(operation, base64(checkpoint()))).toBe(
      "HOST_COMPACTION_REQUEST_INVALID",
    );
  });
});

async function sha(value: unknown): Promise<string> {
  const { createHash } = await import("node:crypto");
  return createHash("sha256")
    .update(JSON.stringify(value))
    .digest("hex")
    .slice(0, 40);
}

describe("preparing a turn", () => {
  const turn = {
    body: {
      model: "chatgpt",
      input: request.body.input,
      client_metadata: {
        session_id: thread,
        thread_id: thread,
        turn_id: "turn-2",
      },
    },
  };

  it("tells Go what the turn carries and whether its task is live", async () => {
    const h = fake({}, () => false);
    await expect(h.continuity.prepareTurn(turn)).resolves.toEqual({
      ok: true,
      value: { trustedContext: null },
    });
    expect(h.session.prepare).toHaveBeenCalledExactlyOnceWith({
      thread,
      turn: "turn-2",
      model: "chatgpt",
      live: false,
      code: "HOST_CHECKPOINT_NOT_FOUND",
    });
  });

  it("hands over the checkpoint a marker carries", async () => {
    const compacted = await fake({
      compact: done({ checkpoint: base64(checkpoint()) }),
    }).continuity.compact(request);
    if (
      !compacted.ok ||
      compacted.value.variant !== "unary_replacement_history"
    ) {
      throw new Error("NO_REPLACEMENT");
    }
    const h = fake();
    await h.continuity.prepareTurn({
      body: { ...turn.body, input: compacted.value.response.output },
    });
    expect(h.session.prepare).toHaveBeenCalledWith({
      thread,
      turn: "turn-2",
      model: "chatgpt",
      live: true,
      origin: "unary_replacement_history",
      checkpoint: base64(checkpoint()),
    });
  });

  it("renders the context Go sends and reports its delivery", async () => {
    const h = fake({
      prepare: done({
        checkpointId: "checkpoint-1",
        context: base64(checkpoint()),
      }),
    });
    const result = await h.continuity.prepareTurn(turn);
    if (!result.ok) throw new Error(result.error.code);
    expect(result.value.trustedContext).toContain("Continue the task.");
    expect(h.session.deliver).not.toHaveBeenCalled();
    result.value.delivered?.();
    expect(h.session.deliver).toHaveBeenCalledExactlyOnceWith("checkpoint-1");
  });

  it.each([
    ["Go's refusal", done({ code: "X_CODE" }), "X_CODE"],
    [
      "a refused call",
      refused("context_draining"),
      "FAROL_COMPACTION_RECONCILIATION_FAILED",
    ],
    ["a lost answer", lost, "FAROL_COMPACTION_RECONCILIATION_FAILED"],
  ])("answers the host for %s", async (_name, prepare, code) => {
    await expect(
      fake({ prepare }).continuity.prepareTurn(turn),
    ).resolves.toMatchObject({ ok: false, error: { code } });
  });

  it("asks nothing for a turn it cannot read", async () => {
    const h = fake();
    await expect(h.continuity.prepareTurn({ body: {} })).resolves.toMatchObject(
      { error: { code: "HOST_COMPACTION_REQUEST_INVALID" } },
    );
    expect(h.session.prepare).not.toHaveBeenCalled();
  });
});

describe("confirming the host's compaction", () => {
  const signal = {
    modelId: "chatgpt",
    threadId: thread,
    turnId: "turn-1",
    itemId: "item-1",
    signal: "turn_completed" as const,
  };

  it("passes the signal on", async () => {
    const h = fake();
    await expect(h.continuity.confirmHostCompaction(signal)).resolves.toEqual({
      ok: true,
      value: null,
    });
    await h.continuity.confirmHostCompaction({ ...signal, itemId: null });
    expect(h.session.confirm.mock.calls).toEqual([
      [
        {
          thread,
          turn: "turn-1",
          model: "chatgpt",
          signal: "turn_completed",
          item: "item-1",
        },
      ],
      [{ thread, turn: "turn-1", model: "chatgpt", signal: "turn_completed" }],
    ]);
  });

  it.each([
    ["Go's refusal", done({ code: "X_CODE" }), "X_CODE"],
    ["a lost answer", lost, "FAROL_COMPACTION_RECONCILIATION_FAILED"],
  ])("answers the host for %s", async (_name, confirm, code) => {
    await expect(
      fake({ confirm }).continuity.confirmHostCompaction(signal),
    ).resolves.toMatchObject({ ok: false, error: { code } });
  });
});
