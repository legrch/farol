import {
  knownMethod,
  requiresOperationID,
  validate,
  type Json,
} from "./wire.ts";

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

// Reads by their wire kind whose lost answer still ends the client, and the
// pure observations that have an expiry rule of their own.
const endsClient: ReadonlySet<string> = new Set([
  // Each hands out work or news once: a dropped answer would lose it.
  "chat.browser.next",
  "computer.settings.document.next",
  "release.update.next",
  // The updater holds its channel for lost after one unanswered question.
  "release.update.status",
  // They start or record something.
  "computer.connector.catalogueverify",
  "computer.connector.verification",
  "computer.connector.verify",
  "computer.member.join",
  "computer.member.leave",
  "computer.tunnel.probe",
  "operation.log.append",
  "operation.log.flush",
  "operation.log.interrupted",
  "operation.log.labels",
  // Diagnostics expire by themselves (observation.ts).
  "computer.connector.health",
  "computer.connector.polling",
]);

// Whether an expired request of this method ends that request alone: its answer
// changes nothing but what the caller knows.
export function expiresAlone(method: string): boolean {
  return (
    knownMethod(method) &&
    !requiresOperationID(method) &&
    !endsClient.has(method)
  );
}

// Polls and diagnostics bring their own deadline and their own expiry.
export function expiresByItself(method: string): boolean {
  return (
    laneOf(method) !== undefined || method === "computer.connector.polling"
  );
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

// Go may wait 30 s for the execution fence before it answers these, and a
// recovery that could not have it waits as long again for the sentinel, so
// their caller waits longer than both.
const waitForFence: ReadonlySet<string> = new Set([
  "task.context.recover",
  "task.context.delete",
]);
export const fenceAnswerMillis = 75_000;

// A change that has a Codex checked runs its program first, for up to 30 s, and
// is then a change like any other.
const checksCodex = (method: string | undefined, body: Json | undefined) =>
  method === "computer.authority.change" &&
  typeof body === "object" &&
  body !== null &&
  "codex" in body;

// Go waits up to 45 s for the proof of a check before it records it.
const waitsForProof = "computer.custody.confirm";

// Trusted host budget only; never sent as transport or provider authority.
export function validCallDeadline(
  timeoutMs: number,
  deadlineAtMillis: number | undefined,
  method?: string,
  body?: Json,
): boolean {
  const longest =
    waitForFence.has(method ?? "") ||
    method === waitsForProof ||
    checksCodex(method, body)
      ? fenceAnswerMillis
      : 30_000;
  if (!Number.isFinite(timeoutMs) || timeoutMs <= 0 || timeoutMs > longest)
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
