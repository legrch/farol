import {
  ProductSettingsSchema,
  type ProductConfigurationSnapshot,
  type ProductSettings,
  type SetupStepId,
} from "../../../pkg/product-settings/contract";

// Pure invalidation and readiness rules over ProductSettings: no IO, no clock,
// no store. Moved verbatim from configuration/product.ts.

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

export function withoutRecovery(
  readiness: ProductSettings["setup"]["verify"],
): ProductSettings["setup"]["verify"] {
  const { recovery: _recovery, ...rest } = readiness;
  return rest;
}

export function connectorConfigured(
  connector: ProductSettings["connectors"]["secureMcp"],
): boolean {
  return (
    connector.tunnelClient !== null &&
    connector.tunnelId !== null &&
    connector.credential === "stored"
  );
}

// What the owner chose about this computer. A generation move that leaves it as
// it was came from Farol's own file mark or folder check.
function ownerChoices(settings: ProductSettings): string {
  const {
    generation: _generation,
    pendingEdit: _pendingEdit,
    workspaces,
    ...computer
  } = settings.computer;
  return JSON.stringify([
    computer,
    workspaces.map(({ accessCheck: _check, ...folder }) => folder),
  ]);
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
