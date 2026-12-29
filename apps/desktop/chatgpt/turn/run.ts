import {
  isValidAppTargetName,
  taskCallRefusal,
  taskInProgressRefusal,
} from "./task";
import { beginTurn, type TurnCall, type TurnRoute } from "./begin";
import { followTurn } from "./follow";
import { prepareTurn } from "./prepare";
import {
  TurnSeen,
  refusedCall,
  type ChatGptConnectorCheckResult,
  type ChatGptReadonlyTaskResult,
  type ChatGptSubmissionResult,
} from "./result";
import { sendTurn } from "./send";

/**
 * One turn, from the call to its result: the composer is filled, the message is
 * sent at most once, and the page is followed until the answer stands. Nothing
 * is ever sent again: whatever goes wrong once the Send may have left is
 * "outcome_unknown", and only before that is it a refusal.
 */
export async function runTurn(
  route: TurnRoute,
  call: TurnCall,
): Promise<ChatGptConnectorCheckResult | ChatGptSubmissionResult> {
  // This operation's explicit target, taken before any navigation. The route's
  // default binding for manual messages is never changed for one check.
  const requiredAppName = call.appTarget?.name ?? route.options.requiredAppName;
  const refusal = refuseCall(route, call, requiredAppName);
  if (refusal) return refusal;

  const turn = beginTurn(route, call, requiredAppName);
  try {
    const prepared = await prepareTurn(turn);
    if ("refused" in prepared) return prepared.refused;
    const sent = await sendTurn(turn, prepared);
    if (sent !== "submitted") return sent;
    if (call.observer.manualSubmissionOnly) return turn.seen.sendRequested();
    return await followTurn(turn, prepared);
  } catch (error) {
    if (call.observer.manualSubmissionOnly && call.observer.onCheckPhase)
      throw new CheckInterruption(turn.seen.interruption(error));
    return turn.seen.thrown(error);
  } finally {
    turn.timing("finished");
    route.leave(turn.active, call.local);
    call.observer.onCheckPhase?.(turn.seen.phase);
  }
}

// Carries physical facts only. Never forward the script error or page text.
export class CheckInterruption extends Error {
  constructor(readonly facts: ReturnType<TurnSeen["interruption"]>) {
    super("DEEP_TEST_INTERRUPTED");
  }
}

// Refuses before any task or sign-in state changes, also when no browser is
// open.
function refuseCall(
  route: TurnRoute,
  { profile, appTarget, attachments, observer }: TurnCall,
  requiredAppName: string | undefined,
): ChatGptReadonlyTaskResult | null {
  const unfit = taskCallRefusal({
    profile,
    hasAppTarget: Boolean(appTarget),
    attachmentCount: attachments.length,
    connectionCheck: Boolean(observer.connectionCheck),
    manualDeepTest: Boolean(observer.manualDeepTest),
    manualSubmissionOnly: Boolean(observer.manualSubmissionOnly),
    hasConnectorReceipt: Boolean(observer.readConnectorReceipt),
  });
  if (unfit !== null) return refusedCall(unfit);
  if (requiredAppName !== undefined && !isValidAppTargetName(requiredAppName))
    return new TurnSeen().refused("CHATGPT_APP_TARGET_INVALID");
  const busy = taskInProgressRefusal({
    taskInFlight: route.taskInFlight(),
  });
  return busy === null ? null : new TurnSeen().refused(busy);
}
