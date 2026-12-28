import { describe, expect, it } from "vitest";
import {
  op,
  otherOp,
  snapshot,
  answeredResult,
  answer,
} from "../../../../../tests/renderer/adopt-fixture";
import type { Intent } from "../../../../../src/ui/renderer/contract";
import { deepTestUnconfirmedPatch, runDeepTest, testConnection } from "./adopt";

const state = snapshot;
const result = (s: Intent["state"]): Intent => ({
  id: "k",
  state: s,
  code: null,
});

describe("a reply without its proof", () => {
  const deep = {
    kind: "chatgpt.run-deep-test",
    operationId: op,
    taskId: "t",
  } as const;
  const connection = {
    kind: "connector.test-connection",
    operationId: op,
    taskId: "t",
  } as const;
  const deepEvidence = (operationId: string) => ({
    kind: "chatgpt.deep-test-result",
    operationId,
    state: "completed",
    code: null,
  });
  const checkEvidence = (operationId: string) => ({
    kind: "connector.connection-check",
    operationId,
    receiptSha256: "a".repeat(64),
    retained: false,
  });

  it.each([
    ["the matching evidence", deepEvidence(op), false],
    ["another operation's evidence", deepEvidence(otherOp), true],
    ["no evidence", undefined, true],
    [
      "another kind of evidence",
      { kind: "chatgpt.deep-test-status", attempts: [] },
      true,
    ],
  ])("a deep test answered with %s", (_label, evidence, unconfirmed) => {
    const outcome = answeredResult({ evidence });
    expect(
      runDeepTest(deep, "i", snapshot()).confirm?.(answer(outcome)),
    ).toEqual(
      unconfirmed
        ? {
            id: "i",
            state: "unknown",
            code: "CHATGPT_CONVERSATION_UNCONFIRMED",
          }
        : null,
    );
  });

  it("does not hold a refused deep test to the success proof", () => {
    const outcome = answeredResult({}, false);
    expect(
      runDeepTest(deep, "i", snapshot()).confirm?.(answer(outcome)),
    ).toBeNull();
  });

  it.each([
    ["the matching evidence", checkEvidence(op), false],
    ["another operation's evidence", checkEvidence(otherOp), true],
    ["no evidence", undefined, true],
  ])("a connection check answered with %s", (_label, evidence, unconfirmed) => {
    const outcome = answeredResult({ evidence });
    expect(
      testConnection(connection, "i", snapshot()).confirm?.(answer(outcome)),
    ).toEqual(
      unconfirmed
        ? { id: "i", state: "unknown", code: "CONNECTION_CHECK_UNCONFIRMED" }
        : null,
    );
  });
});

describe("deepTestUnconfirmedPatch", () => {
  it("marks a missing, pending or unknown run unknown", () => {
    for (const intents of [
      {},
      { "deep-test:run:1": result("pending") },
      { "deep-test:run:1": result("unknown") },
    ]) {
      const patch = deepTestUnconfirmedPatch(
        state({ intents: intents as never }),
        "1",
      );
      expect(patch?.intents?.["deep-test:run:1"]).toEqual({
        id: "deep-test:run:1",
        state: "unknown",
        code: "CHATGPT_CONVERSATION_UNCONFIRMED",
      });
    }
  });
  it("never rewrites a settled run", () => {
    expect(
      deepTestUnconfirmedPatch(
        state({ intents: { "deep-test:run:1": result("applied") } as never }),
        "1",
      ),
    ).toBeNull();
  });
});
