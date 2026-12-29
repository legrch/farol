import { raceDeadline } from "../../../../src/pkg/deadline/deadline";
import type { Turn } from "./begin";
import { monotonicClock } from "../clock";
import type { ChatGptRouteSurface } from "../surface/surface";

const INVALIDATION_POLL_MS = 25;

/**
 * Waits for one answer about the connector's local receipt: whether it is
 * there, null at the turn's deadline, or "invalidated" as soon as the page or
 * the observation it belongs to is gone. Whatever ends the wait, its interval
 * and its deadline timer end with it.
 */
export function waitForReceipt(
  turn: Turn,
  page: ChatGptRouteSurface,
  read: () => Promise<boolean>,
): Promise<boolean | null | "invalidated"> {
  let invalidation: ReturnType<typeof setInterval> | undefined;
  const wait = new AbortController();
  return Promise.race([
    raceDeadline(
      read(),
      turn.deadline,
      monotonicClock,
      () => null,
      wait.signal,
    ),
    new Promise<"invalidated">((resolve) => {
      invalidation = setInterval(() => {
        if (observationLost(turn, page)) resolve("invalidated");
      }, INVALIDATION_POLL_MS);
    }),
  ]).finally(() => {
    if (invalidation !== undefined) clearInterval(invalidation);
    wait.abort();
  });
}

/** The page this turn follows is no longer the route's, or no longer its. */
export function observationLost(
  turn: Turn,
  page: ChatGptRouteSurface,
): boolean {
  return (
    turn.superseded() || turn.route.surface() !== page || page.isDestroyed()
  );
}
