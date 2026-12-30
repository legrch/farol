import type { z } from "zod";
import type { ChatGptPageObservation } from "../policy";
import { appBindingFailureCode } from "../surface/policy";
import type {
  activatedTaskSchema,
  appBindingSchema,
  preparedTaskSchema,
} from "./probe";

// The pure decisions of a ChatGPT submission, taken from the facts the route
// has just read. The route keeps every await, every read of the live window
// and every side effect, and calls these where the inline checks stood.
//
// One rule runs through all of them: the moment a send may have left, no
// failure is a statement that nothing was sent. Before that moment a refusal
// is `failed_before_submit`; from the moment the click is requested, a throw,
// an unreadable acknowledgement or a lost page is `outcome_unknown`, and only
// the page's own in-page refusal (which touched nothing) takes the phase back.
// Nothing here retries, and nothing turns an unknown outcome into a known one.

export type SubmissionPhase =
  "not_attempted" | "awaiting_acknowledgement" | "submitted";

// Budgets ------------------------------------------------------------------

export const PING_BUDGET_MS = 15_000;
// How long a Ping lets a page that has just opened draw its composer.
export const PING_READY_MS = 6_000;

/** Whether an address is a new ordinary chat: home itself, and neither a kept
 * conversation nor a temporary chat it may have been sent on to. */
export function newOrdinaryChat(url: string, homeUrl: string): boolean {
  const [page, home] = [new URL(url), new URL(homeUrl)];
  return (
    page.origin === home.origin &&
    page.pathname === home.pathname &&
    page.searchParams.get("temporary-chat") !== "true"
  );
}
export const DEFAULT_TASK_TIMEOUT_MS = 180_000;
export const SUBMIT_WINDOW_MS = 5_000;

// A Ping ends at the click acknowledgement, so it gets a short budget; every
// other task, and every observation, gets the configured one.
export function taskDeadline(
  now: number,
  ping: boolean,
  taskTimeoutMs: number | undefined,
): number {
  return (
    now + (ping ? PING_BUDGET_MS : (taskTimeoutMs ?? DEFAULT_TASK_TIMEOUT_MS))
  );
}

// Rounded up: a timer armed with a fractional delay is truncated, so it could
// fire while a fractional monotonic reading is still just below the deadline.
export function remainingMs(deadline: number, now: number): number {
  return Math.max(0, Math.ceil(deadline - now));
}

export type TaskCallFacts = Readonly<{
  hasAppTarget: boolean;
  attachmentCount: number;
  ping: boolean;
}>;

// A Ping is one app-bound send without attachments. Any other mix is refused
// before anything is touched.
export function taskCallRefusal(
  facts: TaskCallFacts,
): "CHATGPT_SUBMIT_UNAVAILABLE" | null {
  if (facts.ping && (!facts.hasAppTarget || facts.attachmentCount !== 0))
    return "CHATGPT_SUBMIT_UNAVAILABLE";
  return null;
}

export function isValidAppTargetName(name: string): boolean {
  return /^[A-Za-z0-9][A-Za-z0-9 ._-]{0,63}$/u.test(name);
}

export function taskInProgressRefusal(
  facts: Readonly<{ taskInFlight: boolean }>,
): "CHATGPT_TASK_IN_PROGRESS" | null {
  return facts.taskInFlight ? "CHATGPT_TASK_IN_PROGRESS" : null;
}

// Readiness ------------------------------------------------------------------------

export type ReadinessRefusal =
  | Readonly<{ state: "not_authenticated"; code: "CHATGPT_SIGN_IN_REQUIRED" }>
  | Readonly<{
      state: "failed_before_submit";
      code: "CHATGPT_PAGE_UNREACHABLE" | "CHATGPT_UI_UNRECOGNIZED";
    }>;

// The first read after the page opens: an unreachable page keeps its own code.
export function initialReadinessRefusal(
  readiness: ChatGptPageObservation,
): ReadinessRefusal | null {
  if (readiness.state === "signed_out")
    return { state: "not_authenticated", code: "CHATGPT_SIGN_IN_REQUIRED" };
  if (readiness.state !== "authenticated")
    return {
      state: "failed_before_submit",
      code:
        readiness.code === "CHATGPT_PAGE_UNREACHABLE"
          ? "CHATGPT_PAGE_UNREACHABLE"
          : "CHATGPT_UI_UNRECOGNIZED",
    };
  return null;
}

// Every later read of the same question, including the one that stands in for
// a read that is missing or stale: anything but a signed-out page is an
// unrecognized one.
export function readinessRefusal(
  state: ChatGptPageObservation["state"] | undefined,
): ReadinessRefusal {
  return state === "signed_out"
    ? { state: "not_authenticated", code: "CHATGPT_SIGN_IN_REQUIRED" }
    : { state: "failed_before_submit", code: "CHATGPT_UI_UNRECOGNIZED" };
}

// The app binding ---------------------------------------------------------------

type AppBinding = z.infer<typeof appBindingSchema>;

type AppBindingRefusalCode =
  | "CHATGPT_TASK_NAVIGATED_BEFORE_SUBMIT"
  | ReturnType<typeof appBindingFailureCode>;

// The binding made before the composer is touched. A page that moved, or an
// app that cannot be bound, refuses; a bound app proceeds.
export function appBindingRefusal(
  binding: AppBinding,
): AppBindingRefusalCode | null {
  if (binding.state === "navigated")
    return "CHATGPT_TASK_NAVIGATED_BEFORE_SUBMIT";
  if (binding.state === "blocked") return appBindingFailureCode(binding.reason);
  return null;
}

// The verification made immediately before Send. An app whose selection is
// gone, or not yet observed, is a lost selection rather than a missing one.
export function appVerificationRefusal(
  binding: AppBinding,
): AppBindingRefusalCode | null {
  if (binding.state === "navigated")
    return "CHATGPT_TASK_NAVIGATED_BEFORE_SUBMIT";
  if (binding.state === "blocked")
    return binding.reason === "missing" ||
      binding.reason === "selection_not_observed"
      ? "CHATGPT_APP_SELECTION_LOST"
      : appBindingFailureCode(binding.reason);
  return null;
}

// The prepared composer ---------------------------------------------------------

type Prepared = z.infer<typeof preparedTaskSchema>;
export type PreparedSnapshot = Extract<Prepared, { ready: boolean }>;

type PreparedDecision =
  // The page itself refused before typing anything.
  | Readonly<{
      kind: "refused";
      code:
        | "CHATGPT_TASK_NAVIGATED_BEFORE_SUBMIT"
        | "CHATGPT_APP_SELECTION_LOST"
        | "CHATGPT_COMPOSER_DRAFT_PRESENT";
    }>
  // The composer is not ready, or a Ping has no text fence.
  | Readonly<{ kind: "unavailable" }>
  | Readonly<{ kind: "ready"; task: PreparedSnapshot }>;

export function preparedTaskDecision(
  prepared: Prepared,
  facts: Readonly<{ requiresComposerText: boolean }>,
): PreparedDecision {
  if ("navigated" in prepared)
    return { kind: "refused", code: "CHATGPT_TASK_NAVIGATED_BEFORE_SUBMIT" };
  if ("appSelectionLost" in prepared)
    return { kind: "refused", code: "CHATGPT_APP_SELECTION_LOST" };
  if ("draftPresent" in prepared)
    return { kind: "refused", code: "CHATGPT_COMPOSER_DRAFT_PRESENT" };
  if (!prepared.ready) return { kind: "unavailable" };
  if (facts.requiresComposerText && prepared.preparedComposerText === undefined)
    return { kind: "unavailable" };
  return { kind: "ready", task: prepared };
}

// The Send click ------------------------------------------------------------------

type Activated = z.infer<typeof activatedTaskSchema>;

type ActivationDecision =
  // The page declined to click and says so: nothing was submitted. This is the
  // only statement that takes the phase back to `not_attempted`.
  | Readonly<{
      kind: "refused";
      code:
        | "CHATGPT_TASK_NAVIGATED_BEFORE_SUBMIT"
        | "CHATGPT_APP_SELECTION_LOST"
        | "CHATGPT_COMPOSER_DRAFT_PRESENT";
    }>
  | Readonly<{ kind: "activated" }>
  // No click and no refusal: the control was not ready yet.
  | Readonly<{ kind: "not_activated" }>;

export function activationDecision(activated: Activated): ActivationDecision {
  if ("navigated" in activated)
    return { kind: "refused", code: "CHATGPT_TASK_NAVIGATED_BEFORE_SUBMIT" };
  if ("appSelectionLost" in activated)
    return { kind: "refused", code: "CHATGPT_APP_SELECTION_LOST" };
  if ("draftPresent" in activated)
    return { kind: "refused", code: "CHATGPT_COMPOSER_DRAFT_PRESENT" };
  return activated.activated
    ? { kind: "activated" }
    : { kind: "not_activated" };
}

export function submissionMayHaveOccurred(phase: SubmissionPhase): boolean {
  return phase === "awaiting_acknowledgement" || phase === "submitted";
}

export function isTaskDocumentUnavailable(error: unknown): boolean {
  return (
    error instanceof Error &&
    error.message === "ChatGPT task document unavailable"
  );
}

// What a throw becomes. A throw once the click was requested is unknown, and a
// page that disappeared under it says so; before that it is a refusal. A throw
// that is the runner's own refusal to issue the Send script (`notDispatched`)
// is a refusal even inside the click window: no script reached the page, so
// nothing was clicked. It never lowers an already submitted phase, whose later
// scripts say nothing about the Send that happened.
export function taskThrowOutcome(
  facts: Readonly<{
    phase: SubmissionPhase;
    documentChanged: boolean;
    notDispatched?: boolean;
  }>,
):
  | Readonly<{
      state: "outcome_unknown";
      code: "CHATGPT_TASK_PAGE_LOST" | "CHATGPT_TASK_ERROR";
    }>
  | Readonly<{
      state: "failed_before_submit";
      code:
        "CHATGPT_TASK_NAVIGATED_BEFORE_SUBMIT" | "CHATGPT_SUBMIT_UNAVAILABLE";
    }> {
  const unsent =
    facts.phase === "not_attempted" ||
    (facts.phase === "awaiting_acknowledgement" &&
      facts.notDispatched === true);
  if (!unsent)
    return {
      state: "outcome_unknown",
      code: facts.documentChanged
        ? "CHATGPT_TASK_PAGE_LOST"
        : "CHATGPT_TASK_ERROR",
    };
  return {
    state: "failed_before_submit",
    code: facts.documentChanged
      ? "CHATGPT_TASK_NAVIGATED_BEFORE_SUBMIT"
      : "CHATGPT_SUBMIT_UNAVAILABLE",
  };
}
