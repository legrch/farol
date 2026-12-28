import { describe, expect, it } from "vitest";
import type { Intent } from "../../contract/intent";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import {
  canSetInstallOnQuitPreference,
  installOnQuitPreferenceEligible,
} from "./eligible";
import { initial } from "../../window/snapshot";

const confirmedPreference = {
  status: "confirmed" as const,
  scope: "install-on-normal-quit" as const,
  enabled: false,
};
function eligible(overrides: Partial<WindowSnapshot> = {}): WindowSnapshot {
  return {
    ...initial,
    environment: "preview",
    status: "current",
    runtime: "ready",
    buildId: "3".repeat(64),
    update: {
      phase: "idle",
      checkedAt: null,
      installOnQuitPreference: confirmedPreference,
    },
    ...overrides,
  };
}
const applied: Intent = {
  id: "update-install-on-quit",
  state: "applied",
  code: null,
};
const capable: RendererFacade = Object.assign(Object.create(null), {
  setInstallOnQuitPreference: async (): Promise<Intent> => applied,
});
const observationOnly: RendererFacade = Object.create(null);

describe("install-on-quit eligibility", () => {
  it("is eligible only for a current ready preview with a confirmed preference", () => {
    expect(installOnQuitPreferenceEligible(eligible())).toBe(true);
  });
  it.each([
    ["dev environment", { environment: "dev" as const }],
    ["owner preview", { environment: "owner-preview" as const }],
    ["stale status", { status: "stale" as const }],
    ["unready runtime", { runtime: "starting" as const }],
    ["no build", { buildId: null }],
    [
      "unconfirmed preference",
      {
        update: {
          phase: "idle" as const,
          checkedAt: null,
          installOnQuitPreference: {
            status: "unknown" as const,
            enabled: false as const,
            code: "UNKNOWN",
          },
        },
      },
    ],
    [
      "unknown own intent",
      {
        intents: {
          "update-install-on-quit": {
            id: "x",
            state: "unknown" as const,
            code: null,
          },
        },
      },
    ],
    [
      "pending automatic downloads",
      {
        intents: {
          "update-automatic-downloads": {
            id: "x",
            state: "pending" as const,
            code: null,
          },
        },
      },
    ],
    [
      "pending update",
      {
        intents: { update: { id: "x", state: "pending" as const, code: null } },
      },
    ],
    [
      "unknown update",
      {
        intents: { update: { id: "x", state: "unknown" as const, code: null } },
      },
    ],
    [
      "applying phase",
      {
        update: {
          phase: "applying" as const,
          version: "0.1.8",
          installOnQuitPreference: confirmedPreference,
        },
      },
    ],
    [
      "failed with recovery required",
      {
        update: {
          phase: "failed" as const,
          code: "UPDATE_CHECKSUM_MISMATCH",
          recoveryRequired: true,
          installOnQuitPreference: confirmedPreference,
        },
      },
    ],
    [
      "failed with an unknown code",
      {
        update: {
          phase: "failed" as const,
          code: "UPDATE_OUTCOME_UNKNOWN",
          recoveryRequired: false,
          installOnQuitPreference: confirmedPreference,
        },
      },
    ],
  ])("refuses %s", (_name, overrides) => {
    expect(installOnQuitPreferenceEligible(eligible(overrides))).toBe(false);
  });
  it("accepts a recoverable failure with a known code", () => {
    expect(
      installOnQuitPreferenceEligible(
        eligible({
          update: {
            phase: "failed",
            code: "UPDATE_DOWNLOAD_FAILED",
            recoveryRequired: false,
            installOnQuitPreference: confirmedPreference,
          },
        }),
      ),
    ).toBe(true);
  });
});

describe("canSetInstallOnQuitPreference", () => {
  it("requires the optional facade method and an eligible snapshot", () => {
    expect(canSetInstallOnQuitPreference(eligible(), capable)).toBe(true);
    expect(canSetInstallOnQuitPreference(eligible(), observationOnly)).toBe(
      false,
    );
    expect(
      canSetInstallOnQuitPreference(eligible({ status: "stale" }), capable),
    ).toBe(false);
  });
  it("refuses while its own intent is pending", () => {
    expect(
      canSetInstallOnQuitPreference(
        eligible({
          intents: {
            "update-install-on-quit": {
              id: "x",
              state: "pending",
              code: null,
            },
          },
        }),
        capable,
      ),
    ).toBe(false);
  });
});
