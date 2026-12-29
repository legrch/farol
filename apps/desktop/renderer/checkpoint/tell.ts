// How the result of a step is told: in its entity's words, and in what every
// step says.
import { folderLimitRefusal } from "../computer/folder/limit";
import {
  connectorRefusal,
  helperRefusal,
  keyRejected,
  startLimitRefusal,
} from "../computer/connection/refusals";
import {
  SETTINGS_UNUSABLE,
  everyStepRefusal,
  NOT_SAVED,
  refusedOverChange,
} from "../computer/settings/refusals";
import { commandAllowed } from "../command/admission/allowed";
import { dependencyFences } from "../command/admission/fences";
import { earlierClientSaid } from "../computer/connection/earlier";
import { recoverableKeyFence } from "../computer/connection/recovery";
import { STOP_UNCONFIRMED, unconfirmedStop } from "../command/feedback/stop";
import type { Intent } from "../contract/intent";
import {
  changeHeld,
  HELD_CHANGE,
  heldSaid,
  KEEP_SETTINGS,
  MAY_NOT_OUTLIVE,
  savedCaveat,
  WITHHELD_SINCE,
} from "../computer/settings/held";
import {
  savedSettings,
  stepNames,
  type SetupAction,
  type SetupCheckResult,
} from "./model";
import type { StepSeen } from "./read";
import { unconfirmedElsewhere, unknownOwner } from "./unknown";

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
