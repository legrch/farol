import { describe, expect, it } from "vitest";
import {
  isUpdatesDocument,
  UpdatesIntentSchema,
  updatesDocumentHash,
} from "./updates";

describe("the updates boundary", () => {
  it("knows its own document and no other", () => {
    const page = `file:///app/shell.html${updatesDocumentHash}`;
    expect(isUpdatesDocument(new URL(page))).toBe(true);
    for (const other of [
      "file:///app/shell.html",
      "file:///app/guide.html#farol-updates",
      "file:///app/shell.html?x=1#farol-updates",
      "file://host/app/shell.html#farol-updates",
      "https://example.test/shell.html#farol-updates",
    ])
      expect(isUpdatesDocument(new URL(other))).toBe(false);
  });

  it("takes an intent with exactly what it names", () => {
    expect(UpdatesIntentSchema.safeParse({ kind: "check" }).success).toBe(true);
    for (const value of [
      { kind: "check", offer: "owner.1" },
      { kind: "download" },
      { kind: "restart-confirmed", version: "" },
      { kind: "restart" },
    ])
      expect(UpdatesIntentSchema.safeParse(value).success).toBe(false);
  });
});
