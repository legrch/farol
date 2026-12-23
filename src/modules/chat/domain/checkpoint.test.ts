import { describe, expect, it } from "vitest";

import {
  validateCheckpointContent,
  validateCheckpointEnvelope,
} from "./checkpoint";

// What a checkpoint read from the host's history must be before it is used.

const content = {
  goal: "Continue.",
  activeConstraints: ["Never publish."],
  latestCorrections: [],
  keyDecisions: [],
  completedWork: [{ description: "Read.", evidenceRefs: ["receipt-1"] }],
  unfinishedWork: ["Continue."],
  unresolvedQuestions: [],
  unknownOutcomes: [{ operationRef: "write-1", description: "Unknown." }],
  artifactRefs: [{ reference: "report.md", availability: "available" }],
  attachmentRefs: [],
  nextSafeStep: "Observe write-1.",
};

const envelope = {
  schemaVersion: 1,
  checkpointId: "checkpoint-1",
  operationId: "compact-1",
  providerOperationId: "provider-1",
  binding: {
    ownerId: "owner",
    taskId: "task",
    hostThreadId: "thread",
    sessionId: "session",
    providerProfileId: "profile",
    modelId: "chatgpt",
    mode: "high",
  },
  epoch: 1,
  source: "canonical_history",
  sourceBoundary: "boundary",
  sourceCursor: "cursor",
  parentCheckpointId: null,
  provider: { profileId: "profile", modelId: "chatgpt", mode: "high" },
  createdAt: 1_000,
  validation: "validated",
  content,
};

describe("checkpoint content", () => {
  it("is taken as it is within its budget", () => {
    expect(validateCheckpointContent(content, 16_384)).toEqual({
      ok: true,
      value: content,
    });
  });

  it.each([
    ["a field is missing", { ...content, goal: undefined }, 16_384],
    ["a field is unknown", { ...content, extra: 1 }, 16_384],
    ["it is past its budget", content, 8],
  ])("is refused when %s", (_name, candidate, budget) => {
    expect(validateCheckpointContent(candidate, budget).ok).toBe(false);
  });
});

describe("a checkpoint envelope", () => {
  it("is taken whole and refused under another schema", () => {
    expect(validateCheckpointEnvelope(envelope, 16_384).ok).toBe(true);
    expect(
      validateCheckpointEnvelope({ ...envelope, schemaVersion: 2 }, 16_384).ok,
    ).toBe(false);
  });
});
