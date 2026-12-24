import { BridgeError } from "../bridge/client.ts";

// Whether and when a lost Go core is started again. This is only the rule: it
// reads a clock and three conditions, starts no process and no timer, and does
// nothing by itself. Its caller tells it what happened to the engine and acts
// on the answer. It answers `start` once for each start it allows, and never
// before the exit of the previous child was observed.
//
// A start that was refused gets no second try, but only the desktop can tell
// that it was: a refusal Go makes before the handshake, such as of the fresh
// session claim, exits like a crash. It counts as a death and gets the tries of
// the budget.

export type RestartDecision =
  /**
   * Restart now: ask `spawning` before the new engine is spawned, and end with
   * `started` or one of the two failures.
   */
  | Readonly<{ kind: "start" }>
  /** Nothing to do until something is told to the policy. */
  | Readonly<{ kind: "wait" }>
  /** Call `look` again after this long. */
  | Readonly<{ kind: "after"; ms: number }>
  /** No automatic start any more; show it. Only `again` leaves this. */
  | Readonly<{ kind: "stop"; cause: "refused" | "budget" }>;

export type RestartConditions = Readonly<{
  /** Monotonic milliseconds. */
  now: () => number;
  /** A Quit has begun. */
  quitting: () => boolean;
  /** An update holds admission. */
  updating: () => boolean;
  /** The promotion lease is held. */
  leaseHeld: () => boolean;
}>;

export type RestartPolicy = Readonly<{
  /** The first startup finished; a core lost before this is not started again. */
  startupFinished(): void;
  /**
   * The client of the current core ended; was its child's exit observed? Told
   * again when an exit that was not observed is seen after all.
   */
  lost(observed: boolean): RestartDecision;
  /** As above, for a child of a failed start, whose client nobody holds. */
  observed(): RestartDecision;
  /**
   * Asked in the tick of the spawn, since Quit, an update or the lease may
   * have come since `start`. Any other answer gives the start back: it is not
   * counted, and nothing is spawned.
   */
  spawning(): RestartDecision;
  started(): RestartDecision;
  /** The start itself was rejected with this. */
  startFailed(error: unknown): RestartDecision;
  /** A later step failed and the new core was closed. */
  stepFailed(observed: boolean): RestartDecision;
  /** The owner asked for one more start. */
  again(): RestartDecision;
  look(): RestartDecision;
}>;

// The wait before each automatic start, counted over the starts of the last
// window. A start beyond the last one is not made.
const DELAYS_MS = [0, 2_000, 10_000] as const;
const WINDOW_MS = 10 * 60_000;
// An update and the lease give no notice of their end.
const RECHECK_MS = 1_000;

// A child that died or stopped answering during its start.
const DIED = new Set([
  "backend_unavailable",
  "transport_ended",
  "transport_failed",
  "truncated_frame",
  "response_timeout",
  "shell_metadata_delivery_failed",
  "shell_metadata_startup_timeout",
  "computer_publication_failed",
  "backend_cleanup_unconfirmed",
  "backend_terminal_unobserved",
]);
const UNOBSERVED = new Set([
  "backend_cleanup_unconfirmed",
  "backend_terminal_unobserved",
]);

// Anything not known to be a death is a refusal, which gets no second try.
function died(error: unknown): boolean {
  if (!(error instanceof BridgeError) || error.state === "refused")
    return false;
  // `unavailable` here is a child that never ran.
  if (error.code === "backend_unavailable") return error.state === "unknown";
  return DIED.has(error.code);
}

export function createRestartPolicy(
  conditions: RestartConditions,
): RestartPolicy {
  const { now, quitting, updating, leaseHeld } = conditions;
  let finished = false;
  let phase: "running" | "down" | "starting" | "stopped" = "running";
  let cause: "refused" | "budget" = "refused";
  // Whether the exit of the last child was observed, and since when it is gone.
  let gone = true;
  let since = 0;
  let asked = false;
  // A core lost while its start was still being finished.
  let lostAgain: Readonly<{ observed: boolean }> | null = null;
  let starts: readonly number[] = [];

  function down(observed: boolean): void {
    phase = "down";
    gone = observed;
    since = now();
    asked = false;
  }

  // The exit that was not observed has been observed now.
  function seen(): void {
    if (gone) return;
    gone = true;
    since = now();
  }

  const held = () => updating() || leaseHeld();

  function look(): RestartDecision {
    if (quitting()) return { kind: "wait" };
    if (phase === "stopped") return { kind: "stop", cause };
    if (phase !== "down" || !gone) return { kind: "wait" };
    const at = now();
    starts = starts.filter((start) => at - start <= WINDOW_MS);
    const delay = asked ? 0 : DELAYS_MS[starts.length];
    if (delay === undefined) {
      phase = "stopped";
      cause = "budget";
      return { kind: "stop", cause };
    }
    if (at < since + delay) return { kind: "after", ms: since + delay - at };
    if (held()) return { kind: "after", ms: RECHECK_MS };
    phase = "starting";
    lostAgain = null;
    starts = [...starts, at];
    return { kind: "start" };
  }

  return {
    startupFinished: () => {
      finished = true;
    },
    lost: (observed) => {
      if (finished && phase === "running") down(observed);
      else if (phase === "starting") lostAgain = { observed };
      else if (observed) seen();
      return look();
    },
    observed: () => {
      if (phase === "starting" && lostAgain) lostAgain = { observed: true };
      else seen();
      return look();
    },
    spawning: () => {
      if (phase !== "starting") return look();
      if (!quitting() && !held()) return { kind: "start" };
      phase = "down";
      starts = starts.slice(0, -1);
      return look();
    },
    started: () => {
      if (phase === "starting") {
        if (lostAgain) down(lostAgain.observed);
        else phase = "running";
      }
      return look();
    },
    startFailed: (error) => {
      if (phase !== "starting") return look();
      const observed = !(
        error instanceof BridgeError && UNOBSERVED.has(error.code)
      );
      if (died(error)) down(observed);
      else {
        phase = "stopped";
        cause = "refused";
        gone = observed;
      }
      return look();
    },
    stepFailed: (observed) => {
      if (phase === "starting") down(observed);
      return look();
    },
    again: () => {
      if (phase === "stopped") {
        phase = "down";
        since = now();
        asked = true;
      }
      return look();
    },
    look,
  };
}
