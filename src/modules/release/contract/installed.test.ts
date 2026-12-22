import { describe, expect, it } from "vitest";
import {
  canRecheckUpdateAdmission,
  InstalledUpdateCommandSchema,
  InstalledUpdateViewSchema,
  isRetiredInstalledUpdateCommand,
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

  it("classifies retired commands without admitting them", () => {
    for (const kind of ["recover", "rollback"]) {
      expect(isRetiredInstalledUpdateCommand({ kind, extra: 1 })).toBe(true);
      expect(InstalledUpdateCommandSchema.safeParse({ kind }).success).toBe(
        false,
      );
    }
    expect(isRetiredInstalledUpdateCommand({ kind: "restart" })).toBe(false);
  });

  it("refuses impossible progress and a rollback beside recovery", () => {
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
