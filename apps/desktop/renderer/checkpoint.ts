// What the four setup steps share: how a step is read from the window, and how
// its result is told. When a step is done, what else holds it and its own words
// belong to its entity.
import { folderLimitRefusal } from "../../../src/ui/access";
import { connectorRuntimeUncertain } from "../../../src/pkg/product-settings/uncertainty";
import { setupCompletionChecks } from "../../../src/ui/setup-completion";
import { connectorRefusal } from "../../../src/ui/remedy";
import { SETTINGS_UNUSABLE } from "../../../src/ui/root";
import {
  attemptOutgrown,
  commandAllowed,
  deliveredUnknownEdit,
  dependencyFences,
  earlierClientSaid,
  folderCheck,
  onlyFileMark,
  recoverableKeyFence,
  outcomeUnconfirmed,
  STOP_UNCONFIRMED,
  unconfirmedStop,
} from "../../../src/ui/renderer/command-eligibility";
import type { Intent, WindowSnapshot } from "../../../src/ui/renderer/contract";
import {
  connectionChange,
  helperRefusal,
  keyRejected,
  startLimitRefusal,
} from "./computer/connection/refusals";
import { folderChange } from "./computer/folder/refusals";
import {
  changeHeld,
  HELD_CHANGE,
  heldSaid,
  KEEP_SETTINGS,
  MAY_NOT_OUTLIVE,
  savedCaveat,
  WITHHELD_SINCE,
} from "./computer/settings/held";
import {
  everyStepRefusal,
  NOT_SAVED,
  refusedOverChange,
  STOP_UNFINISHED,
} from "./computer/settings/refusals";

/** The steps by the names their pages carry. Their order is the setup page's. */
export const stepNames = {
  signin: "Sign in",
  folders: "Workspaces",
  connection: "Connect this Mac",
  attachment: "Add to ChatGPT",
} as const;
export type SetupCheckpoint = keyof typeof stepNames;

export type SetupResultState =
  "success" | "stale" | "unknown" | "pending" | "refused" | "missing";
export type SetupAction = Readonly<{
  kind: "refresh" | "guide" | "chatgpt" | "keep";
  label: string;
  destination?: "setup-guide" | "tunnels";
}>;
export type SetupCheckResult = Readonly<{
  state: SetupResultState;
  allowed: boolean;
  cause: string;
  /** What Go says of an earlier connection's client that holds the step. */
  waited: string | null;
  action: SetupAction | null;
  actionError: Readonly<{ cause: string; action: SetupAction }> | null;
  // This window's own attempts behind what is shown: the unconfirmed ones
  // that hold the step, else the refusals it states.
  failures: readonly string[];
}>;
/** How an entity answers for its step: only confirmed success for current inputs can advance. */
export type StepCheck = (
  snapshot: WindowSnapshot,
  inputsChanged?: boolean,
  local?: readonly Intent[],
) => SetupCheckResult;

export function savedSettings(snapshot: WindowSnapshot) {
  return snapshot.configuration?.status === "ready"
    ? snapshot.configuration.settings
    : null;
}

/**
 * The step that owns what nobody confirmed. One unconfirmed action holds every
 * step, and only its own step can say or end it.
 */
export function unknownOwner(
  snapshot: WindowSnapshot,
  local: readonly Intent[] = [],
): Exclude<SetupCheckpoint, "attachment"> | null {
  const settings = savedSettings(snapshot);
  const unconfirmed = (action: RegExp) =>
    [...Object.values(snapshot.intents), ...local].some(
      (intent) =>
        action.test(intent.id) &&
        outcomeUnconfirmed(intent) &&
        !intent.savedValueRead &&
        !attemptOutgrown(intent, snapshot, local) &&
        !deliveredUnknownEdit(intent, snapshot),
    );
  if (
    (settings && connectorRuntimeUncertain(settings)) ||
    unconfirmed(
      /^settings:connector\.(?:save-and-connect|configure|start|stop|repair|check-health|discover-client):/u,
    )
  )
    return "connection";
  if (
    settings?.computer.pendingEdit ||
    (settings?.setup.computer.outcomeUnknown &&
      !onlyFileMark(snapshot, local)) ||
    unconfirmed(/^(?:settings:computer\.|observe:)/u)
  )
    return "folders";
  return settings?.setup.chatgpt.outcomeUnknown ||
    unconfirmed(/^settings:chatgpt\.(?:verify|open-sign-in):/u)
    ? "signin"
    : null;
}
const unconfirmedElsewhere = {
  signin: "A sign-in action",
  folders: "A workspace change",
  connection: "A connection action",
};

/** What an entity knows of its step before anything is said of it. */
export type StepRules = Readonly<{
  step: SetupCheckpoint;
  /** Its commands; one that ends in a dot stands for all that begin so. */
  commands: readonly string[];
  /** Those of them whose success is the step's check. */
  confirming: readonly string[];
  /** Whose uncertain results hold it. */
  fence: "chat" | "computer" | "attachment";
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
  const all = [...Object.values(snapshot.intents), ...local];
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
  const confirmed =
    live &&
    setupCompletionChecks(settings, {
      buildId: snapshot.buildId ?? "",
      current:
        snapshot.status === "current" &&
        snapshot.runtime === "ready" &&
        snapshot.update.phase !== "applying",
      signInObservation: snapshot.signInObservation ?? null,
      signInCheck: snapshot.setupSignInCheck ?? null,
    })[step];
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
  const latestConfirmation = latest(
    applied.filter((intent) => named(intent, confirming)),
  );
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
    refusals.find((intent) => !confirmed || named(intent, confirming));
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

/** The words of an entity for its step. */
export type StepWords = Readonly<{
  /** What the step is called in a sentence. */
  label: string;
  success: string;
  stale: string;
  /** Said of an unfinished step before anything general. */
  unfinished?: string | null;
  /** Said where its page could not be read. */
  unread?: string;
  /** Said while something of its own is read. */
  reading?: string | null;
  /** Its own sentence for the refusal that speaks, before the general ones. */
  refused?: string | null;
  /** The same, where no code of the refusal has a sentence. */
  unnamed?: string | null;
  /** Said of a refusal that nothing else tells. */
  failed: string;
  /** Where a refusal leads, if not to the guide. */
  leads?: SetupAction | null;
  /** What the link to the guide says of the refusal. */
  guide?: string | null;
  /** How the owner ends a connection of which nothing is known. */
  disconnect?: string;
  /** Said where a key entered now settles what is unknown. */
  keyAgain?: string;
  /** The refused key which that sentence tells. */
  keyRefused?: Intent | null;
}>;

/** The step's result, told in its entity's words and in what every step says. */
export function tellStep(seen: StepSeen, words: StepWords): SetupCheckResult {
  const {
    snapshot,
    local,
    all,
    rules,
    order,
    intents,
    confirmed,
    refusals,
    blocking,
    refusal,
    state,
  } = seen;
  const { step } = rules;
  const { label } = words;
  const unsaved = changeHeld(snapshot);
  // Before other refusals of this step and over a result that is still unknown.
  const always =
    refusals
      .map((intent) =>
        refusedOverChange(intent)
          ? ((unsaved ? heldSaid(snapshot) : null) ?? HELD_CHANGE)
          : everyStepRefusal(intent),
      )
      .find(Boolean) ?? null;
  // A Stop that was not confirmed is answered by a Stop, a start or a connect
  // applied after it.
  const ended = Math.max(
    0,
    ...all
      .filter(
        (intent) =>
          intent.state === "applied" &&
          /^settings:connector\.(?:stop|start|save-and-connect):/u.test(
            intent.id,
          ),
      )
      .map(order),
  );
  const caveated = intents.filter(
    (intent) =>
      savedCaveat(intent) &&
      !(
        intent.code === "CONNECTOR_STOP_UNCONFIRMED" && ended > order(intent)
      ) &&
      !(
        intent.code === MAY_NOT_OUTLIVE &&
        (order(intent) < seen.keptAt || (intent.savedValueRead && !unsaved))
      ),
  );
  const newest = caveated.reduce<Intent | undefined>(
    (held, intent) => (held && order(held) >= order(intent) ? held : intent),
    undefined,
  );
  // A refusal after the newest of them says the cause. What Go still holds is
  // said until its core ends.
  const caveatNow =
    newest && refusals.some((intent) => order(intent) > order(newest))
      ? null
      : savedCaveat(newest);
  // The answer to the change that is withheld says it better.
  const saidByAnswer =
    unsaved &&
    (refusals.some((intent) => WITHHELD_SINCE.has(intent.code ?? "")) ||
      (caveatNow !== null && newest?.code === MAY_NOT_OUTLIVE));
  const caveat = (saidByAnswer ? null : heldSaid(snapshot)) ?? caveatNow;
  const badKey = keyRejected(refusal);
  const refusalCause =
    always ??
    words.refused ??
    NOT_SAVED[refusal?.code ?? ""] ??
    folderLimitRefusal(refusal?.code) ??
    helperRefusal(refusal) ??
    words.unnamed ??
    badKey ??
    startLimitRefusal(refusal) ??
    connectorRefusal(refusal?.code) ??
    (refusal?.code === "SETTINGS_UNAVAILABLE" && confirmed
      ? SETTINGS_UNUSABLE
      : null) ??
    (confirmed && !blocking
      ? "The action could not be completed. Check the setup guide before trying again."
      : words.failed);
  const refusalAction: SetupAction = unsaved
    ? { kind: "keep", label: KEEP_SETTINGS }
    : (words.leads ??
      // Signing in happens on the ChatGPT page: a guide is not the step.
      (refusal?.code === "CHATGPT_SIGN_IN_REQUIRED"
        ? { kind: "chatgpt", label: "Open ChatGPT" }
        : {
            kind: "guide",
            label: badKey
              ? "Create a new key in OpenAI Tunnels"
              : (words.guide ?? "Read the setup guide"),
            destination: badKey ? "tunnels" : "setup-guide",
          }));
  // The fence of a key change that did not finish is no result to look up: a key
  // the owner enters settles it, unless something else is unknown beside it.
  const keyLeft =
    state === "unknown" &&
    recoverableKeyFence(snapshot) !== null &&
    commandAllowed(snapshot, "connector.save-and-connect", undefined, local) &&
    // Sign-in has results of its own, which that command does not ask about.
    (rules.fence !== "chat" ||
      !dependencyFences(snapshot, "chat", local, false, true).unknown);
  const owner = state === "unknown" ? unknownOwner(snapshot, local) : null;
  const unknownCause = all.some(unconfirmedStop)
    ? STOP_UNCONFIRMED
    : savedSettings(snapshot)?.connectors.secureMcp.runtime?.state ===
        "outcome_unknown"
      ? `Farol cannot tell whether the last connection is still running. ${words.disconnect ?? "Open Connect this Mac and choose Disconnect."}`
      : owner && owner !== step
        ? `${unconfirmedElsewhere[owner]} could not be confirmed. Open ${stepNames[owner]} and refresh its status; do not repeat it.`
        : `${label} result could not be confirmed. Refresh its saved result; do not repeat the action.`;
  const said = () => {
    if (seen.marked)
      return seen.checking
        ? "Farol is checking folder access."
        : "Workspace access has not passed its check.";
    switch (state) {
      case "success":
        return words.success;
      case "unknown":
        return keyLeft
          ? (words.keyAgain ??
              "The last key change did not finish. Enter the key again in the Connection step.")
          : unknownCause;
      case "pending":
        return seen.restoring
          ? "Farol is connecting again."
          : (words.reading ??
              `${label} check is still in progress. Wait for its result.`);
      case "refused":
        return refusalCause;
    }
    return (
      words.unfinished ??
      (seen.idle
        ? "Not connected. Choose Connect."
        : state === "stale"
          ? words.stale
          : rules.unread && words.unread
            ? words.unread
            : `${label} has no current confirmed check. Complete this step before continuing.`)
    );
  };
  // Any step past sign-in waits on a Stop or a start over that client, whichever
  // step asked for it. Once it closed, only the connection step still says so,
  // of its own results, until this Mac is connected again.
  const closed =
    snapshot.configuration?.status === "ready" &&
    snapshot.configuration.earlierClient === "closed";
  const waited =
    always ||
    rules.fence === "chat" ||
    seen.marked ||
    state === "success" ||
    state === "pending" ||
    state === "refused" ||
    (closed && (step !== "connection" || confirmed))
      ? null
      : earlierClientSaid(closed ? intents : all, snapshot);
  // A refusal said on every step is told over an unknown result too.
  const behind =
    state === "unknown"
      ? // The key step states its refusal beside what is unconfirmed.
        [
          ...seen.holding,
          ...seen.unconfirmed,
          ...refusals.filter(everyStepRefusal),
          ...(keyLeft && words.keyRefused ? [words.keyRefused] : []),
        ]
      : state === "refused" || (state === "success" && refusals.length > 0)
        ? [...refusals, ...(blocking ? [blocking] : [])]
        : [];
  return {
    state,
    allowed: state === "success",
    failures: [...behind, ...(state === "success" ? caveated : [])].map(
      (intent) => `${intent.id}#${order(intent)}`,
    ),
    cause:
      state === "success" ? said() : (always ?? caveat ?? waited ?? said()),
    waited,
    actionError:
      state === "success" && (caveat || refusals.length > 0)
        ? { cause: caveat ?? refusalCause, action: refusalAction }
        : null,
    action:
      state === "success" || (keyLeft && !unsaved)
        ? null
        : unsaved && state !== "pending"
          ? refusalAction
          : state === "unknown" || state === "pending"
            ? { kind: "refresh", label: "Refresh status" }
            : rules.unread
              ? { kind: "refresh", label: "Check again" }
              : state === "refused"
                ? refusalAction
                : {
                    kind: "guide",
                    label: "Read the setup guide",
                    destination: "setup-guide",
                  },
  };
}
