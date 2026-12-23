import type {
  ProductConfigurationSnapshot,
  ProductSettings,
} from "../../../src/pkg/product-settings/contract";
import type { TaskModelPolicyResolver } from "../bridge/policy";

export const WORKSPACE_DRIFT_NEEDS_ACTION =
  "Farol withdrew a folder check because that folder no longer matches the one you approved. Check each folder; remove and add again any that keeps refusing, then connect.";

// The check evidence a drift observation is conditioned on: the folder's own
// saved check and the Computer step's current verification.
export function workspaceCheckEvidence(
  settings: ProductSettings,
  workspaceId: string,
): string {
  const workspace = settings.computer.workspaces.find(
    (item) => item.workspaceId === workspaceId,
  );
  return JSON.stringify({
    accessCheck: workspace?.accessCheck ?? null,
    verified: settings.setup.computer.verified ?? null,
  });
}
export type ProductSettingsStoreOptions = Readonly<{ root: string }>;

// Only trusted desktop composition can bind one original Go Stop parent to the
// stopped document Go publishes. These are phase receipts, never a renderer
// command, a generic Settings mutation or current Computer authority.
export type OriginalStopSelection = Readonly<{
  effectId: string;
  expectedRevision: number;
  expectedDigest: string;
  computerGeneration: number;
  connectorGeneration: number;
  consentDigest: string;
}>;
export type OriginalStopSettingsAck = Readonly<{
  effectId: string;
  revision: string;
  documentDigest: string;
  computerGeneration: string;
  connectorGeneration: string;
  consentDigest: string;
}>;
export type OriginalStopSettingsResult =
  | Readonly<{
      status: "committed";
      receipt: OriginalStopSettingsAck;
      settings: ProductSettings;
    }>
  | Readonly<{ status: "not_written" | "unknown" }>;

export type ProductConfigurationDependencies = Readonly<{
  taskModelPolicy?: TaskModelPolicyResolver;
  now?: () => string;
  id?: () => string;
  // The owner's home, whose credential stores can never be approved as a
  // workspace root. Defaults to this process's home directory.
  homeDirectory?: string;
  // The Computer identity a first run already gave the native profile, when
  // the settings themselves are not yet saved.
  computerId?: () => string | null;
}>;

export type MutationResult = Readonly<
  | {
      ok: true;
      snapshot: ProductConfigurationSnapshot;
    }
  | {
      ok: false;
      error:
        | "SETTINGS_UNAVAILABLE"
        | "SETTINGS_INPUT_INVALID"
        | "SETUP_INCOMPLETE"
        | "AUTHORITY_CHANGE_IN_PROGRESS"
        | "SETTINGS_WRITE_FAILED"
        | "CONNECTOR_APP_VERIFICATION_STATE_CHANGED"
        | "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN"
        | "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN"
        | "WORKSPACE_NOT_FOUND"
        | "WORKSPACE_SELECTION_PROTECTED"
        | "WORKSPACE_ROOT_CHANGED"
        | "WORKSPACE_MUTATION_NOT_PENDING"
        | "WORKSPACE_MUTATION_PROMOTION_PENDING";
      snapshot: ProductConfigurationSnapshot;
    }
>;
