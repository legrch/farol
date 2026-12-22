import { describe, expect, it } from "vitest";
import {
  ChatGptTaskJournalRecordSchema,
  deepTestJournalFileName,
} from "./record";

const id = "465a9d2b-2080-4324-8d68-190efb462e01";
const record = {
  schema: 1,
  operationId: id,
  kind: "readonly",
  phase: "prepared",
  createdAt: "2026-10-01T00:00:00.000Z",
  updatedAt: "2026-10-01T00:00:00.000Z",
  result: null,
};

describe("ChatGPT journal record shape", () => {
  it("accepts the written record", () => {
    expect(ChatGptTaskJournalRecordSchema.parse(record)).toEqual(record);
  });

  it.each([
    { createdAt: "2026-10-01T00:00:00Z" },
    { updatedAt: "not a time" },
    { schema: 2 },
    { operationId: "../escape" },
    { extra: true },
  ])("refuses %o", (change) => {
    expect(
      ChatGptTaskJournalRecordSchema.safeParse({ ...record, ...change })
        .success,
    ).toBe(false);
  });

  it("names a deep-test file only for an operation UUID", () => {
    expect(deepTestJournalFileName(id)).toBe(`deep-test-${id}.json`);
    expect(() => deepTestJournalFileName("../../escape")).toThrow();
  });
});
