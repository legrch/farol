import type {
  ComputerCustodyBegin,
  ComputerCustodyBegun,
  ComputerCustodySeparateScope,
} from "../../apps/desktop/bridge/wire";
import { selectedConnectorApp } from "../../apps/desktop/ipc/configuration/selected";
import { connectorWorkspaceSelection } from "../../apps/desktop/ipc/configuration/choice";
import type { ProductSettings } from "../../apps/desktop/ipc/configuration/contract";

type Said = Readonly<{
  status: "done" | "refused";
  code?: string;
  begun?: ComputerCustodyBegun;
}>;

const refused = (cause: string): Said => ({
  status: "refused",
  code: `CONNECTOR_APP_VERIFICATION_${cause}`,
});

// A stand-in for Go's answer to whether an app verification may go on, over the
// settings of a fixture. It knows enough of the rule to tell a scope that moved.
// The rule, its order and its text are Go's and are tested there.
export function appVerificationBegun(
  settings: ProductSettings,
  buildId: string,
  asked: ComputerCustodyBegin,
): Said {
  const connector = settings.connectors.secureMcp;
  const { runtime, challenge, tunnelId } = connector;
  const appName = selectedConnectorApp(connector);
  const workspaceId = connectorWorkspaceSelection(settings);
  // A check that began says that its scope moved, not what is missing now.
  const missing = (said: Said) =>
    asked.scope ? refused("STATE_CHANGED") : said;
  if (appName === null)
    return missing({
      status: "refused",
      code: "CONNECTOR_APP_TARGET_REQUIRED",
    });
  if (
    !runtime ||
    !challenge ||
    tunnelId === null ||
    workspaceId === undefined ||
    challenge.runtimeGeneration !== runtime.runtimeGeneration
  )
    return missing(refused("NOT_READY"));
  const scope = {
    tunnelId,
    connectorGeneration: String(connector.generation),
    computerGeneration: String(settings.computer.generation),
    runtimeGeneration: runtime.runtimeGeneration,
    challengeSha256: challenge.challengeSha256,
    buildId,
    ...(workspaceId === null ? {} : { workspaceId }),
    appName,
  };
  const same = (
    other: ComputerCustodyBegin["scope"] | ComputerCustodySeparateScope,
  ) =>
    other === undefined ||
    JSON.stringify(Object.entries(other).sort()) ===
      JSON.stringify(Object.entries(scope).sort());
  if (!same(asked.scope) || !same(asked.separate))
    return refused("STATE_CHANGED");
  if (!asked.separate && settings.setup.connect.outcomeUnknown)
    return refused("OUTCOME_UNKNOWN");
  return {
    status: "done",
    begun: { scope, prompt: `Go's text for ${appName}: ${challenge.value}` },
  };
}
