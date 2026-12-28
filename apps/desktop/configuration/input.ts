import type { ProductConfigurationSnapshot } from "../../../src/pkg/product-settings/contract";
import type { TaskModelPolicyResolver } from "../bridge/task/policy";
import type { SettingsDocumentChange } from "../bridge/wire";

export type ProductSettingsStoreOptions = Readonly<{ root: string }>;

export type ProductConfigurationDependencies = Readonly<{
  taskModelPolicy?: TaskModelPolicyResolver;
  now?: () => string;
  id?: () => string;
  // The Computer identity a first run already gave the native profile, when
  // the settings themselves are not yet saved.
  computerId?: () => string | null;
  /** The owner's changes that may not be saved. */
  unanswered?: () => readonly SettingsDocumentChange[];
}>;

type PageReading = Readonly<{ documentGeneration: number; sequence: number }>;

/**
 * The sign-in at a Finish, which the desktop alone sees: the ChatGPT page as it
 * is now, and the check the owner made in setup. Go judges it.
 */
export type SetupSignIn = Readonly<{
  state: "authenticated" | "signed_out" | "unknown";
  binding: PageReading | null;
  check: Readonly<{ buildId: string; binding: PageReading }> | null;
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
        | "SETTINGS_NOT_SAVED"
        | "SETTINGS_NOT_SAVED_CONNECTION_STOPPED"
        | "SETTINGS_NOT_SAVED_KEY_SAVED"
        | "SETTINGS_NOT_SAVED_FOLDER_SAVED"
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
