import type { GuideChoices } from "../../computer/folder/withdraw";
import type { WindowSnapshot } from "../../contract/snapshot";
import type { RendererFacade } from "../../contract/facade";
import type { Intent } from "../../contract/intent";
import type {
  ProductConfigurationCommand,
  ProductSettings,
} from "../../../ipc/configuration/contract";

export type SettingsProps = Readonly<{
  snapshot: WindowSnapshot;
  facade: RendererFacade;
}>;
export type SetupStepProps = Readonly<{
  setupStep?: "signin" | "connection" | "folders" | "attachment" | undefined;
  setupTestActionHost?: HTMLElement | null | undefined;
  setupInputsChanged?: boolean | undefined;
  onSetupInputsChange?: ((changed: boolean) => void) | undefined;
}>;
export type ActionDispatch =
  | Readonly<{ state: "not-sent" }>
  | Readonly<{ state: "attempted"; result: Intent | null }>;
export type Actions = {
  refresh(): Promise<Intent | null>;
  disabled: boolean;
  computerPauseReason: string | null;
  allowed(
    kind: ProductConfigurationCommand["kind"],
    workspaceId?: string,
    reduces?: boolean,
    guide?: GuideChoices,
  ): boolean;
  run(
    command: ProductConfigurationCommand,
    admit?: (current: WindowSnapshot) => boolean,
  ): Promise<Intent | null>;
  runClassified(
    command: ProductConfigurationCommand,
    admit?: (current: WindowSnapshot) => boolean,
  ): Promise<ActionDispatch>;
};
export type PageProps = SettingsProps &
  SetupStepProps & {
    settings: ProductSettings;
    actions: Actions;
  };
