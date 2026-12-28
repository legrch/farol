// What Home says now: which card is shown and what it reads, decided once and
// without drawing.
import type {
  Intent,
  WindowSnapshot,
} from "../../../../../src/ui/renderer/contract";
import {
  commandAllowed,
  folderCheck,
  onlyFileMark,
} from "../../../../../src/ui/renderer/command-eligibility";
import { signedOutPage } from "../../../../../src/ui/renderer/sign-in-presentation";
import { engineDown } from "../../../../../src/pkg/ipc/runtime";
import { unknownOwner } from "../../checkpoint/unknown";
import {
  checkedTime,
  previousAppCheck,
} from "../../computer/connection/checked";
import { connectionPresentation } from "../../computer/connection/model";
import { computerSetup } from "../../computer/connection/ready";
import { connectorVerificationInFlight } from "../../computer/connection/verifying";
import { changeHeld, heldSaid } from "../../computer/settings/held";
import { setupChecklist } from "../setup/checklist";
import { setupStepCheck } from "../setup/gate";
import { attentionRows, recentRows } from "./rows";

export type Step = "signin" | "folders" | "connection" | "attachment";

export type Held = Readonly<{
  title: string;
  said: string;
  /** What came of keeping the saved settings, or nothing to say. */
  result: string;
  keep: Readonly<{ disabled: boolean }> | null;
}>;
export type Progress = Readonly<{
  title: string;
  detail: string;
  slowDetail: string;
  action: "view" | "checking" | null;
  /** Farol waits by itself, for as long as ten minutes: nothing is late. */
  waits: boolean;
}>;
export type Problem = Readonly<{
  name: Step | "state" | "evidence";
  label: string | undefined;
  title: string;
  detail: string;
  cause: string | undefined;
  button: string;
  action: Step | "connect" | "refresh";
}>;
export type Steps = Readonly<{
  entries: readonly Readonly<{
    step: Step;
    label: string;
    state: "done" | "current" | "pending";
    current: boolean;
    mark: string | number;
    note: string;
  }>[];
  next: Step;
}>;
export type Status = Readonly<{
  mark: "…" | "✓" | "!";
  attention: boolean;
  title: string;
  text:
    | Readonly<{ said: string | undefined }>
    | Readonly<{ summary: string; workspaces: number; noun: string }>;
  checked: string;
  verification: Readonly<{ name: string; when: string }> | null;
  check: Readonly<{ disabled: boolean }> | null;
  review: Readonly<{ label: string; step: Step }> | null;
}>;
/** The one card under the notices. */
export type Card =
  | Readonly<{ kind: "progress"; progress: Progress }>
  | Readonly<{ kind: "problem"; problem: Problem }>
  | Readonly<{ kind: "steps"; steps: Steps }>
  | Readonly<{ kind: "status"; status: Status }>
  | Readonly<{ kind: "none" }>;

const stepLabels: Readonly<Record<Step, string>> = {
  signin: "Sign in to ChatGPT",
  folders: "Choose workspaces",
  connection: "Connect this Mac",
  attachment: "Add Farol to ChatGPT and test it",
};
// What a finished setup still names when something needs its owner.
const problemWords = {
  signin: {
    name: "sign-in",
    label: "Sign-in needs attention",
    button: "Review sign-in",
  },
  folders: {
    name: "workspace",
    label: "Workspace needs attention",
    button: "Review workspaces",
  },
  connection: {
    name: "connection",
    label: "Connection needs attention",
    button: "Review connection",
  },
  attachment: {
    name: "ChatGPT app",
    label: "ChatGPT app needs attention",
    button: "Review ChatGPT app",
  },
  state: {
    name: "connection",
    label: "Connection needs attention",
    button: "Refresh state",
  },
};
const evidence: Problem = {
  name: "evidence",
  label: undefined,
  title: "Setup evidence is unavailable",
  detail: "Review Setup before making changes to your saved configuration.",
  cause: undefined,
  button: "Review setup",
  action: "connection",
};

// What holds a saved change, when something does.
function heldCard(
  snapshot: WindowSnapshot,
  local: readonly Intent[],
  result: string,
): Held | null {
  const said = heldSaid(snapshot);
  if (!said) return null;
  const notSaved = changeHeld(snapshot);
  return {
    title: notSaved ? "Check your last change" : "Restart Farol",
    said,
    result: notSaved ? result : "",
    keep: notSaved
      ? {
          disabled: !commandAllowed(
            snapshot,
            "computer.keep-settings",
            undefined,
            local,
          ),
        }
      : null,
  };
}

/** Whether the log shows the connection being started, repaired or checked. */
export function connectionUnderWay(activity: WindowSnapshot["activity"]) {
  return activity.some(
    (entry) =>
      entry.inFlight === true &&
      entry.outcome === "pending" &&
      [
        "connection.start",
        "connection.repair",
        "connector.repair",
        "connection.health",
      ].includes(entry.kind),
  );
}

/** Everything Home shows below its title, but the result of a check. */
export function homeView(
  snapshot: WindowSnapshot,
  local: readonly Intent[],
  {
    checking,
    connectionPending,
    recent,
    keepResult,
  }: {
    /** A check Home itself started has not answered. */
    checking: boolean;
    connectionPending: boolean;
    recent: Parameters<typeof recentRows>[0];
    keepResult: string;
  },
) {
  const checklist = setupChecklist(snapshot, false, local);
  const computer = computerSetup(snapshot);
  const connection = connectionPresentation(snapshot, local);
  // One unconfirmed action holds every step; only its own step can end it.
  const owner = unknownOwner(snapshot, local);
  const stepEntry = (step: string) =>
    checklist.entries.find((item) => item.step === step);
  const first =
    (!checklist.completed && owner ? stepEntry(owner) : undefined) ??
    checklist.entries.find(
      (item) =>
        item.liveState !== "verified" &&
        !(
          checklist.completed &&
          computer.localConnectionCurrent &&
          (item.step === "attachment" ||
            // The connection's own card says what the server answers it.
            (item.step === "connection" &&
              item.liveState === "needed" &&
              connection.transportNeedsAttention))
        ),
    );
  const working =
    !snapshot.independentSession &&
    snapshot.configuration?.status === "ready" &&
    snapshot.configuration.settings.setup.journey.dismissed &&
    (checklist.ready || (computer.localConnectionCurrent && !first));
  // A lost answer reads every step unconfirmed; only its owner is named.
  const named =
    first && (first.liveState !== "unknown" || first.step === owner)
      ? first.step
      : null;
  // The one thing a finished setup asks for first. A broken connection comes
  // before everything; a refused workspace check is a workspace problem even
  // while nothing is connected.
  const problem =
    !checklist.completed || working
      ? null
      : connection.notConnected || connection.transportNeedsAttention
        ? "connection"
        : owner === "folders" ||
            setupStepCheck(snapshot, "folders", false, local).state ===
              "refused"
          ? "folders"
          : snapshot.status !== "current" || snapshot.runtime !== "ready"
            ? "state"
            : !connection.connected &&
                (owner === "connection" ||
                  stepEntry("connection")?.liveState !== "verified")
              ? "connection"
              : owner === "signin"
                ? "signin"
                : named === "folders" || named === "attachment"
                  ? named
                  : connection.connected
                    ? null
                    : "connection";
  // A page seen signed out. Setup stays finished; the owner is told, unless a
  // lost sign-in action is named first.
  const signedOut =
    checklist.completed && owner !== "signin" && signedOutPage(snapshot);
  const appChecking = connectorVerificationInFlight(snapshot, local);
  const restoring =
    snapshot.status === "starting" || snapshot.runtime === "starting";
  const updating = snapshot.update.phase === "applying";
  // Farol settles its own saved file mark; nothing is wrong while it looks.
  const checkingFolders =
    checklist.completed &&
    !connection.transportNeedsAttention &&
    !connection.notConnected &&
    onlyFileMark(snapshot, local) &&
    folderCheck(snapshot) === "checking";
  // What the engine does or could do is not said while it is down: its own
  // line and message say that. What was last read of tasks stays.
  const down = engineDown(snapshot.engine);
  // What is under way and will end soon. A folder check, or Go giving the
  // connection back, can wait for as long as an Agent works, so neither takes
  // the other rows with it.
  const passing =
    updating ||
    restoring ||
    checking ||
    // A check brings no stopped connection back, so it does not stand over one.
    (!connection.notConnected &&
      (snapshot.connectionChecking === true || appChecking)) ||
    (checklist.completed && connectionPending);
  const progress =
    !down &&
    !snapshot.independentSession &&
    (passing || connection.restoring || checkingFolders);

  function progressCard(): Progress {
    const [title, detail] = updating
      ? ["Restarting to update…", "Your saved setup stays in place."]
      : restoring
        ? ["Starting Farol…", "Loading your saved setup and connection."]
        : connection.restoring
          ? [
              "Connecting again…",
              "Farol is restoring your saved connection by itself. Your saved setup stays in place.",
            ]
          : appChecking
            ? [
                "Checking ChatGPT connection…",
                "Waiting for ChatGPT to confirm it can reach this Mac.",
              ]
            : [
                connectionPending && !computer.localConnectionCurrent
                  ? "Connecting to this Mac…"
                  : checkingFolders &&
                      !checking &&
                      snapshot.connectionChecking !== true
                    ? "Checking workspaces…"
                    : "Checking connection…",
                checkingFolders
                  ? "Farol is checking folder access. Your saved setup stays in place."
                  : "Checking the local connection. Your saved setup stays in place.",
              ];
    return {
      title: title!,
      detail: detail!,
      slowDetail: updating
        ? "The update is still being installed. Your setup remains saved."
        : "The current check is still in progress. Your setup remains saved.",
      action: appChecking ? "view" : checking ? "checking" : null,
      waits: connection.restoring && !updating && !restoring,
    };
  }

  function problemCard(name: Step | "state"): Problem {
    const words = problemWords[name];
    if (connection.notConnected)
      return {
        name,
        label: "Not connected",
        title: "Not connected",
        detail: "Your setup is saved. Farol will not connect by itself now.",
        cause: undefined,
        button: "Connect",
        action: "connect",
      };
    return {
      name,
      label: words.label,
      title: `${connection.connected ? "Connected" : "Setup complete"} · ${words.name} needs attention`,
      detail: connection.connected
        ? "The tunnel is live. "
        : "Your setup is saved. ",
      // The transport's own words, where the connection step still reads as
      // done.
      cause:
        name === "state"
          ? "Farol's current state has not been read, so nothing here is confirmed."
          : name === "connection" &&
              connection.transportNeedsAttention &&
              stepEntry("connection")?.liveState === "verified"
            ? snapshot.connectionStatus?.detail
            : stepEntry(name)?.description.replace(
                "Completed during setup. ",
                "",
              ),
      button: words.button,
      action: name === "state" ? "refresh" : name,
    };
  }

  function stepsCard(): Steps {
    return {
      entries: checklist.entries.map((entry, index) => ({
        step: entry.step,
        label: stepLabels[entry.step],
        state:
          entry.state === "verified"
            ? "done"
            : entry === first
              ? "current"
              : "pending",
        current: entry === first,
        mark: entry.state === "verified" ? "✓" : index + 1,
        note:
          entry.state === "verified"
            ? "Done"
            : entry === first
              ? entry.state === "pending"
                ? "In progress"
                : entry.state === "unknown"
                  ? "Result unconfirmed"
                  : "Next step"
              : "Pending",
      })),
      next: first?.step ?? "attachment",
    };
  }

  function statusCard(): Status {
    const count =
      snapshot.configuration?.status === "ready"
        ? snapshot.configuration.settings.computer.workspaces.length
        : 0;
    const previous =
      connection.connected && computer.externalAccessVerified
        ? null
        : previousAppCheck(snapshot);
    return {
      mark: checking
        ? "…"
        : connection.connected || connection.savedSetupReady
          ? "✓"
          : "!",
      attention: connection.attention,
      title: checking
        ? "Checking connection…"
        : connection.transportNeedsAttention
          ? "Connection needs attention"
          : connection.connected
            ? "Connected"
            : connection.unconfirmedSavedSetup
              ? "Connection not confirmed"
              : connection.savedSetupReady
                ? "Setup complete"
                : "ChatGPT connection needs a check",
      text: checking
        ? { said: "Waiting for the current connection check." }
        : connection.transportNeedsAttention
          ? { said: snapshot.connectionStatus?.detail }
          : {
              summary:
                connection.connected && computer.externalAccessVerified
                  ? "ChatGPT can reach this Mac"
                  : connection.connected && connection.savedSetupReady
                    ? "Your ChatGPT setup is saved"
                    : connection.connected
                      ? "The tunnel is live"
                      : connection.savedSetupReady
                        ? "Your ChatGPT setup is saved"
                        : "Connection available · Check the ChatGPT app connection",
              workspaces: count,
              noun: count === 1 ? "workspace" : "workspaces",
            },
      checked: checkedTime(snapshot),
      verification: previous && {
        name: previous.currentSettings
          ? "Last ChatGPT verification"
          : "Earlier ChatGPT verification (previous settings)",
        when: previous.when,
      },
      check:
        !connection.transportNeedsAttention &&
        !connection.unconfirmedSavedSetup &&
        (connection.connected || connection.savedSetupReady)
          ? {
              disabled:
                snapshot.update.phase === "applying" ||
                !commandAllowed(
                  snapshot,
                  "connector.check-health",
                  undefined,
                  local,
                ),
            }
          : null,
      review: connection.transportNeedsAttention
        ? { label: "Review connection", step: "connection" }
        : connection.connected || connection.savedSetupReady || checking
          ? null
          : { label: "Review ChatGPT connection", step: "attachment" },
    };
  }

  const card: Card =
    !down && snapshot.configuration?.status === "error"
      ? { kind: "problem", problem: evidence }
      : progress
        ? { kind: "progress", progress: progressCard() }
        : !down && problem && !checking && !snapshot.independentSession
          ? { kind: "problem", problem: problemCard(problem) }
          : !down && !checklist.completed && !checking
            ? { kind: "steps", steps: stepsCard() }
            : down || snapshot.independentSession
              ? { kind: "none" }
              : { kind: "status", status: statusCard() };
  const rows = recentRows(recent);
  return {
    held: heldCard(snapshot, local, keepResult),
    /** A new session whose tools are limited. */
    limited: Boolean(snapshot.independentSession),
    card,
    attention:
      !(progress && passing) &&
      !snapshot.independentSession &&
      (checklist.completed || working || down)
        ? attentionRows(snapshot, local, {
            down,
            checkingFolders,
            signedOut,
          })
        : null,
    recent: working || rows.length > 0 ? rows : null,
  };
}
