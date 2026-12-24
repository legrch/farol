import { setupCompletionChecks } from "../setup-completion";
import {
  connectorRuntimeUncertain,
  credentialFenced,
  type CredentialRecovery,
} from "../../pkg/product-settings/uncertainty";
import { ProductConfigurationCommandSchema } from "../../pkg/product-settings/contract";
import type { ProductConfigurationCommand } from "../../pkg/product-settings/contract";
import type { Intent, WindowSnapshot } from "./contract";

type Kind = ProductConfigurationCommand["kind"];
type Dependency = "computer" | "chat" | "model" | "attachment" | "shared";
const kinds = new Set<string>(
  ProductConfigurationCommandSchema.options.map(
    (option) => option.shape.kind.value,
  ),
);
const modelCommands = new Set<Kind>([
  "model.status",
  "model.preview",
  "model.apply",
  "model.rollback",
  "model.rotate-token",
]);
const browserCommands = new Set<Kind>([
  "chatgpt.open-browser",
  "chatgpt.present-browser",
]);

/** An outcome nobody confirmed: lost, or a write that failed at an unknown point. */
export function outcomeUnconfirmed(intent: Intent | undefined): boolean {
  return (
    intent?.state === "unknown" || intent?.code === "SETTINGS_WRITE_FAILED"
  );
}

/**
 * A withdrawal of access that is neither known as saved nor marked for the next
 * start of Farol. Unlike other unknown outcomes it is to be made again.
 */
export function toMakeAgain(intent: Intent): boolean {
  return (
    intent.state === "unknown" &&
    intent.code === "SETTINGS_UNCONFIRMED_HELD_UNTIL_RESTART"
  );
}

/** A write of the general settings, which a read of the saved value answers. */
export const GENERAL_WRITE = "settings:general.update:";

// The commands whose whole effect the saved settings show. A key, a running
// connector and a test in ChatGPT are not in them, and the access checks have
// their own stricter readback.
const shownBySettings = new Set<Kind>([
  "computer.rename",
  "computer.add-workspace",
  "computer.remove-workspace",
  "computer.update-exclusions",
  "computer.update-access",
  "computer.update-git-history",
  "computer.update-commands",
  "computer.update-file-policy",
  "computer.keep-settings",
  "host.select-codex",
  "host.select-discovered-codex",
  "host.verify-codex",
  "host.remove-codex",
  "host.configure-codex-tasks",
  "host.clear-codex-tasks",
  "connector.select-chatgpt-app",
  "setup.progress",
]);

/**
 * A write nobody confirmed that a read of the saved settings answers: what it
 * left is what the read shows. Its own outcome stays as recorded.
 */
export function answeredByRead(intent: Intent): boolean {
  return !intent.savedValueRead && shownByRead(intent);
}

/** Whether what such a write left is in the saved settings at all. */
export function shownByRead(intent: Intent): boolean {
  if (intent.id === GENERAL_WRITE) return outcomeUnconfirmed(intent);
  const [scope, kind] = intent.id.split(":");
  return (
    scope === "settings" &&
    shownBySettings.has(kind as Kind) &&
    (intent.code === "SETTINGS_WRITE_FAILED" ||
      (intent.state === "unknown" &&
        intent.code === "CONFIGURATION_OUTCOME_UNKNOWN") ||
      toMakeAgain(intent))
  );
}

/** The window's own Stop. Only one under way holds another. */
export const STOP_INTENT = "settings:connector.stop:";
/** The Stop of this window's folder flow, which holds none of the owner's. */
export const FLOW_STOP_INTENT = `${STOP_INTENT}folders`;
/** Either Stop of this window. */
export function isStop(id: string | undefined): boolean {
  return id === STOP_INTENT || id === FLOW_STOP_INTENT;
}
export const STOP_UNCONFIRMED =
  "Farol could not confirm that the connection stopped. You may press Disconnect again on Connect this Mac.";
export function unconfirmedStop(intent: Intent | undefined): boolean {
  return isStop(intent?.id) && outcomeUnconfirmed(intent);
}
/** Whether a Stop of this window, the owner's or its folder flow's, is that. */
export function anyStopUnconfirmed(snapshot: WindowSnapshot): boolean {
  return [STOP_INTENT, FLOW_STOP_INTENT].some((id) =>
    unconfirmedStop(snapshot.intents[id]),
  );
}

/**
 * A support export changes no state of Farol, and a second one is harmless:
 * whatever became of it, its intention fences no other command, setup,
 * connection or update and is no unresolved action.
 */
export function fencesNothing(id: string): boolean {
  return id.startsWith("settings:support.export:");
}

/** The window's intentions that may hold something else up. */
export function fencingIntents(snapshot: WindowSnapshot): Intent[] {
  return Object.values(snapshot.intents).filter(
    (intent) => !fencesNothing(intent.id) && !intent.savedValueRead,
  );
}

// The report is wanted when something is broken, so settings, runtime and core
// need not be well: the window must only have heard its build from main.
export function supportExportAdmitted(snapshot: WindowSnapshot): boolean {
  return Boolean(snapshot.buildId) && snapshot.status !== "incompatible";
}

// This is presentation admission, never owner authority. Dependency proof:
// configuration/dispatch.ts configureAdmittedProduct's model cases touch the model endpoint or
// Codex config only; browser presentation/toggle do not save ProductSettings.
// Sign-in/verify DO call markSetupVisited/recordChatGptObservation -> commit,
// so their uncertain replies stay shared, even though ChatGPT is optional.
function intentDependency(id: string): Dependency {
  const match = /^settings:([^:]+):([^:]*)$/u.exec(id);
  if (!match || !kinds.has(match[1]!)) return "shared";
  const kind = match[1] as Kind;
  // This command's uncertain external Send has its own durable pending flag.
  // It is not evidence of an uncertain credential/settings write.
  if (
    (match[2] === "" || /^[a-f0-9]{64}$/u.test(match[2]!)) &&
    (kind === "connector.verify-app" ||
      kind === "connector.verify-separate-app")
  )
    return "attachment";
  if (match[2] === "" && modelCommands.has(kind)) return "model";
  if (match[2] === "" && browserCommands.has(kind)) return "chat";
  // Computer/connector commands can save the shared document or withdraw its
  // publication. Unknown foreign IDs and new/unproven commands fail closed.
  return "shared";
}
function commandDependency(kind: Kind): Dependency {
  if (
    kind === "connector.test-connection" ||
    kind === "connector.verify-app" ||
    kind === "connector.verify-separate-app" ||
    kind === "connector.check-attachment" ||
    kind === "connector.select-chatgpt-app"
  )
    return "attachment";
  if (modelCommands.has(kind)) return "model";
  if (browserCommands.has(kind) || kind.startsWith("chatgpt.")) return "chat";
  if (kind.startsWith("computer.") || kind.startsWith("connector."))
    return "computer";
  return "shared";
}
function conflicts(source: Dependency, target: Dependency): boolean {
  return source === "shared" || target === "shared" || source === target;
}

/**
 * A command that only takes access away: a folder, the right to write in one,
 * or the commands. Nothing unconfirmed holds it, only its own send under way:
 * Go withdraws the approval before it writes, and judges the rest.
 */
export function takesAway(command: ProductConfigurationCommand): boolean {
  return (
    command.kind === "computer.remove-workspace" ||
    (command.kind === "computer.update-access" && command.access === "read") ||
    (command.kind === "computer.update-commands" && command.commands === "none")
  );
}

/**
 * Whether main's retained credential recovery names exactly the fenced
 * document this window holds. Advisory presentation, never owner authority:
 * main re-validates generation, revision, key digest and tunnel on every retry.
 */
export function credentialRecoveryMatches(snapshot: WindowSnapshot): boolean {
  const recovery = snapshot.credentialRecovery;
  if (!recovery || snapshot.configuration?.status !== "ready") return false;
  const settings = snapshot.configuration.settings;
  return (
    settings.setup.connect.outcomeUnknown &&
    settings.connectors.secureMcp.generation === recovery.generation &&
    settings.revision === recovery.revision
  );
}
/**
 * What a key entered now can settle: the recovery main retains, or the bare
 * fence of a change that nobody can finish any more, which any new key settles.
 * Go judges the name either way, so one that main could not tell in time is
 * refused there.
 */
export function recoverableKeyFence(
  snapshot: WindowSnapshot,
): CredentialRecovery | null {
  if (snapshot.credentialRecovery && credentialRecoveryMatches(snapshot))
    return snapshot.credentialRecovery;
  if (
    snapshot.configuration?.status !== "ready" ||
    !credentialFenced(snapshot.configuration.settings)
  )
    return null;
  const { connectors, revision } = snapshot.configuration.settings;
  return {
    generation: connectors.secureMcp.generation,
    revision,
    tunnelId: null,
  };
}
// The failed attempt of the one command that may recover the fence. Its
// receipt is the uncertainty main holds the recovery for; it stops fencing only
// that command, and only while the exact recovery is retained.
const recoverableAttempt = /^settings:connector\.save-and-connect:/u;

// A test records each attempt under its own operation id, so the next attempt
// does not replace the last one. Other ids name the subject the action is on.
const separateAttempt = /^(connection-test:run|deep-test:run):/u;

/** Whether a later attempt of the same action was applied after this one. */
export function refusalAnswered(
  intent: Intent,
  intents: WindowSnapshot["intents"],
): boolean {
  const action = separateAttempt.exec(intent.id)?.[1];
  if (!action) return false;
  const keys = Object.keys(intents);
  return keys.slice(keys.indexOf(intent.id) + 1).some((key) => {
    const later = intents[key]!;
    return (
      key.startsWith(`${action}:`) &&
      later.state === "applied" &&
      !later.cancelled
    );
  });
}

/**
 * An uncertain save-and-connect receipt the current document has outgrown.
 * The receipt itself is never rewritten: it keeps its recorded outcome in
 * Activity. It stops fencing only when all of these hold:
 *   - a later save-and-connect of this window was a recovery retry that named
 *     a fence identity, which main admits only over exactly that retained
 *     recovery;
 *   - that retry's own receipt says the credential step saved the key and the
 *     retry ended known (applied, or refused after the save, such as a Start
 *     refusal), so a refusal that saved nothing never counts;
 *   - the snapshot now shows the fence settled past that identity and the key
 *     stored.
 */
export function attemptOutgrown(
  intent: Intent,
  snapshot: WindowSnapshot,
  local: readonly Intent[] = [],
): boolean {
  if (earlierClientClosed(intent, snapshot)) return true;
  if (
    !recoverableAttempt.test(intent.id) ||
    intent.state === "pending" ||
    (intent.state !== "unknown" && intent.code !== "SETTINGS_WRITE_FAILED") ||
    snapshot.configuration?.status !== "ready"
  )
    return false;
  const settings = snapshot.configuration.settings;
  const order = snapshot.setupCheckOrder?.[intent.id];
  if (
    settings.setup.connect.outcomeUnknown ||
    settings.connectors.secureMcp.credential !== "stored" ||
    !order
  )
    return false;
  return [...Object.values(snapshot.intents), ...local].some((receipt) => {
    const retry = snapshot.recoveryRetries?.[receipt.id];
    return (
      retry !== undefined &&
      receipt.id !== intent.id &&
      recoverableAttempt.test(receipt.id) &&
      (receipt.state === "applied" || receipt.state === "refused") &&
      receipt.connectorSetup?.credentials === "saved" &&
      (snapshot.setupCheckOrder?.[receipt.id] ?? 0) > order &&
      settings.revision > retry.revision
    );
  });
}

// What a Stop or a start says where an earlier connection's client was still
// open. Go asks about it by itself; the window says only what Go told it.
const earlierClientSentences = {
  closing: {
    stop: "The previous connection is still closing. Farol checks again by itself.",
    start:
      "The previous connection is still closing. You may start again when it has closed.",
  },
  open: {
    stop: "The previous connection has not closed, and Farol has stopped checking. Restarting your Mac ends it.",
    start:
      "The previous connection has not closed, and Farol has stopped checking. Restarting your Mac ends it.",
  },
  closed: {
    stop: "The previous connection has closed.",
    start: "The previous connection has closed. You may start again.",
  },
} as const;
export const EARLIER_CLIENT_ENDING = "CONNECTOR_EARLIER_CLIENT_ENDING";

/**
 * The sentence for a Stop or start result with that code, null where the code is
 * another or Go says nothing of that client any more.
 */
export function earlierClientSentence(
  code: string | null | undefined,
  ofStop: boolean,
  snapshot: WindowSnapshot,
): string | null {
  const configuration = snapshot.configuration;
  const phase =
    configuration?.status === "ready" ? configuration.earlierClient : undefined;
  if (code !== EARLIER_CLIENT_ENDING || !phase) return null;
  return earlierClientSentences[phase][ofStop ? "stop" : "start"];
}

/** That sentence for the first of these results that has one. */
export function earlierClientSaid(
  results: readonly Intent[],
  snapshot: WindowSnapshot,
): string | null {
  for (const { id, code } of results) {
    const said = earlierClientSentence(code, isStop(id), snapshot);
    if (said) return said;
  }
  return null;
}

// Such a result once Go says the client closed and the Stop it owed for it is
// done: the receipt and its rows keep their outcome, fence nothing more and are
// no unresolved action.
export function earlierClientClosed(
  result: Readonly<{ code: string | null }>,
  snapshot: WindowSnapshot,
) {
  const configuration = snapshot.configuration;
  return (
    result.code === EARLIER_CLIENT_ENDING &&
    configuration?.status === "ready" &&
    configuration.earlierClient === "closed" &&
    !configuration.settings.setup.connect.outcomeUnknown
  );
}

const editReceipt =
  /^(?:settings:computer\.apply-workspace-edit|observe):(.+)$/u;
// An edit of unknown outcome whose delivery is recorded leaves only the saved
// file mark, which fences by itself. The edit stays unknown.
export function deliveredUnknownEdit(intent: Intent, snapshot: WindowSnapshot) {
  const operationId = editReceipt.exec(intent.id)?.[1];
  return (
    intent.state === "unknown" &&
    intent.code === "WORKSPACE_MUTATION_OUTCOME_UNKNOWN" &&
    operationId !== undefined &&
    snapshot.deliveredEdits?.includes(operationId) === true
  );
}

export function dependencyFences(
  snapshot: WindowSnapshot,
  target: Dependency,
  local: readonly Intent[] = [],
  observingModel = false,
  observingAttachment = false,
  recovering = false,
  // Leaves out the saved unknown file outcome, which fences everything else.
  settlingFileMark = false,
  // Told each intention that makes the outcome unknown.
  holds?: (intent: Intent) => void,
) {
  const settings =
    snapshot.configuration?.status === "ready"
      ? snapshot.configuration.settings
      : null;
  const attachmentConfirmed = setupCompletionChecks(settings, {
    buildId: snapshot.buildId ?? "",
    current:
      snapshot.status === "current" &&
      snapshot.runtime === "ready" &&
      snapshot.update.phase !== "applying",
    signInObservation: snapshot.signInObservation ?? null,
    signInCheck: snapshot.setupSignInCheck ?? null,
  }).attachment;
  let pending = false;
  let unknown = Boolean(
    settings &&
    // The hold of an undelivered edit ends with its folder.
    (settings.computer.workspaces.some(
      (workspace) =>
        workspace.workspaceId === settings.computer.pendingEdit?.workspaceId,
    ) ||
      (!settlingFileMark && settings.setup.computer.outcomeUnknown) ||
      // A recoverable credential fence is the connect fence alone; an
      // uncertain runtime still refuses through the explicit term below.
      (!recovering && connectorRuntimeUncertain(settings)) ||
      (target === "attachment" &&
        !observingAttachment &&
        settings.setup.connect.outcomeUnknown) ||
      settings.setup.hosts.outcomeUnknown ||
      settings.setup.verify.outcomeUnknown ||
      settings.connectors.secureMcp.runtime?.state === "outcome_unknown" ||
      (settings.setup.chatgpt.outcomeUnknown && conflicts("chat", target))),
  );
  const inspect = (intent: Intent, key = intent.id, retained = true) => {
    if (fencesNothing(intent.id) || intent.savedValueRead) return;
    if (attemptOutgrown(intent, snapshot, local)) return;
    if (deliveredUnknownEdit(intent, snapshot)) return;
    if (
      recovering &&
      intent.state !== "pending" &&
      recoverableAttempt.test(intent.id)
    )
      return;
    // A writer may return a refusal after an uncertain save/read-back. A
    // refused receipt is not proof that its publication never happened.
    if (intent.code === "SETTINGS_WRITE_FAILED") {
      unknown = true;
      holds?.(intent);
    }
    if (intent.state !== "pending" && intent.state !== "unknown") return;
    // These commands retain their own original-attempt custody. Explicit
    // connection checks publish attachment only after Go verification through
    // the existing writer; SETTINGS_WRITE_FAILED was fenced above. External
    // Send uncertainty alone is not an unrelated Settings write uncertainty.
    if (
      key === intent.id &&
      /^(?:deep-test:(?:status|run|ack)|connection-test:run):[0-9a-f-]{36}$/u.test(
        key,
      )
    )
      return;
    let source =
      key === intent.id && retained ? intentDependency(intent.id) : "shared";
    if (
      source === "attachment" &&
      intent.state === "unknown" &&
      !(
        (settings?.connectors.secureMcp.appVerificationPending === true ||
          attachmentConfirmed) &&
        intent.code === "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN"
      )
    )
      source = "shared";
    // A matching current receipt qualifies today's fact without rewriting the
    // earlier Send's history. Readback may inspect that fact, never replay Send.
    if (
      source === "attachment" &&
      intent.state === "unknown" &&
      intent.code === "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN" &&
      (observingAttachment || attachmentConfirmed)
    )
      return;
    if (observingModel && source === "model") return;
    if (!conflicts(source, target)) return;
    pending ||= intent.state === "pending";
    unknown ||= intent.state === "unknown";
    if (intent.state === "unknown") holds?.(intent);
  };
  Object.entries(snapshot.intents).forEach(([key, intent]) =>
    inspect(intent, key),
  );
  local.forEach((intent) =>
    inspect(
      intent,
      intent.id,
      intent.state !== "unknown" ||
        snapshot.intents[intent.id]?.state === "unknown",
    ),
  );
  return { pending, unknown };
}

// A known shell can present its isolated browser without Computer or Settings
// readiness. This grants no configuration, task, Send or sign-in authority.
export function browserPresentationAllowed(snapshot: WindowSnapshot): boolean {
  return (
    snapshot.buildId !== null &&
    snapshot.status !== "starting" &&
    snapshot.status !== "incompatible" &&
    snapshot.update.phase !== "applying"
  );
}

// The only unknown outcome is the saved file mark, which Farol settles itself,
// so the window asks the owner nothing about it.
export function onlyFileMark(
  snapshot: WindowSnapshot,
  local: readonly Intent[] = [],
) {
  const fences = (settling: boolean) =>
    dependencyFences(snapshot, "computer", local, false, false, false, settling)
      .unknown;
  return fences(false) && !fences(true);
}

// What Farol's own check of that mark is doing, as its owner says it.
export function folderCheck(snapshot: WindowSnapshot) {
  const configuration = snapshot.configuration;
  const check =
    configuration?.status === "ready" ? configuration.folderCheck : undefined;
  return check === "waiting" ? "checking" : check;
}

export function commandAllowed(
  snapshot: WindowSnapshot,
  kind: Kind,
  workspaceId?: string,
  local: readonly Intent[] = [],
  reduces = kind === "computer.remove-workspace",
) {
  if (kind === "chatgpt.present-browser")
    return (
      browserPresentationAllowed(snapshot) &&
      ![snapshot.intents["settings:chatgpt.present-browser:"], ...local].some(
        (intent) =>
          intent?.id === "settings:chatgpt.present-browser:" &&
          (intent.state === "pending" || intent.state === "unknown"),
      )
    );
  // Only a pending export stops a second one. After an unknown one the owner
  // looks in the folder and may save again.
  if (kind === "support.export") {
    const id = "settings:support.export:";
    return (
      supportExportAdmitted(snapshot) &&
      ![snapshot.intents[id], ...local.filter((item) => item.id === id)].some(
        (intent) => intent?.state === "pending",
      )
    );
  }
  if (
    !kinds.has(kind) ||
    snapshot.status !== "current" ||
    snapshot.runtime !== "ready" ||
    !snapshot.buildId ||
    snapshot.configuration?.status !== "ready"
  )
    return false;
  const id = `settings:${kind}:${workspaceId ?? ""}`;
  if (
    [snapshot.intents[id], ...local.filter((item) => item.id === id)].some(
      (item) =>
        item?.state === "pending" ||
        (!reduces &&
          item?.state === "unknown" &&
          id !== STOP_INTENT &&
          !item.savedValueRead &&
          !earlierClientClosed(item, snapshot)),
    )
  )
    return false;
  // The owner's Stop always goes to Go, which takes it over whatever is
  // uncertain or under way; a second press waits for the first.
  if (kind === "connector.stop") return true;
  if (
    workspaceId &&
    !snapshot.configuration.settings.computer.workspaces.some(
      (workspace) => workspace.workspaceId === workspaceId,
    )
  )
    return false;
  if (reduces) return true;
  // Owner Ping is a tunnel diagnostic (@Farol + challenge). Workspace
  // continuity and unrelated Computer pending edits must not disable Send;
  // main still validates the live runtime before the prompt leaves.
  if (kind === "connector.test-connection") return true;
  const fences = dependencyFences(
    snapshot,
    commandDependency(kind),
    local,
    kind === "model.status",
    kind === "connector.check-attachment" ||
      kind === "connector.verify-separate-app",
    kind === "connector.save-and-connect" &&
      recoverableKeyFence(snapshot) !== null,
    // The access check settles that mark.
    kind === "computer.verify-workspace",
  );
  // The owner's word on the settings that are saved asks about no unconfirmed
  // result, and Go serves nothing until he gives it or makes his change.
  return (
    !fences.pending && (!fences.unknown || kind === "computer.keep-settings")
  );
}
