import type { ProductConfigurationSnapshot } from "../../../src/pkg/product-settings/contract";
import type { TaskModelPolicyResolver } from "../bridge/policy";

export const WORKSPACE_DRIFT_NEEDS_ACTION =
  "Farol withdrew a folder check because that folder no longer matches the one you approved. Check each folder; remove and add again any that keeps refusing, then connect.";
export type ProductSettingsStoreOptions = Readonly<{ root: string }>;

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
