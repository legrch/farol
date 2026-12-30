import type { ProductSettings } from "../../ipc/configuration/contract";
import type { SetupCompletionContext } from "../../ipc/computer/completion";
import { onboardingFacts } from "../../ipc/computer/onboarding";
import { connectorRuntimeUncertain } from "../../ipc/configuration/uncertainty";
import { allFoldersChecked } from "../../ipc/computer/access";
import {
  connectorConfirmed,
  selectedConnectorApp,
} from "../../ipc/configuration/selected";

/**
 * The steps as the window shows them, over its own current state. It decides
 * nothing: Go judges a Finish (`domain/settings.Complete`).
 */
export function setupCompletionChecks(
  settings: ProductSettings | null,
  context: SetupCompletionContext,
) {
  const {
    buildId,
    signInObservation: observation,
    signInCheck: check,
  } = context;
  const facts = onboardingFacts(settings, buildId);
  const connector = settings?.connectors.secureMcp;
  const verified = settings?.setup.computer.verified;
  const workspace = settings?.computer.workspaces.find(
    (item) => item.workspaceId === verified?.workspaceId,
  );
  const admissible = Boolean(
    context.current &&
    buildId &&
    settings &&
    !settings.computer.pendingEdit &&
    !connectorRuntimeUncertain(settings),
  );
  const folders = Boolean(
    admissible &&
    settings &&
    !settings.setup.computer.outcomeUnknown &&
    facts.folder === "ready" &&
    workspace &&
    verified?.buildId === buildId &&
    verified.configRevision === settings.computer.generation &&
    allFoldersChecked(settings, buildId),
  );
  const connection =
    admissible &&
    facts.runtimeCurrent &&
    context.connectionRuntime === "running";
  return {
    signin: Boolean(
      admissible &&
      !settings?.setup.chatgpt.outcomeUnknown &&
      observation?.state === "authenticated" &&
      !observation.pending &&
      observation.buildId === buildId &&
      observation.binding &&
      check?.buildId === buildId &&
      check.binding.documentGeneration ===
        observation.binding.documentGeneration &&
      observation.binding.sequence >= check.binding.sequence &&
      settings?.setup.chatgpt.verified?.buildId === buildId &&
      settings.setup.chatgpt.reachable === "reachable",
    ),
    folders,
    connection,
    attachment: Boolean(
      connection &&
      !settings?.setup.connect.outcomeUnknown &&
      connector &&
      selectedConnectorApp(connector) !== null &&
      connectorConfirmed(settings!),
    ),
  };
}

export function setupCompletionAllowed(
  settings: ProductSettings | null,
  context: SetupCompletionContext,
): boolean {
  return Object.values(setupCompletionChecks(settings, context)).every(Boolean);
}
