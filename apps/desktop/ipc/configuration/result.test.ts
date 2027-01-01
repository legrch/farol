import { describe, expect, it } from "vitest";
import {
  ProductConfigurationResultSchema,
  ProductConfigurationReceiptSchema,
  dismissedDialogs,
} from "./result.ts";

const failure = {
  ok: false,
  error: "SETTINGS_UNAVAILABLE",
  snapshot: { status: "error", error: "SETTINGS_CORRUPT" },
};

describe("configuration result schema", () => {
  it("accepts a failure and refuses an unknown error code", () => {
    expect(ProductConfigurationResultSchema.safeParse(failure).success).toBe(
      true,
    );
    expect(
      ProductConfigurationResultSchema.safeParse({ ...failure, error: "NOPE" })
        .success,
    ).toBe(false);
  });

  it("accepts the refusal of an edit that would lose metadata", () => {
    expect(
      ProductConfigurationResultSchema.safeParse({
        ...failure,
        error: "WORKSPACE_METADATA_NOT_KEPT",
      }).success,
    ).toBe(true);
  });

  it("is strict and discriminated on ok", () => {
    expect(
      ProductConfigurationResultSchema.safeParse({ ...failure, extra: 1 })
        .success,
    ).toBe(false);
    expect(
      ProductConfigurationResultSchema.safeParse({ ok: true, error: "X" })
        .success,
    ).toBe(false);
  });
});

it("pairs every wire diagnostic with one explicit effect", () => {
  const codes = ProductConfigurationResultSchema.options[1].shape.error.options;
  expect(new Set(codes).size).toBe(codes.length);
  for (const error of codes) {
    const reply = { ...failure, error };
    const receipt = ProductConfigurationReceiptSchema.parse(reply);
    expect(receipt.result).toEqual(reply);
    expect(["skipped", "refused", "unknown"]).toContain(receipt.effect);
    expect(receipt.effect === "skipped").toBe(dismissedDialogs.has(error));
  }
});

it("rejects a wire field that tries to downgrade an unknown effect", () => {
  expect(
    ProductConfigurationReceiptSchema.safeParse({
      ...failure,
      error: "SETTINGS_WRITE_FAILED",
      effect: "refused",
    }).success,
  ).toBe(false);
});

it("keeps a lost guide step unknown and rejects malformed answers", () => {
  const guide = {
    operationId: "11111111-1111-4111-8111-111111111111",
    state: "unknown",
    step: "git",
    leftStopped: true,
    reconnected: false,
  };
  expect(
    ProductConfigurationReceiptSchema.parse({ ...failure, guide }).effect,
  ).toBe("unknown");
  for (const change of [
    { step: "other" },
    { state: "running" },
    { operationId: "bad" },
    { leftStopped: 1 },
    { state: "done" },
  ])
    expect(
      ProductConfigurationResultSchema.safeParse({
        ...failure,
        guide: { ...guide, ...change },
      }).success,
    ).toBe(false);
});

it("never retires a preview on a lost reply or invites a send on an unrelated refusal", () => {
  const operationId = "11111111-1111-4111-8111-111111111111";
  for (const [next, error] of [
    ["dropped", "CHATGPT_CONVERSATION_UNCONFIRMED"],
    ["send", "CHATGPT_TASK_REQUIRES_REVIEW"],
    ["busy", "CHATGPT_CONVERSATION_REFUSED"],
    ["given", "SETTINGS_UNAVAILABLE"],
    ["given", "CHATGPT_CONVERSATION_REFUSED"],
    ["review", "CHATGPT_CONVERSATION_BUSY"],
  ]) {
    expect(
      ProductConfigurationReceiptSchema.safeParse({
        ...failure,
        error,
        readPreview: { operationId, attemptId: operationId, next },
      }).success,
    ).toBe(false);
  }
});

it("keeps Discard separate from Send and rejects an uncertain or inconsistent retry", () => {
  const operationId = "11111111-1111-4111-8111-111111111111";
  const discard = { operationId, next: "again" };
  const busy = { ...failure, error: "CHATGPT_TASK_IN_PROGRESS", discard };
  const parse = (over: object) =>
    ProductConfigurationReceiptSchema.safeParse({ ...busy, ...over }).success;
  expect(parse({})).toBe(true);
  expect(
    parse({
      error: "CHATGPT_CONVERSATION_REFUSED",
      discard: { operationId, next: "blocked" },
    }),
  ).toBe(true);
  expect(parse({ error: "CHATGPT_CONVERSATION_UNCONFIRMED" })).toBe(false);
  expect(parse({ error: "CHATGPT_TASK_REQUIRES_REVIEW" })).toBe(true);
  expect(
    parse({
      readPreview: { operationId, attemptId: operationId, next: "preserved" },
    }),
  ).toBe(false);
  expect(parse({ discard: { operationId, next: "discarded" } })).toBe(false);
  expect(parse({ discard: { operationId: "other", next: "again" } })).toBe(
    false,
  );
});

it("takes a discarded preview without other evidence", () => {
  const discarded = "11111111-1111-4111-8111-111111111111";
  const parse = (over: object) =>
    ProductConfigurationReceiptSchema.safeParse({
      ok: true,
      snapshot: failure.snapshot,
      discarded,
      ...over,
    }).success;
  expect(parse({})).toBe(true);
  expect(parse({ discarded: "other" })).toBe(false);
  expect(
    parse({
      evidence: {
        kind: "chatgpt.readonly-task-preview",
        operationId: discarded,
      },
    }),
  ).toBe(false);
});
