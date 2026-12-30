import {
  isValidAppTargetName,
  taskCallRefusal,
  taskInProgressRefusal,
} from "./task";
import { beginTurn, type TurnCall, type TurnRoute } from "./begin";
import { prepareTurn } from "./prepare";
import {
  TurnSeen,
  refusedCall,
  type ChatGptReadonlyTaskResult,
  type ChatGptSubmissionResult,
} from "./result";
import { sendTurn } from "./send";

// A click acknowledgement ends the turn. An unknown outcome never triggers another Send.
export async function runTurn(
  route: TurnRoute,
  call: TurnCall,
): Promise<ChatGptReadonlyTaskResult | ChatGptSubmissionResult> {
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
    // The document may have changed before the click acknowledgement arrived.
    if (route.awaitingCommit())
      return turn.seen.unknown("CHATGPT_TASK_PAGE_LOST");
    return turn.seen.sendRequested();
  } catch (error) {
    return turn.seen.thrown(error);
  } finally {
    route.leave(turn.active, call.local);
  }
}

// Refuses before any task or sign-in state changes, also when no browser is
// open.
function refuseCall(
  route: TurnRoute,
  { appTarget, attachments, observer }: TurnCall,
  requiredAppName: string | undefined,
): ChatGptReadonlyTaskResult | null {
  const unfit = taskCallRefusal({
    hasAppTarget: Boolean(appTarget),
    attachmentCount: attachments.length,
    ping: Boolean(observer.ping),
  });
  if (unfit !== null) return refusedCall(unfit);
  if (requiredAppName !== undefined && !isValidAppTargetName(requiredAppName))
    return new TurnSeen().refused("CHATGPT_APP_TARGET_INVALID");
  const busy = taskInProgressRefusal({
    taskInFlight: route.taskInFlight(),
  });
  return busy === null ? null : new TurnSeen().refused(busy);
}
