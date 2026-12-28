import {
  ProductSettingsSchema,
  type ProductConfigurationSnapshot,
  type ProductSettings,
  type SetupStepId,
} from "../../../src/pkg/product-settings/contract";

// First-run settings, the blank readiness step and the read errors: no IO, no
// clock, no store. Go applies the invalidation rules.

export function settingsError(error: unknown): ProductConfigurationSnapshot {
  const message = error instanceof Error ? error.message : "";
  if (message === "CONFIG_RENAME_REQUIRED") {
    return { status: "error", error: "CONFIG_RENAME_REQUIRED" };
  }
  if (message === "SETTINGS_CORRUPT") {
    return { status: "error", error: "SETTINGS_CORRUPT" };
  }
  if (message === "SETTINGS_UNSAFE") {
    return { status: "error", error: "SETTINGS_UNSAFE" };
  }
  return { status: "error", error: "SETTINGS_READ_FAILED" };
}

export function readiness(
  needsAction: string,
): ProductSettings["setup"][SetupStepId] {
  return {
    visited: false,
    skipped: false,
    configured: false,
    reachable: "unknown",
    verified: null,
    needsAction,
    unavailable: null,
    outcomeUnknown: false,
  };
}

export function defaultSettings(id: () => string): ProductSettings {
  return ProductSettingsSchema.parse({
    schema: 1,
    revision: 1,
    general: {
      openAtLaunch: "home",
      sidebarDefault: "full",
      activityDetail: "summary",
    },
    computer: {
      computerId: id(),
      generation: 1,
      name: "This Mac",
      commands: "none",
      workspaces: [],
      pendingEdit: null,
    },
    nativeHosts: { generation: 1, codex: null },
    connectors: {
      secureMcp: {
        generation: 1,
        profile: "farol",
        tunnelId: null,
        tunnelClient: null,
        credential: "missing",
        runtime: null,
        challenge: null,
        attachment: null,
      },
    },
    setup: {
      journey: { currentStep: "chatgpt", dismissed: false },
      chatgpt: readiness("Sign in to the isolated Farol browser."),
      computer: readiness("Add a read-only workspace."),
      connect: readiness("Configure the Farol-only Computer connection."),
      hosts: readiness("Review one scoped native host integration."),
      verify: readiness("Run each configured capability check."),
    },
  });
}
