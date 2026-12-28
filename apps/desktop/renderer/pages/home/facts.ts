// What Home reads of one snapshot, once, before it words anything.
import type {
  Intent,
  WindowSnapshot,
} from "../../../../../src/ui/renderer/contract";
import {
  folderCheck,
  onlyFileMark,
} from "../../../../../src/ui/renderer/command-eligibility";
import { signedOutPage } from "../../../../../src/ui/renderer/sign-in-presentation";
import { engineDown } from "../../../../../src/pkg/ipc/runtime";
import { unknownOwner } from "../../checkpoint/unknown";
import { connectionPresentation } from "../../computer/connection/model";
import { computerSetup } from "../../computer/connection/ready";
import { connectorVerificationInFlight } from "../../computer/connection/verifying";
import { setupChecklist } from "../setup/checklist";
import { setupStepCheck } from "../setup/gate";
import type { Step } from "./kinds";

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

type Checklist = ReturnType<typeof setupChecklist>;
type Computer = ReturnType<typeof computerSetup>;
type Connection = ReturnType<typeof connectionPresentation>;
type Entry = Checklist["entries"][number];

export const stepEntry = (checklist: Checklist, step: string) =>
  checklist.entries.find((item) => item.step === step);

/** The step a finished or unfinished setup asks for next. */
function firstStep(
  checklist: Checklist,
  computer: Computer,
  connection: Connection,
  owner: Step | null,
): Entry | undefined {
  return (
    (!checklist.completed && owner ? stepEntry(checklist, owner) : undefined) ??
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
    )
  );
}

// The one thing a finished setup that is not working asks for first, or null.
function problemName(
  snapshot: WindowSnapshot,
  local: readonly Intent[],
  checklist: Checklist,
  connection: Connection,
  owner: Step | null,
  first: Entry | undefined,
): Step | "state" | null {
  // A broken connection comes before everything.
  if (connection.notConnected || connection.transportNeedsAttention)
    return "connection";
  // A refused workspace check is a workspace problem even while nothing is
  // connected.
  if (
    owner === "folders" ||
    setupStepCheck(snapshot, "folders", false, local).state === "refused"
  )
    return "folders";
  if (snapshot.status !== "current" || snapshot.runtime !== "ready")
    return "state";
  if (
    !connection.connected &&
    (owner === "connection" ||
      stepEntry(checklist, "connection")?.liveState !== "verified")
  )
    return "connection";
  if (owner === "signin") return "signin";
  // A lost answer reads every step unconfirmed; only its owner is named.
  const named =
    first && (first.liveState !== "unknown" || first.step === owner)
      ? first.step
      : null;
  if (named === "folders" || named === "attachment") return named;
  return connection.connected ? null : "connection";
}

export function readFacts(
  snapshot: WindowSnapshot,
  local: readonly Intent[],
  {
    checking,
    connectionPending,
  }: {
    /** A check Home itself started has not answered. */
    checking: boolean;
    connectionPending: boolean;
  },
) {
  const checklist = setupChecklist(snapshot, false, local);
  const computer = computerSetup(snapshot);
  const connection = connectionPresentation(snapshot, local);
  // One unconfirmed action holds every step; only its own step can end it.
  const owner = unknownOwner(snapshot, local);
  const first = firstStep(checklist, computer, connection, owner);
  const working =
    !snapshot.independentSession &&
    snapshot.configuration?.status === "ready" &&
    snapshot.configuration.settings.setup.journey.dismissed &&
    (checklist.ready || (computer.localConnectionCurrent && !first));
  const problem =
    !checklist.completed || working
      ? null
      : problemName(snapshot, local, checklist, connection, owner, first);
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
  return {
    checklist,
    computer,
    connection,
    owner,
    first,
    working,
    problem,
    signedOut,
    appChecking,
    restoring,
    updating,
    checkingFolders,
    down,
    passing,
    progress,
  };
}
export type Facts = ReturnType<typeof readFacts>;
