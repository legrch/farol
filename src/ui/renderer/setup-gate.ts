import { folderLimitRefusal } from "../access";
import { connectorRuntimeUncertain } from "../../pkg/product-settings/uncertainty";
import { setupCompletionChecks } from "../setup-completion";
import {
  chatGptPreSubmitRemedy,
  connectorRefusal,
  SIGN_IN_PAGE_NOT_READY,
} from "../remedy";
import {
  unresolvedWorkspaceRootChange,
  workspaceCheckRefusalReason,
  workspaceRootChangeRemedy,
} from "../root";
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
  STOP_INTENT,
  STOP_UNCONFIRMED,
  unconfirmedStop,
} from "./command-eligibility";
import type { Intent, WindowSnapshot } from "./contract";
import { signInPresentation } from "./sign-in-presentation";
import { setupSections, type SetupCheckpoint } from "./setup-checklist";

export type SetupResultState =
  "success" | "stale" | "unknown" | "pending" | "refused" | "missing";
type SetupAction = Readonly<{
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
const labels: Record<SetupCheckpoint, string> = {
  signin: "Sign-in",
  folders: "Workspace access",
  connection: "Connection",
  attachment: "ChatGPT app",
};
const commands: Record<SetupCheckpoint, readonly string[]> = {
  signin: ["chatgpt.verify", "chatgpt.open-sign-in"],
  folders: ["computer.", "connector.stop"],
  connection: [
    "connector.discover-client",
    "connector.save-and-connect",
    "connector.start",
    "connector.stop",
    "connector.repair",
    "connector.check-health",
  ],
  attachment: [
    "connector.select-chatgpt-app",
    "connector.verify-app",
    "connector.verify-separate-app",
    "connector.check-attachment",
  ],
};

const confirmingCommands: Record<SetupCheckpoint, readonly string[]> = {
  signin: ["chatgpt.verify"],
  folders: ["computer.verify-workspace"],
  connection: ["connector.check-health"],
  attachment: [
    "connector.verify-app",
    "connector.verify-separate-app",
    "connector.check-attachment",
  ],
};

// The actions whose goal a passing step proves. A change the owner asked for
// is not one: the step also passes when the change did not happen.
const provenBySetup = {
  folders: ["computer.check-folder", "computer.verify-workspace"],
  connection: [
    "connector.discover-client",
    "connector.start",
    "connector.repair",
    "connector.check-health",
  ],
  attachment: [
    "connector.verify-app",
    "connector.verify-separate-app",
    "connector.check-attachment",
  ],
} as const;

/** Whether a passing setup step proves what this action was for. */
export function setupProves(
  intent: Intent,
  snapshot: WindowSnapshot,
  local: readonly Intent[] = [],
): boolean {
  return (["folders", "connection", "attachment"] as const).some(
    (step) =>
      provenBySetup[step].some((command) =>
        intent.id.startsWith(`settings:${command}:`),
      ) && setupStepCheck(snapshot, step, false, local).state === "success",
  );
}

export function connectorVerificationInFlight(
  snapshot: WindowSnapshot,
  local: readonly Intent[] = [],
): boolean {
  return (
    snapshot.activity.some(
      (entry) =>
        entry.kind === "connector.verify-app" &&
        entry.outcome === "pending" &&
        entry.inFlight === true,
    ) ||
    [...Object.values(snapshot.intents), ...local].some(
      (intent) =>
        /^settings:connector\.(?:verify-app|verify-separate-app):(?:[a-f0-9]{64})?$/u.test(
          intent.id,
        ) &&
        intent.state === "pending" &&
        intent.inFlight === true,
    )
  );
}

// The last key entered, where it was refused: the fence it left standing asks
// for a key again and would otherwise never say so.
function refusedKey(intents: readonly Intent[], snapshot: WindowSnapshot) {
  const order = (intent: Intent) => snapshot.setupCheckOrder?.[intent.id] ?? 0;
  const last = intents
    .filter(({ id }) => id.startsWith("settings:connector.save-and-connect:"))
    .reduce<Intent | undefined>(
      (latest, intent) =>
        latest && order(latest) > order(intent) ? latest : intent,
      undefined,
    );
  return last?.state === "refused" && !last.cancelled ? last : null;
}
function keyRefusal(last: Intent | null) {
  if (!last) return "";
  return last.code === "CONNECTOR_CREDENTIAL_STORE_FAILED"
    ? `${connectorRefusal(last.code)} `
    : last.code === "CONNECTOR_ALREADY_RUNNING" &&
        last.connectorSetup?.credentials === "refused"
      ? "An earlier connection is still running on this Mac. Wait for it to close, or restart your Mac. "
      : "Farol did not take the last key. ";
}

/**
 * The step that owns what nobody confirmed. One unconfirmed action holds every
 * step, and only its own step can say or end it.
 */
export function unknownOwner(
  snapshot: WindowSnapshot,
  local: readonly Intent[] = [],
): Exclude<SetupCheckpoint, "attachment"> | null {
  const settings =
    snapshot.configuration?.status === "ready"
      ? snapshot.configuration.settings
      : null;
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

// When the start limit opens again, by the clock the owner reads. A minute is
// rounded up: the time named is one at which a start works.
function reconnectFrom(retryAtMillis: string | undefined): string {
  if (retryAtMillis === undefined)
    return "Wait up to ten minutes, then connect again.";
  const at = new Date(Math.ceil(Number(retryAtMillis) / 60_000) * 60_000);
  return `Connect again at ${at.toLocaleTimeString(undefined, { hour: "2-digit", minute: "2-digit" })} or later.`;
}
// Go gave up starting the lost connection again: Connect is the way on.
const KEEPS_STOPPING =
  "The connection keeps stopping. Farol tried three times in ten minutes; choose Connect to try again.";

// What Go still refuses a change of the folders for, and what ends it.
const folderChange =
  /^settings:computer\.(?:choose-workspace|add-workspace|remove-workspace|update-access|update-commands|update-file-policy|keep-settings):/u;
const connectionChange =
  /^settings:connector\.(?:save-and-connect|start|repair|stop):/u;
const STOP_UNFINISHED = "AUTHORITY_STOP_UNFINISHED";
/** A refused write, by what had already happened when it was refused. */
export const NOT_SAVED: Readonly<Record<string, string>> = {
  SETTINGS_NOT_SAVED:
    "Not saved: Farol could not write its settings, and the saved ones are as they were. Try again.",
  SETTINGS_NOT_SAVED_CONNECTION_STOPPED:
    "Not saved: Farol stopped the connection for this change, but could not write its settings. Try again, then connect again.",
  SETTINGS_NOT_SAVED_KEY_SAVED:
    "Your connection details are saved, but Farol could not record the connection in its settings. Press Connect again.",
  SETTINGS_NOT_SAVED_FOLDER_SAVED:
    "The folder is saved, its check is not. Check it again.",
};
const refusals: Record<string, string> = {
  ...NOT_SAVED,
  CODEX_HOST_TASK_IN_PROGRESS:
    "Not changed: an agent task is working with your folders. Try again when it has ended.",
  AUTHORITY_CHANGE_IN_PROGRESS:
    "Not changed: another change in Farol is not finished. Try again later; if this stays, export a diagnostic for support.",
  AUTHORITY_STOP_UNFINISHED:
    "Not changed: an earlier change did not finish. Quit Farol, open it again and make the change. If this stays, export a diagnostic for support.",
};
// The sentences a page must show whatever step is open: each alone says what to
// do, so it comes before older and general refusals. One with an id is said of
// that command only; the id of a key change goes on with its operation.
const SAID_ON_EVERY_STEP: readonly {
  code: string;
  id?: string;
  said: string;
}[] = [
  {
    code: "AUTHORITY_STOP_UNFINISHED",
    id: STOP_INTENT,
    said: "Not disconnected: an earlier change did not finish. Quit Farol and open it again. If this stays, export a diagnostic for support.",
  },
  {
    code: "AUTHORITY_STOP_UNFINISHED",
    id: "settings:connector.save-and-connect:",
    said: "Not connected: an earlier change did not finish. Quit Farol, open it again and enter the key again. If this stays, export a diagnostic for support.",
  },
  ...["settings:connector.start:", "settings:connector.repair:"].map((id) => ({
    code: "AUTHORITY_STOP_UNFINISHED",
    id,
    said: "Not connected: an earlier change did not finish. Quit Farol, open it again and connect again. If this stays, export a diagnostic for support.",
  })),
  // A confirmed step says too that a narrowing or removal was not saved: the owner
  // has to make it again. Access is withheld for it only where the state says so.
  {
    code: "SETTINGS_CHANGE_NOT_SAVED",
    said: "This change was not saved. Make it again.",
  },
  {
    code: "SETTINGS_NOT_SAVED_CONNECTION_STOPPED",
    said: NOT_SAVED.SETTINGS_NOT_SAVED_CONNECTION_STOPPED!,
  },
  {
    code: "SETTINGS_NOT_SAVED_HELD_UNTIL_RESTART",
    said: "This change was not saved. Farol stopped serving your files now, but a restart of Farol would give back the access you took away. Make the change again.",
  },
];
const MAY_NOT_OUTLIVE = "SETTINGS_UNCONFIRMED_HELD_UNTIL_RESTART";
// What a change that was saved, or may have been, still has to say: something of
// it was not confirmed or not recorded. Told as the rows above are, over anything
// else the step says.
const SAID_AFTER_SAVING: Readonly<Record<string, string>> = {
  CONNECTOR_STOP_UNCONFIRMED:
    "Saved. Farol could not confirm that the connection stopped. Quit Farol and open it again.",
  SETTINGS_SAVED_ACCESS_HELD:
    "Saved. Farol stopped serving the earlier access but could not record that. Quit Farol and open it again. If this stays, export a diagnostic for support.",
  SETTINGS_SAVED_ACCESS_UNPROVEN:
    "Saved, but Farol cannot confirm that the earlier access has ended. Quit Farol and open it again.",
  [MAY_NOT_OUTLIVE]:
    "Farol could not confirm that this change was saved. It stopped serving your files now, but a restart of Farol may give back the access you took away. Make the change again. If Farol refuses it, quit Farol, open it again and make the change at once.",
};
export function savedCaveat(result: Intent | null | undefined): string | null {
  // Unproven access and an unproven save are no success; the others are told of
  // one.
  const state =
    result?.code === "SETTINGS_SAVED_ACCESS_UNPROVEN" ||
    result?.code === MAY_NOT_OUTLIVE
      ? "unknown"
      : "applied";
  if (result?.state !== state) return null;
  return SAID_AFTER_SAVING[result.code ?? ""] ?? null;
}
const CHANGE_NOT_SAVED = "SETTINGS_CHANGE_NOT_SAVED";
// What the answers to a change of access say that Go withholds since, each until
// the owner keeps what is saved.
const WITHHELD_SINCE: ReadonlySet<string> = new Set([
  CHANGE_NOT_SAVED,
  "SETTINGS_NOT_SAVED_HELD_UNTIL_RESTART",
  MAY_NOT_OUTLIVE,
]);
// A change that was refused, and one that a lost core never answered: whether the
// second was saved is not known. What stays allowed is named where Farol knows.
const heldChange = (stays: string) =>
  `Farol stopped serving your files: your last change of access may not have been saved. ${stays} Make the change again, or use these settings as they are.`;
const HELD_CHANGE = heldChange("Look at the folders and their access.");
export const KEEP_SETTINGS = "Use these settings";
/** Go serves nothing until the owner makes his change again or keeps what is saved. */
export function changeHeld(snapshot: WindowSnapshot): boolean {
  return (
    snapshot.configuration?.status === "ready" &&
    snapshot.configuration.accessHeld === CHANGE_NOT_SAVED
  );
}
// The connection refused over such a change, which is not a change itself.
const refusedOverChange = (result: Intent): boolean =>
  result.code === CHANGE_NOT_SAVED &&
  result.id.startsWith("settings:connector.");
// Go holds access that it took away and could not record until it ends, so the
// sentence stays with the snapshot, whatever the last press answered. So does
// the one about a change that was not saved, until the owner's next change.
export function heldSaid(snapshot: WindowSnapshot): string | null {
  const configuration = snapshot.configuration;
  const held =
    configuration?.status === "ready" ? configuration.accessHeld : undefined;
  if (!held) return null;
  if (held !== CHANGE_NOT_SAVED) return SAID_AFTER_SAVING[held]!;
  const stays =
    configuration?.status === "ready" ? configuration.accessStays : undefined;
  if (!stays) return HELD_CHANGE;
  return heldChange(
    stays.allowed === "folder"
      ? `The folder ${stays.folder} is still allowed.`
      : `Writing in the folder ${stays.folder} is still allowed.`,
  );
}
export function everyStepRefusal(
  result: Intent | null | undefined,
): string | null {
  if (result?.state !== "refused") return null;
  if (refusedOverChange(result)) return HELD_CHANGE;
  return (
    SAID_ON_EVERY_STEP.find(
      (row) => row.code === result.code && result.id.startsWith(row.id ?? ""),
    )?.said ?? null
  );
}
/** A connection refused beside another change: it changes nothing itself. */
export function connectRefusal(
  result: Intent | null | undefined,
): string | null {
  return result?.state === "refused" &&
    result.code === "AUTHORITY_CHANGE_IN_PROGRESS" &&
    /^settings:connector\.(?:start|repair|save-and-connect):/u.test(result.id)
    ? "Not connected: another change in Farol is not finished. Try again later; if this stays, export a diagnostic for support."
    : null;
}
// Why a change of the folders or of the connection was not made, where the
// window knows. A command of the connection changes nothing and has its own words.
export function folderRefusal(
  result: Intent | null | undefined,
): string | null {
  if (result?.state !== "refused") return null;
  // The unfinished Stop holds every change of the authority, not of folders only.
  const told =
    folderChange.test(result.id) ||
    connectionChange.test(result.id) ||
    (result.code === STOP_UNFINISHED &&
      /^settings:(?:computer|host)\./u.test(result.id));
  if (!told || !result.code || !refusals[result.code]) return null;
  return (
    (connectionChange.test(result.id) ? everyStepRefusal(result) : null) ??
    connectRefusal(result) ??
    refusals[result.code]!
  );
}
/** The sole Setup gate: only confirmed success for current inputs can advance. */
export function setupStepCheck(
  snapshot: WindowSnapshot,
  step: SetupCheckpoint,
  inputsChanged = false,
  local: readonly Intent[] = [],
): SetupCheckResult {
  const settings =
    snapshot.configuration?.status === "ready"
      ? snapshot.configuration.settings
      : null;
  // A saved file mark alone is Farol's own to settle, not a result the owner
  // has to confirm; an unconfirmed stop behind it is.
  const marked =
    step !== "signin" &&
    onlyFileMark(snapshot, local) &&
    folderCheck(snapshot) !== "stop-unconfirmed";
  const checking = marked && folderCheck(snapshot) === "checking";
  const holding: Intent[] = [];
  const fence = dependencyFences(
    snapshot,
    step === "signin"
      ? "chat"
      : step === "attachment"
        ? "attachment"
        : "computer",
    local,
    false,
    false,
    false,
    marked,
    (intent) => holding.push(intent),
  );
  const intents = [...Object.values(snapshot.intents), ...local].filter(
    (intent) =>
      commands[step].some((command) =>
        intent.id.startsWith(
          `settings:${command}${command.endsWith(".") ? "" : ":"}`,
        ),
      ),
  );
  const observation = snapshot.signInObservation;
  const check = snapshot.setupSignInCheck;
  const saved = settings?.setup.chatgpt;
  // A page Farol sees signed out. Anything less sure says nothing.
  const signedOut =
    step === "signin" && signInPresentation(snapshot).label === "Signed out";
  // Sign-in is a first-run setup step. Once setup is finished, a missing or
  // stale check is not a connection problem and must not be renewed.
  if (
    step === "signin" &&
    settings?.setup.journey.dismissed === true &&
    !signedOut
  )
    return {
      state: "success",
      allowed: true,
      cause: "Signed in during setup.",
      waited: null,
      action: null,
      actionError: null,
      failures: [],
    };
  const connector = settings?.connectors.secureMcp;
  // The steps about the connection are confirmed only while this core observes
  // the runtime running; a saved one that does not run is restored, or is not
  // connected.
  const live =
    (step !== "connection" && step !== "attachment") ||
    snapshot.connectionRuntime === "running";
  const held = connector?.runtime != null;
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
      signInObservation: observation ?? null,
      signInCheck: check ?? null,
    })[step];
  const hasCheck =
    step === "signin"
      ? Boolean(check || saved?.verified)
      : step === "folders"
        ? Boolean(
            settings?.setup.computer.verified ||
            settings?.computer.workspaces.some((w) => w.accessCheck),
          )
        : step === "connection"
          ? connector?.runtime != null
          : connector?.attachment != null;
  const current =
    snapshot.status === "current" &&
    snapshot.runtime === "ready" &&
    Boolean(snapshot.buildId) &&
    settings !== null;
  // Unknown is sticky even through observation loss or edits. A new input never
  // licenses repeating an operation whose original outcome remains unknown.
  const unconfirmed = intents.filter(
    (i) =>
      i.state === "unknown" &&
      // A read of the saved settings answered it; see answeredByRead.
      !i.savedValueRead &&
      !attemptOutgrown(i, snapshot, local) &&
      !deliveredUnknownEdit(i, snapshot) &&
      !(
        step === "attachment" &&
        confirmed &&
        [
          "settings:connector.verify-app:",
          "settings:connector.verify-separate-app:",
        ].includes(i.id) &&
        i.code === "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN"
      ),
  );
  const unknown = fence.unknown || unconfirmed.length > 0;
  const browserCheckRunning =
    step === "signin" &&
    observation?.state === "unknown" &&
    connectorVerificationInFlight(snapshot, local);
  const pending =
    checking ||
    restoring ||
    fence.pending ||
    (step === "signin" && observation?.pending === true) ||
    browserCheckRunning;
  const latestConfirmation = Math.max(
    0,
    ...intents
      .filter(
        (intent) =>
          intent.state === "applied" &&
          confirmingCommands[step].some((command) =>
            intent.id.startsWith(`settings:${command}:`),
          ),
      )
      .map((intent) => snapshot.setupCheckOrder?.[intent.id] ?? 0),
  );
  // The owner's word that the saved settings stand ends what was said of a
  // change that was not saved, and any change he made what the connection was
  // refused for.
  const lastApplied = (ids: RegExp) =>
    Math.max(
      0,
      ...[...Object.values(snapshot.intents), ...local]
        .filter((intent) => intent.state === "applied" && ids.test(intent.id))
        .map((intent) => snapshot.setupCheckOrder?.[intent.id] ?? 0),
    );
  const keptAt = lastApplied(/^settings:computer\.keep-settings:/u);
  const changedAt = lastApplied(folderChange);
  const unsaved = changeHeld(snapshot);
  const order = (intent: Intent) => snapshot.setupCheckOrder?.[intent.id] ?? 0;
  // Go took a later command of the connection, so the change that had not
  // finished before it refuses nothing any more. A refusal that Go gives before
  // it reads the unfinished Stop says nothing of it.
  const finishedAt = Math.max(
    0,
    ...[...Object.values(snapshot.intents), ...local]
      .filter(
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
      )
      .map(order),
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
        (snapshot.setupCheckOrder?.[intent.id] ?? 0) <
          (refusedOverChange(intent) ? changedAt : keptAt)
      ) &&
      // Missing order cannot establish that a refusal predates this check.
      (!snapshot.setupCheckOrder?.[intent.id] ||
        snapshot.setupCheckOrder[intent.id]! >= latestConfirmation),
  );
  // The newest answer speaks. Where no order tells them apart, the one held
  // first does.
  const refusals = answered.sort((one, other) => order(other) - order(one));
  // A known refusal cannot change the inputs of a confirmed check. Only a
  // refused confirming check withdraws that success; uncertain effects stay fenced.
  const rootRefusal =
    step === "folders" && settings
      ? unresolvedWorkspaceRootChange(
          intents,
          snapshot.setupCheckOrder,
          settings.computer.workspaces.map(
            (workspace) => workspace.workspaceId,
          ),
        )
      : undefined;
  const blockingRefusal =
    rootRefusal ??
    refusals.find(
      (intent) =>
        !confirmed ||
        confirmingCommands[step].some((command) =>
          intent.id.startsWith(`settings:${command}:`),
        ),
    );
  const refusal = blockingRefusal ?? refusals[0];
  // The saved runtime says only that the helper got ready here; what the server
  // answers it since is in the observed transport.
  const turnedAway =
    step === "connection" &&
    confirmed &&
    !inputsChanged &&
    snapshot.connectionStatus?.state === "action_required";
  const refused = Boolean(blockingRefusal) || turnedAway;
  const state: SetupResultState = unknown
    ? "unknown"
    : pending
      ? "pending"
      : refused
        ? "refused"
        : !current || marked || signedOut
          ? "missing"
          : inputsChanged
            ? "stale"
            : step === "signin" && observation?.state === "unknown"
              ? "missing"
              : confirmed
                ? "success"
                : hasCheck
                  ? "stale"
                  : "missing";
  const label = labels[step];
  const keyRejected = /(?:KEY_REJECTED|AUTHENTICATION_FAILED)/u.test(
    refusal?.code ?? "",
  );
  // Where the connection helper itself ended the step.
  const helperCause = {
    CONNECTOR_CONFIGURE_FAILED:
      "The connection helper could not write its settings. Try Connect again; if it keeps failing, reinstall Farol.",
    CONNECTOR_DOCTOR_FAILED:
      "The connection helper’s own check failed. Confirm the tunnel ID and the key, then connect again.",
    CONNECTOR_RUNTIME_UNREACHABLE:
      "The connection helper stopped or did not become ready. Try Connect again; if it keeps failing, restart Farol.",
  }[refusal?.code ?? ""];
  const helperMissing =
    step === "connection" &&
    refusal?.id.startsWith("settings:connector.discover-client:") &&
    !connector?.tunnelClient;
  const preSubmitRemedy =
    step === "attachment"
      ? chatGptPreSubmitRemedy(refusal?.code ?? null)
      : null;
  const rootRemedy =
    step === "folders" ? workspaceRootChangeRemedy(refusal?.code) : null;
  const pageNotReady =
    step === "signin" && refusal?.code === "CHATGPT_ROUTE_UNAVAILABLE";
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
    ...[...Object.values(snapshot.intents), ...local]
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
        (order(intent) < keptAt || (intent.savedValueRead && !unsaved))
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
  const refusalCause =
    always ??
    (pageNotReady ? SIGN_IN_PAGE_NOT_READY : null) ??
    folderRefusal(refusal) ??
    NOT_SAVED[refusal?.code ?? ""] ??
    rootRemedy ??
    folderLimitRefusal(refusal?.code) ??
    preSubmitRemedy ??
    helperCause ??
    (helperMissing
      ? "Farol could not verify its bundled connection helper. Reinstall Farol from a trusted release."
      : keyRejected
        ? "OpenAI did not accept this key. It may be revoked or belong to another tunnel."
        : refusal?.code === "CONNECTOR_START_LIMIT"
          ? `Farol has started the connection too many times in ten minutes, so it did not try again. ${reconnectFrom(refusal.retryAtMillis)}`
          : (connectorRefusal(refusal?.code) ??
            (step === "folders"
              ? workspaceCheckRefusalReason(refusal?.code)
              : null) ??
            (refusal?.code === "SETTINGS_UNAVAILABLE" && confirmed
              ? "Farol could not use its settings just now. Try again; if it keeps failing, quit and reopen Farol."
              : null) ??
            (confirmed && !blockingRefusal
              ? "The action could not be completed. Check the setup guide before trying again."
              : step === "folders"
                ? "Farol could not check this workspace. Make sure it still exists and this account can open it."
                : step === "attachment"
                  ? "The ChatGPT check did not finish. Run it again; if it keeps failing, quit and reopen Farol."
                  : step === "signin"
                    ? "Sign-in could not be checked. Try again; if it keeps failing, quit and reopen Farol."
                    : `${label} could not be checked. Review this step before continuing.`)));
  // Signing in happens on the ChatGPT page: a guide is not the step.
  const refusalAction: SetupAction = unsaved
    ? { kind: "keep", label: KEEP_SETTINGS }
    : turnedAway && !blockingRefusal
      ? { kind: "guide", label: "Open OpenAI Tunnels", destination: "tunnels" }
      : refusal?.code === "CHATGPT_SIGN_IN_REQUIRED" || pageNotReady
        ? { kind: "chatgpt", label: "Open ChatGPT" }
        : {
            kind: "guide",
            label: rootRemedy
              ? "Review workspace approval"
              : keyRejected
                ? "Create a new key in OpenAI Tunnels"
                : helperMissing
                  ? "Read the installation guide"
                  : "Read the setup guide",
            destination: keyRejected ? "tunnels" : "setup-guide",
          };
  const successCopy: Record<SetupCheckpoint, string> = {
    signin: "Your ChatGPT sign-in is confirmed. Continue to choose workspaces.",
    folders:
      "All listed workspaces passed their access checks. You can continue.",
    connection: "This Mac is connected. Continue to add your app in ChatGPT.",
    attachment:
      "ChatGPT reached this Mac and confirmed the approved workspace access.",
  };
  const staleCopy: Record<SetupCheckpoint, string> = {
    signin:
      "Sign-in needs a fresh check in this window. Choose Check sign-in to continue.",
    folders:
      "Workspace settings changed or their checks are no longer current. Review the access results below.",
    connection:
      "The connection details changed or need checking again. Connect using the current details.",
    attachment:
      "The selected app or connection changed. Check the current app before continuing.",
  };
  // The fence of a key change that did not finish is no result to look up: a key
  // the owner enters settles it, unless something else is unknown beside it.
  const keyLeft =
    state === "unknown" &&
    recoverableKeyFence(snapshot) !== null &&
    commandAllowed(snapshot, "connector.save-and-connect", undefined, local) &&
    // Sign-in has results of its own, which that command does not ask about.
    (step !== "signin" ||
      !dependencyFences(snapshot, "chat", local, false, false, true).unknown);
  const keyRefused = keyLeft ? refusedKey(intents, snapshot) : null;
  const owner = state === "unknown" ? unknownOwner(snapshot, local) : null;
  const ownerName = setupSections.find(([key]) => key === owner)?.[1];
  const unknownCause = [...Object.values(snapshot.intents), ...local].some(
    unconfirmedStop,
  )
    ? STOP_UNCONFIRMED
    : connector?.runtime?.state === "outcome_unknown"
      ? `Farol cannot tell whether the last connection is still running. ${step === "connection" ? "Choose Disconnect to end it, then connect again." : "Open Connect this Mac and choose Disconnect."}`
      : owner && owner !== step
        ? `${unconfirmedElsewhere[owner]} could not be confirmed. Open ${ownerName} and refresh its status; do not repeat it.`
        : `${label} result could not be confirmed. Refresh its saved result; do not repeat the action.`;
  const said = marked
    ? checking
      ? "Farol is checking folder access."
      : "Workspace access has not passed its check."
    : restoring && state === "pending"
      ? "Farol is connecting again."
      : idle && (state === "stale" || state === "missing")
        ? step === "connection" &&
          snapshot.configuration?.status === "ready" &&
          snapshot.configuration.keepsStopping
          ? KEEPS_STOPPING
          : "Not connected. Choose Connect."
        : state === "success"
          ? successCopy[step]
          : keyLeft
            ? step === "connection"
              ? `${keyRefusal(keyRefused)}Enter the key again to connect this Mac.`
              : "The last key change did not finish. Enter the key again in the Connection step."
            : state === "unknown"
              ? unknownCause
              : state === "pending"
                ? browserCheckRunning
                  ? "The connection test is using ChatGPT. Sign-in will be checked again automatically when it finishes."
                  : `${label} check is still in progress. Wait for its result.`
                : state === "refused"
                  ? turnedAway && !blockingRefusal
                    ? "OpenAI refuses this connection. Check that the tunnel still exists and that this key may use it."
                    : refusalCause
                  : signedOut
                    ? "ChatGPT is signed out. Choose Sign in, then return here."
                    : step === "connection" &&
                        snapshot.configuration?.status === "ready" &&
                        snapshot.configuration.keepsStopping
                      ? KEEPS_STOPPING
                      : state === "stale"
                        ? staleCopy[step]
                        : step === "signin" && observation?.state === "unknown"
                          ? "Farol could not read your ChatGPT sign-in status. Choose Check again to read the current session."
                          : `${label} has no current confirmed check. Complete this step before continuing.`;
  // Any step past sign-in waits on a Stop or a start over that client, whichever
  // step asked for it. Once it closed, only the connection step still says so,
  // of its own results, until this Mac is connected again.
  const closed =
    snapshot.configuration?.status === "ready" &&
    snapshot.configuration.earlierClient === "closed";
  const waited =
    always ||
    step === "signin" ||
    marked ||
    state === "success" ||
    state === "pending" ||
    state === "refused" ||
    (closed && (step !== "connection" || confirmed))
      ? null
      : earlierClientSaid(
          closed ? intents : [...Object.values(snapshot.intents), ...local],
          snapshot,
        );
  // A refusal said on every step is told over an unknown result too.
  const behind =
    state === "unknown"
      ? // The key step states its refusal beside what is unconfirmed.
        [
          ...holding,
          ...unconfirmed,
          ...refusals.filter(everyStepRefusal),
          ...(keyRefused && step === "connection" ? [keyRefused] : []),
        ]
      : state === "refused" || (state === "success" && refusals.length > 0)
        ? [...refusals, ...(blockingRefusal ? [blockingRefusal] : [])]
        : [];
  const cause =
    state === "success" ? said : (always ?? caveat ?? waited ?? said);
  return {
    state,
    allowed: state === "success",
    failures: [...behind, ...(state === "success" ? caveated : [])].map(
      (intent) => `${intent.id}#${snapshot.setupCheckOrder?.[intent.id] ?? 0}`,
    ),
    cause,
    waited,
    actionError:
      state === "success" && (caveat || refusals.length > 0)
        ? {
            cause: caveat ?? refusalCause,
            action: refusalAction,
          }
        : null,
    action:
      state === "success" || (keyLeft && !unsaved)
        ? null
        : unsaved && state !== "pending"
          ? refusalAction
          : state === "unknown" || state === "pending"
            ? { kind: "refresh", label: "Refresh status" }
            : step === "signin" && observation?.state === "unknown"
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
