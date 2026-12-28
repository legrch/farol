import { useEffect, useState, type ReactNode } from "react";
import type {
  ProductConfigurationCommand,
  ProductSettings,
} from "../../../src/pkg/product-settings/contract";
import type { Intent } from "./contract/intent";
import type { RendererFacade } from "./contract/facade";
import type { WindowSnapshot } from "./contract/snapshot";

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
export function Group({
  title,
  children,
  showTitle = true,
}: {
  title: string;
  children: ReactNode;
  showTitle?: boolean;
}) {
  return (
    <section className="settings-group" aria-label={title}>
      {showTitle && <h3>{title}</h3>}
      {children}
    </section>
  );
}
export function Command({
  command,
  actions,
  children,
  className = "subtle",
  disabled = false,
  admit,
}: {
  command: ProductConfigurationCommand;
  actions: Actions;
  children: ReactNode;
  className?: string;
  disabled?: boolean;
  admit?: (current: WindowSnapshot) => boolean;
}) {
  const workspaceId =
    "workspaceId" in command ? command.workspaceId : undefined;
  return (
    <button
      type="button"
      className={className}
      disabled={disabled || !actions.allowed(command.kind, workspaceId)}
      onClick={() => void actions.run(command, admit)}
    >
      {children}
    </button>
  );
}
// The failures of this window's own actions the owner has been shown.
const told = new WeakMap<RendererFacade, Set<string>>();

/**
 * A result the owner arrives at is a status. It is an alert when it is the
 * failure of an action of theirs that they have not been shown yet, and stays
 * one while it is in front of them.
 */
export function GateNotice({
  facade,
  failures,
  unseen = false,
  shown = true,
  className,
  state,
  awaiting,
  children,
}: {
  facade: RendererFacade;
  failures: readonly string[];
  /** Mounted out of sight: it says nothing and counts nothing as shown. */
  unseen?: boolean;
  shown?: boolean;
  className: string;
  state?: string;
  awaiting?: boolean | undefined;
  children: ReactNode;
}) {
  const [mine] = useState(() => new Set<string>());
  const known = told.get(facade);
  const news =
    !unseen &&
    failures.some((failure) => mine.has(failure) || !known?.has(failure));
  useEffect(() => {
    if (unseen) return;
    const seen = told.get(facade) ?? new Set<string>();
    told.set(facade, seen);
    for (const failure of failures)
      if (!seen.has(failure)) {
        seen.add(failure);
        mine.add(failure);
      }
  });
  return shown ? (
    <div
      className={className}
      role={news ? "alert" : "status"}
      data-result-state={state}
      data-confirmation-pending={awaiting}
    >
      {children}
    </div>
  ) : null;
}
