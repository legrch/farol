// What the four setup steps share. When a step is done, what else holds it and
// its own words belong to its entity.
import type { Intent } from "../contract/intent";
import type { WindowSnapshot } from "../contract/snapshot";

/** The steps by the names their pages carry. Their order is the setup page's. */
export const stepNames = {
  signin: "Sign in",
  folders: "Workspaces",
  connection: "Connect this Mac",
  attachment: "Add to ChatGPT",
} as const;
export type SetupCheckpoint = keyof typeof stepNames;

export type SetupResultState =
  "success" | "stale" | "unknown" | "pending" | "refused" | "missing";
export type SetupAction = Readonly<{
  kind: "refresh" | "guide" | "chatgpt" | "keep";
  label: string;
  destination?: "setup-guide" | "tunnels";
}>;
export type SetupCheckResult = Readonly<{
  state: SetupResultState;
  allowed: boolean;
  cause: string;
  /** What Go says of an earlier connection's client that holds the step. */
  waited: string | null;
  action: SetupAction | null;
  actionError: Readonly<{ cause: string; action: SetupAction }> | null;
  // This window's own attempts behind what is shown: the unconfirmed ones
  // that hold the step, else the refusals it states.
  failures: readonly string[];
}>;
/** How an entity answers for its step: only confirmed success for current inputs can advance. */
export type StepCheck = (
  snapshot: WindowSnapshot,
  inputsChanged?: boolean,
  local?: readonly Intent[],
) => SetupCheckResult;

export function savedSettings(snapshot: WindowSnapshot) {
  return snapshot.configuration?.status === "ready"
    ? snapshot.configuration.settings
    : null;
}
