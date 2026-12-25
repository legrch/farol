import type { ConnectionRuntime, ConnectionStatusView } from "./status";

/*
 * The one reading of the connection. Home, the rail light, Connect, the menu
 * bar icon and the tray all say what this says, so a state in doubt never
 * reads better in one place than in another.
 */

export type ConnectionState =
  | "connected"
  | "connecting-again"
  | "checking"
  /** A saved connection that is not running and will not start by itself. */
  | "not-connected"
  | "needs-attention"
  /** Nothing saved and nothing running. */
  | "none";

export type ConnectionTone = "calm" | "checking" | "attention";

export type ConnectionFacts = Readonly<{
  runtime: ConnectionRuntime;
  /** Settings keep a runtime that was ready: there is one to give back. */
  held: boolean;
  /** That runtime belongs to this build, these workspaces and this key. */
  current: boolean;
  /** A check that ends by itself is under way. */
  looking: boolean;
  /** What was last observed of the server transport. */
  transport: ConnectionStatusView["state"] | null;
}>;

/** What main and the window each know of the connection, before any reading. */
export type ConnectionInputs = Readonly<{
  runtime: ConnectionRuntime;
  /** What the settings keep of the runtime. */
  saved: string | undefined;
  current: boolean;
  /** A limited session gives nothing back and checks nothing. */
  limited: boolean;
  /** A check or a command that ends by itself is under way. */
  checking: boolean;
  transport: ConnectionStatusView["state"] | null;
}>;

/** The one place that says which of those count. */
export function connectionFacts(inputs: ConnectionInputs): ConnectionFacts {
  const held =
    !inputs.limited &&
    (inputs.saved === "ready" || inputs.saved === "unreachable");
  return {
    runtime: inputs.runtime,
    held,
    current: inputs.current,
    // A check does not bring a stopped connection back.
    looking:
      !inputs.limited &&
      inputs.checking &&
      !(held && inputs.runtime === "stopped"),
    transport: inputs.transport,
  };
}

const failed: ReadonlySet<ConnectionStatusView["state"]> = new Set([
  "reconnecting",
  "unavailable",
  "action_required",
  "stopped",
]);

export function connectionState(facts: ConnectionFacts): ConnectionState {
  const { runtime, held, transport } = facts;
  // While Go gives the connection back, what was observed before is not news.
  if (runtime === "resuming" || (held && runtime === "restoring"))
    return "connecting-again";
  // A saved runtime that nothing runs is said as that, whatever was observed.
  const left = held && runtime !== "running";
  if (!left && transport !== null && failed.has(transport))
    return "needs-attention";
  // A missing or expired server poll is not the owner's problem.
  if (runtime === "running" && facts.current) return "connected";
  if (facts.looking) return "checking";
  return left ? "not-connected" : "none";
}

export function connectionTone(state: ConnectionState): ConnectionTone {
  if (state === "connected") return "calm";
  return state === "connecting-again" || state === "checking"
    ? "checking"
    : "attention";
}

/** The first words of each state, the same wherever it is said. */
export const connectionWords: Readonly<Record<ConnectionState, string>> = {
  connected: "Connected",
  "connecting-again": "Connecting again…",
  checking: "Checking connection…",
  "not-connected": "Not connected",
  "needs-attention": "Connection needs attention",
  none: "Not connected",
};
