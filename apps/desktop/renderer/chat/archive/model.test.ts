import { describe, expect, it } from "vitest";
import {
  storedPage,
  storedReply,
  storedSummary,
} from "../../../../../tests/fixtures/recovery-archive";
import { appendPage, checkCopy } from "./model";

const page = (entries = [storedSummary()], next = "", after = "") => ({
  kind: "archive-list" as const,
  after,
  ...storedPage(entries, next),
  entries,
});
const full = Array.from({ length: 32 }, (_, index) => storedSummary(index + 1));

describe("page of stored replies", () => {
  it("follows the rows already shown", () => {
    const first = appendPage([], page(full, full[31]!.key));
    const second = page([storedSummary(33)], "", full[31]!.key);
    expect(appendPage(first, second)).toEqual([...full, storedSummary(33)]);
  });

  it.each([
    ["rows out of order", page([storedSummary(2), storedSummary(1)])],
    ["a row at its own cursor", page([storedSummary()], "", "f".repeat(64))],
  ])("refuses %s", (_name, value) => {
    expect(() => appendPage([], value)).toThrow("crossed_stored_page");
  });

  it("refuses a row that is already shown", () => {
    expect(() => appendPage([storedSummary()], page())).toThrow(
      "crossed_stored_page",
    );
  });

  it.each([
    [
      "a short page with a cursor",
      page([storedSummary()], storedSummary().key),
    ],
    ["a cursor other than the last key", page(full, "f".repeat(64))],
  ])("refuses %s", (_name, value) => {
    expect(() => appendPage([], value)).toThrow("crossed_stored_cursor");
  });
});

describe("chosen stored reply", () => {
  const copy = (
    summary = storedSummary(),
    text = "Synthetic stored reply",
  ) => ({
    kind: "archive-read" as const,
    ...storedReply(summary, text),
  });

  it("accepts the copy of the chosen row", () => {
    expect(checkCopy(storedSummary(), copy())).toEqual(copy());
  });

  it.each([
    ["another reply", copy(storedSummary(2))],
    ["a changed summary", copy({ ...storedSummary(), resultId: "other" })],
    ["a different length", copy(storedSummary(), "longer than it was listed")],
  ])("refuses %s", (_name, value) => {
    expect(() => checkCopy(storedSummary(), value)).toThrow(
      "crossed_stored_reply",
    );
  });
});
