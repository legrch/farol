import { validate, type Json } from "./wire.ts";

// Read-only requests that keep their own wire sequence and expiry rules.
export type ReadLane = "browser" | "settings" | "health";

export function laneOf(method: string): ReadLane | undefined {
  return method === "chat.browser.next"
    ? "browser"
    : method === "computer.settings.document.next"
      ? "settings"
      : method === "computer.connector.health"
        ? "health"
        : undefined;
}

// Wire IDs are private to the client: callers may not choose one that could
// collide with the sequenced namespace, or be mistaken for another lane.
export function reservedRequestId(id: string): boolean {
  return id.startsWith("desktop-poll-") || id.startsWith("desktop-call:");
}

export function wireRequestId(
  lane: ReadLane | undefined,
  nonce: string,
  sequence: bigint,
): string {
  return lane === undefined
    ? `desktop-call:${nonce}:${sequence}`
    : `desktop-poll-${lane}:${nonce}:${sequence}`;
}

// How long the connector's stream waits for a call that Go answers within its
// 15 s execution lease: the lease and a margin for delivery. A call that expires
// there ends the whole stream, so it is not given up while Go may still answer.
// The lease starts when Go reaches the call, so for a call that names no
// deadline this is how long the engine may be silent: an answer to a call sent
// before it starts the wait anew.
export const leaseAnswerMillis = 18_000;
// What such a call may wait in all, however busy the engine stays: the longest
// deadline a caller may name.
export const queuedAnswerMillis = 30_000;

// Trusted host budget only; never sent as transport or provider authority.
export function validCallDeadline(
  timeoutMs: number,
  deadlineAtMillis: number | undefined,
): boolean {
  if (!Number.isFinite(timeoutMs) || timeoutMs <= 0 || timeoutMs > 30000)
    return false;
  return (
    deadlineAtMillis === undefined || Number.isSafeInteger(deadlineAtMillis)
  );
}

// A read-only lane or polling observation never carries an operation fence and
// its body must be exactly the request its method defines.
export function validCallBody(
  input: Readonly<{
    id: string;
    body: Json;
    operationId: string | undefined;
    lane: ReadLane | undefined;
    polling: boolean;
  }>,
): boolean {
  const { id, body, operationId, lane, polling } = input;
  if (!validate("id", id)) return false;
  if (
    polling &&
    (operationId !== undefined ||
      !validate("ComputerConnectorPollingRequest", body))
  )
    return false;
  if (lane === undefined) return true;
  if (operationId !== undefined) return false;
  return validate(
    lane === "browser"
      ? "BrowserNext"
      : lane === "settings"
        ? "SettingsDocumentNext"
        : "ComputerConnectorHealthRequest",
    body,
  );
}
