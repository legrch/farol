import { describe, expect, it } from "vitest";
import type { ProductSettings } from "../../../src/pkg/product-settings/contract";
import { defaultSettings, readiness, settingsError } from "./rules";
const COMPUTER_ID = "5f7c2b0e-3a1d-4e8b-9c6a-0d4f1e2b3a45";

const fresh = (): ProductSettings => defaultSettings(() => COMPUTER_ID);

describe("settingsError", () => {
  it.each(["CONFIG_RENAME_REQUIRED", "SETTINGS_CORRUPT", "SETTINGS_UNSAFE"])(
    "keeps the classified code %s",
    (code) => {
      expect(settingsError(new Error(code))).toEqual({
        status: "error",
        error: code,
      });
    },
  );

  it("reports every other failure as an unreadable store", () => {
    expect(settingsError(new Error("EIO"))).toEqual({
      status: "error",
      error: "SETTINGS_READ_FAILED",
    });
    expect(settingsError("not an error")).toEqual({
      status: "error",
      error: "SETTINGS_READ_FAILED",
    });
  });
});

describe("readiness helpers", () => {
  it("starts a step unverified, unreachable-unknown and needing action", () => {
    expect(readiness("Do it.")).toEqual({
      visited: false,
      skipped: false,
      configured: false,
      reachable: "unknown",
      verified: null,
      needsAction: "Do it.",
      unavailable: null,
      outcomeUnknown: false,
    });
  });
});

describe("defaultSettings", () => {
  it("builds a valid first-run document from the supplied id", () => {
    const settings = fresh();
    expect(settings.computer.computerId).toBe(COMPUTER_ID);
    expect(settings).toMatchObject({
      revision: 1,
      computer: { generation: 1, commands: "none", workspaces: [] },
      connectors: { secureMcp: { generation: 1, credential: "missing" } },
      setup: { journey: { currentStep: "chatgpt", dismissed: false } },
    });
  });
});
