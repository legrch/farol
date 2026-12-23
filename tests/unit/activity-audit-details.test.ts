import { describe, expect, it } from "vitest";
import { AuditDetailsSchema } from "../../apps/desktop/renderer/operations-contract";

const empty = { state: "filtered" };
const details = (command: unknown) => ({
  command,
  stdout: empty,
  stderr: empty,
});

describe("local activity audit details", () => {
  it("accepts bounded filtered text and closed withheld states", () => {
    expect(
      AuditDetailsSchema.safeParse(
        details({ state: "filtered", text: "git status\n" }),
      ).success,
    ).toBe(true);
    expect(
      AuditDetailsSchema.safeParse(
        details({ state: "withheld", reason: "inline_body" }),
      ).success,
    ).toBe(true);
    expect(
      AuditDetailsSchema.safeParse(
        details({ state: "unavailable", reason: "filter_unavailable" }),
      ).success,
    ).toBe(true);
  });

  it("rejects hidden text on withheld results, controls and excessive UTF-8 bytes", () => {
    for (const command of [
      { state: "withheld", reason: "inline_body", text: "secret" },
      { state: "unavailable", reason: "filter_failed", text: "secret" },
      { state: "filtered", text: "\u001b[31m" },
      { state: "filtered", text: "\ud800" },
      { state: "filtered", text: "é".repeat(1025) },
      { state: "withheld", reason: "unknown_reason" },
    ])
      expect(AuditDetailsSchema.safeParse(details(command)).success).toBe(
        false,
      );
  });
});
