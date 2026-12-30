// The rows of Home under its card: what needs attention and what happened
// last, without drawing.
import type { ActivityEntry } from "../../computer/activity/entry";
import type { Intent } from "../../contract/intent";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { refusalAnswered } from "../../computer/check/attempt";
import { connectorRefusal } from "../../computer/connection/refusals";
import { actionNames } from "../../command/controls/names";
import { stepOf } from "../../checkpoint/control";
import { unresolvedActions } from "../../command/controls/unresolved";
import {
  activityCategory,
  activityGroupResult,
  activityGroups,
  eventState,
} from "../../computer/activity/model";
import { busyPingRefusal, pingRefusalText } from "../../computer/check/words";
import { everyStepRefusal } from "../../computer/settings/refusals";
import { setupProves } from "../setup/gate";

type Task = WindowSnapshot["tasks"]["tasks"][number];
type Destination = Parameters<RendererFacade["navigate"]>[0];

export type Attention = Readonly<{
  actionable: readonly Readonly<{ key: string; label: string; note: string }>[];
  signedOut: boolean;
  tasks: readonly Readonly<{
    key: string;
    taskId: string;
    turnId: string;
    label: string;
    note: string;
  }>[];
  refused: readonly Readonly<{
    key: string;
    title: string;
    note: string;
    destination: Destination;
  }>[];
}>;

function taskStatus(task: Task) {
  if (task.agent?.observation === "unavailable") return "Status unavailable";
  if (task.context?.phase === "outcome_unknown") return "Result unconfirmed";
  if (task.context?.phase === "blocked") return "Needs attention";
  return eventState(task.agent?.phase ?? task.lifecycle);
}

/** Where a task's row leads, by what the window holds when it is pressed. */
export function taskDestination(
  latest: WindowSnapshot,
  task: Readonly<{ taskId: string; turnId: string }>,
): Destination {
  const match = latest.tasks.tasks.find(
    (item) => item.taskId === task.taskId && item.turnId === task.turnId,
  );
  return latest.status === "current" &&
    latest.runtime === "ready" &&
    match &&
    match.agent?.observation !== "unavailable"
    ? { area: "chatgpt", taskId: match.taskId }
    : { area: "activity" };
}

/** What Home names as needing its owner, or null when there is nothing. */
export function attentionRows(
  snapshot: WindowSnapshot,
  local: readonly Intent[],
  {
    down,
    checkingFolders,
    signedOut,
  }: { down: boolean; checkingFolders: boolean; signedOut: boolean },
): Attention | null {
  const actionable = unresolvedActions(snapshot, local).filter(
    (action) =>
      !action.inProgress &&
      !action.id.startsWith("operation:") &&
      // Farol is settling that one itself.
      !(checkingFolders && action.id === "setup:computer"),
  );
  const tasks = snapshot.tasks.tasks.filter(
    (task) =>
      task.agent?.observation === "unavailable" ||
      task.context?.phase === "outcome_unknown" ||
      task.context?.phase === "blocked" ||
      ["failed", "cancelled", "outcome_unknown"].includes(
        task.agent?.phase ?? task.lifecycle,
      ),
  );
  // A refusal stays only while it can still be true: no later attempt went
  // through, and no passing setup step proves what it was for. A busy Ping
  // sent nothing and ends by itself; the Ping button says it.
  const refused = Object.values(snapshot.intents).filter(
    (intent) =>
      intent.state === "refused" &&
      !intent.cancelled &&
      !refusalAnswered(intent, snapshot.intents) &&
      !(
        intent.id.startsWith("connection-test:run:") &&
        busyPingRefusal(intent.code)
      ) &&
      !setupProves(intent, snapshot, local),
  );
  if (!signedOut && !actionable.length && !tasks.length && !refused.length)
    return null;
  return {
    actionable: actionable.map((item) => ({
      key: item.id,
      // While the engine is down a row names no action.
      label:
        (!down && item.id.startsWith("settings:")
          ? actionNames[item.id.split(":")[1]!]
          : undefined) ?? item.label,
      note:
        item.state === "unknown"
          ? "Its result is unconfirmed"
          : "Waiting for its result",
    })),
    signedOut,
    tasks: tasks.map((task) => ({
      key: `${task.taskId}:${task.turnId}`,
      taskId: task.taskId,
      turnId: task.turnId,
      label: task.label,
      note: taskStatus(task),
    })),
    refused: refused.map(refusedRow),
  };
}

function refusedRow(intent: Intent): Attention["refused"][number] {
  const [group, kind = ""] = intent.id.split(":");
  const ping = group === "connection-test";
  const action = actionNames[kind];
  const step = action ? stepOf(kind) : undefined;
  // The click goes where the row's words point.
  const inSetup =
    !ping && (!action || /^(computer|connector|chatgpt)\./u.test(kind));
  const setup = intent.connectorSetup;
  const failedAfterSave =
    setup?.credentials === "saved" &&
    (setup.connection === "refused" || setup.connection === "not-started");
  return {
    key: intent.id,
    title: ping ? "Ping did not go through" : "An action could not finish",
    note: ping
      ? pingRefusalText(intent.code)
      : (everyStepRefusal(intent) ??
        (failedAfterSave
          ? "The key is saved, but Farol did not connect."
          : null) ??
        connectorRefusal(intent.code) ??
        (action
          ? `${action} did not go through.${intent.code === "CHATGPT_SIGN_IN_REQUIRED" ? " ChatGPT was signed out." : ""}`
          : "Review setup before trying again")),
    destination: inSetup
      ? { area: "setup", ...(step ? { setupStep: step } : {}) }
      : { area: "activity" },
  };
}

/** The newest three groups of requests. */
export function recentGroups(activity: WindowSnapshot["activity"]) {
  return activityGroups(
    [...activity]
      .filter((row) => activityCategory(row) === "requests")
      .sort((a, b) => b.at - a.at),
  ).slice(0, 3);
}

export function recentRows(groups: readonly ActivityEntry[][]) {
  return groups.map((group) => {
    const event =
      group.find((item) => item.kind === "computer_shell_start") ?? group[0]!;
    const result = activityGroupResult(group);
    return {
      id: event.id,
      label: event.label,
      time:
        Number.isFinite(event.at) && Math.abs(event.at) <= 8.64e15
          ? new Date(event.at).toLocaleTimeString(undefined, {
              hour: "2-digit",
              minute: "2-digit",
            })
          : "Time unavailable",
      state:
        group.length > 1 ||
        event.kind === "computer.process.terminal" ||
        event.code === "CHATGPT_SEND_REQUESTED"
          ? result.text
          : eventState(event.phase),
    };
  });
}
