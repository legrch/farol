import { describe, expect, it } from "vitest";
import {
  canRecheckUpdateAdmission,
  InstalledUpdateCommandSchema,
  InstalledUpdateViewSchema,
  unresolvedStageCodes,
  UpdateDownloadProgressSchema,
  updateOutcomeUnresolved,
} from "./installed";

describe("installed update contract", () => {
  it("keeps unknown and unconfirmed stage codes unresolved", () => {
    for (const code of ["UPDATE_UNKNOWN", ...unresolvedStageCodes])
      expect(updateOutcomeUnresolved(code)).toBe(true);
    expect(updateOutcomeUnresolved("UPDATE_NETWORK_FAILURE")).toBe(false);
    expect(updateOutcomeUnresolved(null)).toBe(false);
  });

  it("clears only known transient admission blocks", () => {
    expect(canRecheckUpdateAdmission("UPDATE_BROWSER_DRAFT")).toBe(true);
    expect(canRecheckUpdateAdmission("UPDATE_BROWSER_UNKNOWN")).toBe(false);
    expect(canRecheckUpdateAdmission("SOMETHING_NEW")).toBe(false);
  });

  it("knows no command that goes back to an earlier version", () => {
    for (const kind of ["recover", "rollback"])
      expect(InstalledUpdateCommandSchema.safeParse({ kind }).success).toBe(
        false,
      );
  });

  it("requires bounded offers for choices while allowing transitional views", () => {
    for (const kind of ["download", "skip", "later"]) {
      expect(InstalledUpdateCommandSchema.safeParse({ kind }).success).toBe(
        false,
      );
      for (const offer of ["", "x".repeat(65)])
        expect(
          InstalledUpdateCommandSchema.safeParse({ kind, offer }).success,
        ).toBe(false);
      expect(
        InstalledUpdateCommandSchema.safeParse({ kind, offer: "opaque" })
          .success,
      ).toBe(true);
    }
    const available = { phase: "available", version: "2", deferred: false };
    expect(InstalledUpdateViewSchema.safeParse(available).success).toBe(true);
    expect(
      InstalledUpdateViewSchema.safeParse({ ...available, offer: "" }).success,
    ).toBe(false);
  });

  it("refuses impossible progress and a member that is no more", () => {
    expect(
      UpdateDownloadProgressSchema.safeParse({
        stage: "transferring",
        receivedBytes: 2,
        totalBytes: 1,
      }).success,
    ).toBe(false);
    const failed = {
      phase: "failed",
      code: "UPDATE_FAILED",
      recoveryRequired: true,
    };
    expect(InstalledUpdateViewSchema.safeParse(failed).success).toBe(true);
    expect(
      InstalledUpdateViewSchema.safeParse({
        ...failed,
        rollbackVersion: "1.0.0",
      }).success,
    ).toBe(false);
  });
});
