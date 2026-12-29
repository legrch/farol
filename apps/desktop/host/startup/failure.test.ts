import { describe, expect, it } from "vitest";
import { configurationFailures } from "./failure";

describe("configuration refusals", () => {
  it("reports unreadable settings before the service exists", () => {
    const { configurationFailure } = configurationFailures(() => null);
    expect(configurationFailure("SETTINGS_UNAVAILABLE")).toEqual({
      ok: false,
      error: "SETTINGS_UNAVAILABLE",
      snapshot: { status: "error", error: "SETTINGS_READ_FAILED" },
    });
  });

  it("reads the settings at the moment of the refusal", () => {
    let reads = 0;
    const { configurationFailure } = configurationFailures(
      () =>
        ({
          snapshot: () => {
            reads += 1;
            return { status: "error" as const, error: "SETTINGS_READ_FAILED" };
          },
        }) as never,
    );
    expect(reads).toBe(0);
    expect(configurationFailure("AUTHORITY_CHANGE_IN_PROGRESS")).toMatchObject({
      ok: false,
      error: "AUTHORITY_CHANGE_IN_PROGRESS",
    });
    expect(reads).toBe(1);
  });
});
