import {
  routeReadiness,
  setupStepStale,
  type RouteReadinessState,
} from "./readiness";
import type { ProductSettings } from "../configuration/contract";
import { allFoldersChecked } from "./access";
import {
  connectorConfirmed,
  selectedConnectorApp,
} from "../configuration/selected";

// A projection of the existing configuration, never another settings store.
// In particular, neither visiting a step nor saving a key is verification.
export interface OnboardingFacts {
  readonly available: boolean;
  readonly chat: RouteReadinessState;
  readonly folder: RouteReadinessState;
  readonly hasFolder: boolean;
  readonly authority: string;
  readonly connectionIdentity: string;
  readonly client: boolean;
  readonly tunnelId: string | null;
  readonly credentialStored: boolean;
  readonly runtime: "stopped" | "ready" | "unreachable" | "outcome_unknown";
  readonly runtimeCurrent: boolean;
  readonly confirmed: boolean;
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
      client: false,
      tunnelId: null,
      credentialStored: false,
      runtime: "stopped",
      runtimeCurrent: false,
      confirmed: false,
      outcomeUnknown: false,
    };
  const connector = settings.connectors.secureMcp;
  const runtime = connector.runtime;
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
    client: connector.tunnelClient !== null,
    tunnelId: connector.tunnelId,
    credentialStored: connector.credential === "stored",
    runtime: runtime?.state ?? "stopped",
    runtimeCurrent,
    confirmed: connectorConfirmed(settings),
    outcomeUnknown:
      settings.setup.connect.outcomeUnknown ||
      runtime?.state === "outcome_unknown",
  };
}
