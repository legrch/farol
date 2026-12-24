import { connectorWorkspaceSelection } from "../pkg/product-settings/choice";
import { selectedConnectorApp } from "../pkg/product-settings/connector-app-selection";
import {
  ProductConfigurationCommandSchema,
  type ProductConfigurationCommand,
  type ProductSettings,
} from "../pkg/product-settings/contract";
import {
  routeReadiness,
  setupStepStale,
  type RouteReadinessState,
} from "./setup";
import { allFoldersChecked } from "./access";

// A projection of the existing configuration, never another settings store.
// In particular, neither visiting a step nor saving a key is verification.
export interface OnboardingFacts {
  readonly available: boolean;
  readonly chat: RouteReadinessState;
  readonly folder: RouteReadinessState;
  readonly hasFolder: boolean;
  readonly authority: string;
  readonly connectionIdentity: string;
  readonly verificationIdentity: string | null;
  readonly client: boolean;
  readonly tunnelId: string | null;
  readonly credentialStored: boolean;
  readonly runtime: "stopped" | "ready" | "unreachable" | "outcome_unknown";
  readonly runtimeCurrent: boolean;
  readonly attachmentCurrent: boolean;
  readonly outcomeUnknown: boolean;
}

export function onboardingFacts(
  settings: ProductSettings | null,
  buildId: string,
): OnboardingFacts {
  if (!settings)
    return {
      available: false,
      chat: "not-configured",
      folder: "not-configured",
      hasFolder: false,
      authority: "unavailable",
      connectionIdentity: "unavailable",
      verificationIdentity: null,
      client: false,
      tunnelId: null,
      credentialStored: false,
      runtime: "stopped",
      runtimeCurrent: false,
      attachmentCurrent: false,
      outcomeUnknown: false,
    };
  const connector = settings.connectors.secureMcp;
  const runtime = connector.runtime;
  const attachment = connector.attachment;
  const workspaceIds = settings.computer.workspaces
    .map((workspace) => workspace.workspaceId)
    .sort();
  const runtimeCurrent =
    connector.tunnelClient !== null &&
    connector.tunnelId !== null &&
    connector.credential === "stored" &&
    runtime !== null &&
    runtime.state === "ready" &&
    runtime.buildId === buildId &&
    runtime.computerGeneration === settings.computer.generation &&
    runtime.connectorGeneration === connector.generation;
  return {
    available: true,
    chat: routeReadiness(settings.setup.chatgpt),
    folder: routeReadiness(settings.setup.computer, {
      stale:
        setupStepStale(settings, "computer") ||
        !allFoldersChecked(settings, buildId),
    }),
    hasFolder: workspaceIds.length > 0,
    authority: JSON.stringify([
      buildId,
      settings.computer.generation,
      workspaceIds,
    ]),
    connectionIdentity: JSON.stringify([
      connector.generation,
      connector.tunnelId,
      connector.credential,
      connector.tunnelClient?.executableSha256 ?? null,
      selectedConnectorApp(connector),
    ]),
    verificationIdentity:
      runtime !== null &&
      connector.challenge !== null &&
      connectorWorkspaceSelection(settings) !== undefined
        ? JSON.stringify([
            runtime.buildId,
            runtime.runtimeGeneration,
            connector.challenge.challengeSha256,
            connector.challenge.runtimeGeneration,
            connectorWorkspaceSelection(settings),
            settings.computer.generation,
            connector.generation,
          ])
        : null,
    client: connector.tunnelClient !== null,
    tunnelId: connector.tunnelId,
    credentialStored: connector.credential === "stored",
    runtime: runtime?.state ?? "stopped",
    runtimeCurrent,
    attachmentCurrent:
      runtimeCurrent &&
      attachment !== null &&
      routeReadiness(settings.setup.connect) === "ready" &&
      attachment.buildId === buildId &&
      attachment.tunnelId === connector.tunnelId &&
      attachment.connectorGeneration === connector.generation &&
      attachment.computerGeneration === settings.computer.generation &&
      attachment.runtimeGeneration === runtime?.runtimeGeneration &&
      attachment.workspaceId === connectorWorkspaceSelection(settings),
    outcomeUnknown:
      settings.setup.connect.outcomeUnknown ||
      runtime?.state === "outcome_unknown",
  };
}

export type OnboardingMode = "embedded" | "external";

export function externalConnectorChallengeAllowed(
  facts: OnboardingFacts,
): boolean {
  return (
    facts.available &&
    (!facts.hasFolder || facts.folder === "ready") &&
    facts.runtimeCurrent &&
    facts.verificationIdentity !== null &&
    !facts.attachmentCurrent &&
    !facts.outcomeUnknown
  );
}

export function onboardingProgress(
  facts: OnboardingFacts,
  mode: OnboardingMode = "embedded",
): readonly boolean[] {
  if (!facts.available) return [false, false, false, false, false];
  // External Computer access does not depend on the embedded browser account.
  // This completes an optional step; it never changes sign-in evidence.
  const chat = mode === "external" || facts.chat === "ready";
  // Choosing whether to share folders is optional and complete as soon as
  // setup is available. Access and connector proof remain separate.
  const folder = true;
  const tunnel =
    (!facts.hasFolder || facts.folder === "ready") &&
    facts.runtime === "ready" &&
    facts.runtimeCurrent &&
    !facts.outcomeUnknown;
  const app = tunnel && folder && facts.attachmentCurrent;
  return [chat, folder, tunnel, app, chat && folder && tunnel && app];
}

export interface ActivationPort {
  readonly read: () => OnboardingFacts;
  readonly run: (command: ProductConfigurationCommand) => Promise<boolean>;
}
export type ActivationResult =
  | Readonly<{ ok: true }>
  | Readonly<{
      ok: false;
      reason:
        | "busy"
        | "prerequisite"
        | "invalid-fields"
        | "new-key-required"
        | "inspect-existing-operation"
        | "state-changed"
        | "command-failed"
        | "runtime-not-ready";
    }>;

