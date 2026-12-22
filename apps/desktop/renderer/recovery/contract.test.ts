import { describe, expect, it } from "vitest";
import {
  RecoveryArchiveEntrySchema,
  RecoveryReadRequestSchema,
  RecoveryReadResultSchema,
} from "./contract";

const digest = "a".repeat(64);
const entry = {
  key: digest,
  digest,
  backendGeneration: "backend",
  operationId: "operation",
  resultId: "result",
  conversationId: "",
  recordedOutcome: "unknown",
  bytes: 8192,
};

describe("recovery projection bounds", () => {
  it("accepts a bounded stored entry", () => {
    expect(RecoveryArchiveEntrySchema.parse(entry)).toEqual(entry);
  });

  it.each([
    { key: "A".repeat(64) },
    { operationId: "has space" },
    { resultId: "" },
    { operationId: "я".repeat(61) },
    { conversationId: "\ud800" },
    { bytes: 8193 },
    { credential: "secret" },
  ])("refuses the entry %o", (change) => {
    expect(
      RecoveryArchiveEntrySchema.safeParse({ ...entry, ...change }).success,
    ).toBe(false);
  });

  it("measures stored text in bytes", () => {
    const read = (text: string) =>
      RecoveryReadResultSchema.safeParse({
        status: "ok",
        data: {
          kind: "archive-read",
          observation: "stored_unconfirmed",
          summary: entry,
          text,
        },
      }).success;
    expect(read("я".repeat(4096))).toBe(true);
    expect(read("я".repeat(4097))).toBe(false);
  });

  it("offers no effect request and no data with a failed status", () => {
    expect(
      RecoveryReadRequestSchema.safeParse({ kind: "archive-list", after: "" })
        .success,
    ).toBe(true);
    for (const request of [
      { kind: "archive-list", after: "abc" },
      { kind: "write", workspaceId: digest, relativePath: "a" },
    ])
      expect(RecoveryReadRequestSchema.safeParse(request).success).toBe(false);
    expect(
      RecoveryReadResultSchema.safeParse({ status: "unknown", data: {} })
        .success,
    ).toBe(false);
  });
});
