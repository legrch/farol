import { setTimeout as delay } from "node:timers/promises";
import {
  activatedTaskSchema,
  appBindingSchema,
} from "../../../../apps/desktop/chat/probe";
import {
  TaskScriptNotDispatchedError,
  type TaskScriptDispatchGate,
} from "../../../../apps/desktop/chat/observe";
import {
  SUBMIT_WINDOW_MS,
  activationDecision,
  appVerificationRefusal,
} from "../../../../apps/desktop/chat/task";
import { raceDeadline } from "../../../pkg/deadline/deadline";
import type { Turn } from "./begin";
import { monotonicClock, monotonicNow } from "./clock";
import type { PreparedTurn, TurnTarget } from "./prepare";
import type { ChatGptReadonlyTaskResult } from "./result";
import { activateTaskScript, verifyChatGptAppScript } from "./scripts";

// The submit window: one message leaves, once, or the answer says that none
// did, or that nobody can tell.

/** The first result there is, or "submitted" once the page confirmed a click. */
export async function sendTurn(
  turn: Turn,
  prepared: PreparedTurn,
): Promise<ChatGptReadonlyTaskResult | "submitted"> {
  const { route, seen, active } = turn;
  const { observer } = turn.call;
  const { target } = prepared;
  const submitDeadline = monotonicNow() + SUBMIT_WINDOW_MS;
  let attempted = false;
  while (monotonicNow() < submitDeadline) {
    if (observer.connectionCheck && attempted) break;
    attempted = true;
    // A Cancel may have ended the turn while the page was prepared, or in the
    // pause before another try. The intent spends the owner's permit, so an
    // ended turn never asks for it.
    turn.throwIfCancelled();
    // The dispatch-intent record is written first (it is a disk write, and
    // anything may happen to the page while it lands), so that the identity
    // check is the last thing before the click script leaves this process:
    // nothing awaits between the check and the dispatch. The script then
    // compares the page's own location once more, in-page, before it clicks.
    await observer.onDispatchIntent?.();
    const beforeVerification = target.refusal();
    if (beforeVerification) return beforeVerification;
    if (turn.requiredAppName !== undefined) {
      const lost = await verifyApp(turn, target, turn.requiredAppName);
      if (lost) return lost;
    }
    // A Cancel waiting for its owner holds the Send back (see `holdSend`).
    // From the last look at the holds to the hand-over nothing is awaited and
    // no async function returns, so no hold is missed, and every check below is
    // made after the wait, the window's included. Keep this loop here.
    while (monotonicNow() < submitDeadline) {
      const held = route.heldSends(active.epoch);
      if (held.length === 0) break;
      await raceDeadline(
        Promise.all(held),
        submitDeadline,
        monotonicClock,
        () => null,
      );
      turn.throwIfCancelled();
    }
    turn.timing("send_requested");
    const last = lastRefusal(turn, target, submitDeadline);
    if (last) return last;
    // The last synchronous step before the Send script leaves this process.
    // From here the click may happen, so a Cancel goes through the page. Until
    // now (preparation, the dispatch intent and the checks that follow it
    // included) nothing was sent and the Stop the page may show is an older
    // generation's: a Cancel ends this turn locally through the observation
    // generation those checks read, and touches no page.
    active.dispatched = true;
    seen.phase = "awaiting_acknowledgement";
    const activated = activatedTaskSchema.safeParse(
      await handOver(turn, prepared, submitDeadline),
    );
    if (!activated.success)
      return seen.unknownWithoutTurn("CHATGPT_TASK_ERROR");
    const activation = activationDecision(activated.data);
    if (activation.kind === "activated") {
      seen.phase = "submitted";
      turn.timing("send_acknowledged");
      await observer.onSendAcknowledged?.();
      return "submitted";
    }
    // The page did not click and says so. That is a positive statement that
    // nothing was submitted.
    seen.phase = "not_attempted";
    if (activation.kind === "refused") return seen.refused(activation.code);
    // It found nothing to click, so until the next Send script leaves a Cancel
    // ends this turn locally again.
    active.dispatched = false;
    await delay(100);
  }
  return seen.refused("CHATGPT_SUBMIT_UNAVAILABLE");
}

async function verifyApp(
  turn: Turn,
  target: TurnTarget,
  appName: string,
): Promise<ChatGptReadonlyTaskResult | null> {
  const selected = appBindingSchema.safeParse(
    await turn.execute(
      target.candidate.webContents,
      verifyChatGptAppScript(appName, target.href()),
    ),
  );
  if (!selected.success) return turn.seen.refused("CHATGPT_UI_UNRECOGNIZED");
  const refusal = appVerificationRefusal(selected.data);
  return refusal === null ? null : turn.seen.refused(refusal);
}

// The app verification awaited the browser, and a hold may have waited: the
// identity, the Cancel, the owner's gate and the window are checked again.
// Synchronous, and it stays so: see the caller.
function lastRefusal(
  turn: Turn,
  target: TurnTarget,
  submitDeadline: number,
): ChatGptReadonlyTaskResult | null {
  const { observer } = turn.call;
  const moved = target.refusal();
  if (moved) return moved;
  if (observer.beforeSend && !observer.beforeSend())
    return turn.seen.refused("CHATGPT_SUBMIT_UNAVAILABLE");
  // The submit window began before the dispatch-intent write and the app
  // verification. Either may have taken the rest of it, and the activation
  // script is raced against this same deadline, so a click issued now could
  // land after the window closed and be reported as unknown. Past the deadline
  // nothing is clicked, so nothing was submitted.
  if (monotonicNow() >= submitDeadline)
    return turn.seen.refused("CHATGPT_SUBMIT_UNAVAILABLE");
  return null;
}

// Hands the Send script over in the tick it is called, and answers what the
// page said, or null where the window ended with the script on its way. Not an
// async function: a throw before the hand-over must reach the caller at once.
function handOver(
  turn: Turn,
  { target, task }: PreparedTurn,
  submitDeadline: number,
): Promise<unknown> {
  const { observer, profile } = turn.call;
  // The submit timeout and the runner race for this one script. The timeout
  // revokes the gate before it decides, and the runner checks it in the step
  // that hands the script over: a script not yet handed over can never run, so
  // the timeout then owns a proven non-send rather than an unknown one. The
  // gate also carries the submit deadline: the timer arms only after the
  // runner's native reads, which may stall.
  const gate: TaskScriptDispatchGate = {
    revoked: false,
    dispatched: false,
    notAfter: submitDeadline,
  };
  return raceDeadline<unknown, null>(
    turn.execute(
      target.candidate.webContents,
      activateTaskScript(
        target.href(),
        turn.requiredAppName,
        profile === "temporary-instant" && !turn.ping,
        profile === "connector-instant",
        observer.manualDeepTest || observer.connectionCheck
          ? task.preparedComposerText
          : undefined,
        observer.connectionCheck === true,
      ),
      true,
      gate,
    ),
    submitDeadline,
    monotonicClock,
    () => {
      gate.revoked = true;
      if (!gate.dispatched) throw new TaskScriptNotDispatchedError("deadline");
      return null;
    },
  );
}
