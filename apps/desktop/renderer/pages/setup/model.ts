// What the setup page decides without drawing.
import { engineDown } from "../../../ipc/shell/runtime";
import { connectorConfirmed } from "../../../ipc/configuration/selected";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import { signInPresentation } from "../../chat/session/presentation";
import type { SetupCheckpoint } from "../../checkpoint/model";
import { connectionPresentation } from "../../computer/connection/model";
import { finishAllowed } from "./completion";
import { setupChecklist } from "./checklist";
import { setupStepCheck, stepInputsChanged } from "./gate";
import { adjacentSetupSection, type SetupChecklistEntry } from "./sections";
import {
  visibleSetupSection,
  type SetupSection,
} from "../../checkpoint/sections";

const context: Record<SetupSection, { title: string; description: string }> = {
  overview: {
    title: "Welcome to Farol",
    description:
      "Let ChatGPT work with workspaces on this Mac. Setup takes about five minutes, and every step checks itself.",
  },
  signin: {
    title: "Sign in to ChatGPT",
    description:
      "Use your own ChatGPT account. Farol checks sign-in before you continue.",
  },
  folders: {
    title: "Choose workspaces",
    description:
      "Farol enforces the workspace access you approve here. ChatGPT manages action confirmations.",
  },
  connection: {
    title: "Connect this Mac",
    description: "You need two things from OpenAI: a tunnel ID and its key.",
  },
  attachment: {
    title: "4. Add Farol to ChatGPT",
    description:
      "Create the app in ChatGPT with your tunnel, then test it end to end.",
  },
};
type Checklist = ReturnType<typeof setupChecklist>;

/**
 * The steps as they are shown. What the rest of the window says of the
 * connection stands over the connection step: a transport lost since it passed,
 * or a check under way. The gate itself is left as it is.
 */
function shownChecklist(
  snapshot: WindowSnapshot,
  inputsChanged: boolean,
  local: readonly Intent[],
): Checklist {
  const checklist = setupChecklist(snapshot, inputsChanged, local);
  if (checklist.completed) return checklist;
  const connection = connectionPresentation(snapshot);
  const said = connection.transportNeedsAttention
    ? ("unavailable" as const)
    : connection.checking
      ? ("pending" as const)
      : null;
  return {
    ...checklist,
    entries: checklist.entries.map((entry) =>
      said && entry.step === "connection"
        ? { ...entry, state: said, liveState: said }
        : entry,
    ),
  };
}

const passed: Record<SetupCheckpoint, string> = {
  signin: "Signed in to ChatGPT",
  folders: "Workspace access checked",
  connection: "Connected",
  attachment: "App confirmed in ChatGPT",
};
const toDo: Record<SetupCheckpoint, string> = {
  signin: "Sign in with your ChatGPT account",
  folders: "Choose folders for ChatGPT",
  connection: "Connect this Mac with your tunnel",
  attachment: "Add your app and confirm the connection",
};
/** What the overview says of a step, and what its row offers. */
function stepRow(entry: SetupChecklistEntry): [said: string, offers: string] {
  switch (entry.liveState) {
    case "verified":
      return [passed[entry.step], "Ready"];
    case "pending":
      return ["Checking…", "Checking"];
    case "unknown":
      return ["Waiting for confirmation", "Review"];
    case "unavailable":
      return ["Connection needs attention", "Review"];
    case "needed":
      return [toDo[entry.step], "Set up"];
  }
}
/** The same after setup, which stays finished; sign-in says what the page is. */
function finishedRow(
  { step }: SetupChecklistEntry,
  snapshot: WindowSnapshot,
  local: readonly Intent[],
): [said: string, offers: string] {
  switch (step) {
    case "signin":
      return signInPresentation(snapshot, local).label === "Signed out"
        ? ["ChatGPT is signed out. Open this step to sign in.", "Sign in"]
        : ["Sign-in completed during setup", "Completed"];
    case "folders":
      return ["Workspaces selected during setup", "Completed"];
    case "connection":
      return ["Mac connected during setup", "Completed"];
    case "attachment":
      return [
        snapshot.configuration?.status === "ready" &&
        connectorConfirmed(snapshot.configuration.settings)
          ? "App added and tested in ChatGPT"
          : "App added in ChatGPT",
        "Completed",
      ];
  }
}

const verified = (entry: SetupChecklistEntry) => entry.state === "verified";

function overviewPage(
  snapshot: WindowSnapshot,
  { completed, ready, entries }: Checklist,
  local: readonly Intent[],
) {
  return {
    heading: completed
      ? "Setup complete"
      : `${entries.filter(verified).length} of 4 steps ready`,
    summary: completed
      ? "Your setup is saved. View Home for the current connection status."
      : ready && entries.every(verified)
        ? "Everything is ready. You can review any step."
        : entries.slice(0, 3).every(verified)
          ? "Your Mac is ready. Confirm the app in ChatGPT to finish setup."
          : "Follow the steps below. Your progress is saved as you go.",
    rows: entries.map((entry) => {
      const [said, offers] = completed
        ? finishedRow(entry, snapshot, local)
        : stepRow(entry);
      const { step, label, state } = entry;
      return { step, label, state, said, offers };
    }),
    start: completed
      ? null
      : {
          step:
            entries.find((entry) => !verified(entry))?.step ??
            ("attachment" as const),
          label: ready
            ? "Review setup"
            : entries.some(verified)
              ? "Continue setup"
              : "Start setup",
        },
  };
}

const areas = {
  home: "Home",
  chatgpt: "ChatGPT",
  activity: "Activity",
  settings: "Settings",
  setup: "Setup",
};

function footerPage(
  snapshot: WindowSnapshot,
  step: SetupCheckpoint,
  { completed, ready }: Checklist,
  inputsChanged: boolean,
  local: readonly Intent[],
) {
  const next = adjacentSetupSection(step, 1);
  const finishPending =
    snapshot.intents["settings:setup.progress:"]?.state === "pending";
  const { allowed } = setupStepCheck(
    snapshot,
    step,
    stepInputsChanged(step, inputsChanged),
    local,
  );
  // The last step's button finishes setup, by the rule that sends it.
  const unfinishable =
    step === "attachment" && !(ready && finishAllowed(snapshot, local));
  const dimmed = !completed && (!allowed || unfinishable);
  return {
    previous: adjacentSetupSection(step, -1) ?? ("overview" as const),
    /** The last step's own button stands here until there is a way on. */
    testAction:
      step === "attachment" && (completed || (!ready && !finishPending)),
    dimmed,
    /** The id of what on the page says why it is dimmed. */
    // A ready list that may not finish yet has no sentence of its own.
    describedBy:
      !dimmed || (step === "attachment" && ready)
        ? undefined
        : engineDown(snapshot.engine)
          ? "engine-notice"
          : step === "attachment"
            ? "setup-test-blocked"
            : "setup-gate-cause",
    label: completed
      ? next
        ? "Next"
        : `Back to ${areas[snapshot.setupReturn?.area ?? "home"]}`
      : next
        ? "Continue"
        : "Start using Farol",
  };
}

export function setupPage(
  snapshot: WindowSnapshot,
  inputsChanged: boolean,
  local: readonly Intent[],
) {
  const step = visibleSetupSection(snapshot.destination.setupStep);
  const checklist = shownChecklist(snapshot, inputsChanged, local);
  const { completed, entries } = checklist;
  // The overview sums up checks that cannot be made while the engine is down.
  const unchecked = step === "overview" && engineDown(snapshot.engine);
  const begun = step === "overview" && (completed || entries.some(verified));
  return {
    step,
    entries,
    title: begun ? "Your setup" : context[step].title,
    description: unchecked
      ? null
      : !begun
        ? context[step].description
        : completed
          ? "Setup is complete. Current connection checks are shown on Home."
          : "Your progress is saved. Review any step or finish the remaining setup.",
    overview:
      step === "overview" && !unchecked
        ? overviewPage(snapshot, checklist, local)
        : null,
    incomplete:
      snapshot.intents["settings:setup.progress:"]?.code === "SETUP_INCOMPLETE",
    footer:
      step === "overview"
        ? null
        : footerPage(snapshot, step, checklist, inputsChanged, local),
  };
}
export type SetupPage = ReturnType<typeof setupPage>;
