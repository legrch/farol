// How a step is read from the window: its state, and what is behind it.
import { rootRefusal } from "../computer/folder/root";
import { observedResult } from "../command/dispatch/intents";
import { setupCompletionChecks } from "./completion";
import { attemptOutgrown } from "../computer/connection/recovery";
import { deliveredUnknownEdit } from "../computer/folder/delivery";
import { dependencyFences } from "../command/admission/fences";
import { folderCheck, onlyFileMark } from "../computer/folder/mark";
import type { Intent } from "../contract/intent";
import type { WindowSnapshot } from "../contract/snapshot";
import { connectionChange } from "../computer/connection/refusals";
import { folderChange } from "../computer/folder/refusals";
import { WITHHELD_SINCE } from "../computer/settings/held";
import {
  refusedOverChange,
  STOP_UNFINISHED,
} from "../computer/settings/refusals";
import {
  savedSettings,
  type SetupCheckpoint,
  type SetupResultState,
} from "./model";

/** What an entity knows of its step before anything is said of it. */
type StepRules = Readonly<{
  step: SetupCheckpoint;
  /** Its commands; one that ends in a dot stands for all that begin so. */
  commands: readonly string[];
  /** Those of them whose success is the step's check. */
  confirming: readonly string[];
  /** An early refusal may leave the previous check current. */
  confirms?: (intent: Intent) => boolean;
  /** Whose uncertain results hold it. */
  fence: "chat" | "computer";
  /** Whether the saved settings hold a check of it, current or not. */
  checked: boolean;
  /** Whether it is confirmed only while the connection runs. */
  live?: boolean;
  /** Something of its own is still being read. */
  reading?: boolean;
  /** Its page was seen to be undone, whatever is saved. */
  undone?: boolean;
  /** Its page could not be read. */
  unread?: boolean;
  /** The server turns away what is confirmed here. */
  turnedAway?: boolean;
  /** An unknown result that a confirmed step answers. */
  settled?: (intent: Intent) => boolean;
  /** A refusal that no later answer of another subject ends. */
  standing?: (intents: readonly Intent[]) => Intent | undefined;
}>;

const named = (intent: Intent, commands: readonly string[]) =>
  commands.some((command) =>
    intent.id.startsWith(
      `settings:${command}${command.endsWith(".") ? "" : ":"}`,
    ),
  );

/** The step as the window shows it now: its state, and what is behind it. */
export function readStep(
  snapshot: WindowSnapshot,
  inputsChanged: boolean,
  local: readonly Intent[],
  rules: StepRules,
) {
  const { step, confirming } = rules;
  const settings = savedSettings(snapshot);
  const all = [...Object.values(snapshot.intents), ...local].map(
    observedResult,
  );
  const order = (intent: Intent) => snapshot.setupCheckOrder?.[intent.id] ?? 0;
  // A saved file mark alone is Farol's own to settle, not a result the owner
  // has to confirm; an unconfirmed stop behind it is.
  const marked =
    rules.fence !== "chat" &&
    onlyFileMark(snapshot, local) &&
    folderCheck(snapshot) !== "stop-unconfirmed";
  const checking = marked && folderCheck(snapshot) === "checking";
  const holding: Intent[] = [];
  const fence = dependencyFences(
    snapshot,
    rules.fence,
    local,
    false,
    marked,
    (intent) => holding.push(intent),
  );
  const intents = all.filter((intent) => named(intent, rules.commands));
  // The steps about the connection are confirmed only while this core observes
  // the runtime running; a saved one that does not run is restored, or is not
  // connected.
  const live = !rules.live || snapshot.connectionRuntime === "running";
  const held = settings?.connectors.secureMcp.runtime != null;
  // A limited session gives nothing back.
  const restoring =
    !live &&
    !snapshot.independentSession &&
    (snapshot.connectionRuntime === "resuming" ||
      (held && snapshot.connectionRuntime === "restoring"));
  const idle = !live && (held || restoring);
  const confirmed = setupCompletionChecks(
    snapshot.configuration?.status === "ready"
      ? snapshot.configuration.steps
      : undefined,
    {
      connectionRuntime: snapshot.connectionRuntime,
      buildId: snapshot.buildId ?? "",
      current: snapshot.status === "current" && snapshot.runtime === "ready",
      signInObservation: snapshot.signInObservation ?? null,
      signInCheck: snapshot.setupSignInCheck ?? null,
    },
  )[step];
  const current =
    snapshot.status === "current" &&
    snapshot.runtime === "ready" &&
    Boolean(snapshot.buildId) &&
    settings !== null;
  // Unknown is sticky even through observation loss or edits. A new input never
  // licenses repeating an operation whose original outcome remains unknown.
  const unconfirmed = intents.filter(
    (intent) =>
      intent.state === "unknown" &&
      // A read of the saved settings answered it; see answeredByRead.
      !intent.savedValueRead &&
      !attemptOutgrown(intent, snapshot, local) &&
      !deliveredUnknownEdit(intent, snapshot) &&
      !(confirmed && rules.settled?.(intent)),
  );
  const unknown = fence.unknown || unconfirmed.length > 0;
  const pending =
    checking || restoring || fence.pending || rules.reading === true;
  const latest = (found: readonly Intent[]) => Math.max(0, ...found.map(order));
  const applied = all.filter((intent) => intent.state === "applied");
  const checks = (intent: Intent) =>
    named(intent, confirming) || rules.confirms?.(intent) === true;
  const latestConfirmation = latest(applied.filter(checks));
  // The owner's word that the saved settings stand ends what was said of a
  // change that was not saved, and any change he made what the connection was
  // refused for.
  const keptAt = latest(
    applied.filter(({ id }) => /^settings:computer\.keep-settings:/u.test(id)),
  );
  const changedAt = latest(applied.filter(({ id }) => folderChange.test(id)));
  // Go took a later command of the connection, so the change that had not
  // finished before it refuses nothing any more. A refusal that Go gives before
  // it reads the unfinished Stop says nothing of it.
  const finishedAt = latest(
    all.filter(
      (intent) =>
        connectionChange.test(intent.id) &&
        !intent.cancelled &&
        (intent.state === "applied" ||
          (intent.state === "refused" &&
            ![
              STOP_UNFINISHED,
              "AUTHORITY_CHANGE_IN_PROGRESS",
              "CONNECTOR_ALREADY_RUNNING",
            ].includes(intent.code ?? ""))),
    ),
  );
  const outlived = (intent: Intent) =>
    intent.code === STOP_UNFINISHED &&
    intent.id.startsWith("settings:connector.") &&
    // Without an order nothing is known to be later.
    order(intent) > 0 &&
    order(intent) < finishedAt;
  const answered = intents.filter(
    (intent) =>
      intent.state === "refused" &&
      !intent.cancelled &&
      // Root changes stand only for a workspace that is still present.
      !rootRefusal(intent) &&
      !outlived(intent) &&
      !(
        WITHHELD_SINCE.has(intent.code ?? "") &&
        order(intent) < (refusedOverChange(intent) ? changedAt : keptAt)
      ) &&
      // Missing order cannot establish that a refusal predates this check.
      (!order(intent) || order(intent) >= latestConfirmation),
  );
  // The newest answer speaks. Where no order tells them apart, the one held
  // first does.
  const refusals = answered.sort((one, other) => order(other) - order(one));
  // A known refusal cannot change the inputs of a confirmed check. Only a
  // refused confirming check withdraws that success; uncertain effects stay fenced.
  const blocking =
    rules.standing?.(intents) ??
    refusals.find((intent) => !confirmed || checks(intent));
  const turnedAway =
    rules.turnedAway === true && confirmed && !inputsChanged && !blocking;
  const state: SetupResultState = unknown
    ? "unknown"
    : pending
      ? "pending"
      : blocking || turnedAway
        ? "refused"
        : !current || marked || rules.undone
          ? "missing"
          : inputsChanged
            ? "stale"
            : rules.unread
              ? "missing"
              : confirmed
                ? "success"
                : rules.checked
                  ? "stale"
                  : "missing";
  return {
    snapshot,
    local,
    all,
    rules,
    order,
    marked,
    checking,
    holding,
    intents,
    restoring,
    idle,
    confirmed,
    unconfirmed,
    keptAt,
    refusals,
    blocking,
    /** The refusal that speaks. */
    refusal: blocking ?? refusals[0],
    turnedAway,
    state,
  };
}
export type StepSeen = ReturnType<typeof readStep>;
