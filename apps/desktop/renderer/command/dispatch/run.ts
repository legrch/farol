// A command of a page: whether it may go, what the window keeps of it and what
// the page then says.
import { ProductConfigurationCommandSchema } from "../../../ipc/configuration/contract";
import { fencesNothing } from "../admission/export";
import {
  FLOW_STOP_INTENT,
  isStop,
  replacementStop,
  STOP_INTENT,
} from "../feedback/stop";
import { takesAway } from "../../computer/folder/withdraw";
import type { Destination } from "../../contract/destination";
import type { Intent } from "../../contract/intent";
import type { RendererFacade } from "../../contract/facade";
import {
  disconnectFolders,
  folderSetupByWindow,
} from "../../computer/folder/flow";
import type { FeedbackPage } from "../feedback/feedback";
import { actionFeedback } from "../feedback/words";
import { intention } from "./intents";
import type { ActionDispatch, Actions } from "./actions";
import { permitted, type Receipts } from "../admission/permitted";

export type RunWindow = Readonly<{
  facade: RendererFacade;
  feedback: Receipts;
  pageOf(destination: Destination): FeedbackPage;
  /** Whether a field of the page is in the middle of a composition. */
  composing(): boolean;
}>;

export async function runClassified(
  { facade, feedback, pageOf, composing }: RunWindow,
  ...[command, admit]: Parameters<Actions["runClassified"]>
): Promise<ActionDispatch> {
  const current = facade.getSnapshot();
  const page = pageOf(current.destination);
  const request = {};
  const say = (text: string, result: Intent | null = null) => {
    feedback.pages[page] = {
      request,
      text,
      result,
      origin: current.destination,
    };
    feedback.changed();
  };
  const report = (text: string, result: Intent | null = null) => {
    // A late reply can update only its own page and request.
    if (feedback.pages[page]?.request !== request) return;
    say(text, result);
  };
  const notSent = (text: string): ActionDispatch => {
    say(text);
    return { state: "not-sent" };
  };
  const id = intention(
    command.kind,
    "workspaceId" in command
      ? command.workspaceId
      : "operationId" in command
        ? command.operationId
        : command.kind === "connector.stop" && command.resume
          ? "folders"
          : undefined,
  );
  if (
    composing() ||
    !permitted(
      feedback,
      current,
      command.kind,
      "workspaceId" in command ? command.workspaceId : undefined,
      takesAway(command),
      command.kind === "computer.guide-folder" ? command : undefined,
    )
  )
    return notSent(
      "Action not sent. Current state or an unresolved operation prevents this change; refresh to observe the latest status.",
    );
  if (!ProductConfigurationCommandSchema.safeParse(command).success)
    return notSent(
      "Check the fields. Paths must be unique relative paths without dot segments; connection fields must match their required format.",
    );
  if (admit && !admit(current))
    return notSent(
      "Action not sent. The workspace or connection changed after this page opened; review its current status before trying a new change.",
    );
  const pending: Intent = {
    id,
    state: "pending",
    code: null,
    inFlight: true,
  };
  feedback.intents[id] = pending;
  say("Saving or checking…", pending);
  try {
    const result = await facade.configure(command, id);
    // A reduction over an earlier guide may have its own operation key.
    if (result.id !== id && feedback.intents[id] === pending)
      delete feedback.intents[id];
    feedback.intents[result.id] = result;
    // A folder change or key replacement can have an earlier Stop to settle.
    if (id === STOP_INTENT && result.state === "applied") {
      const flow = folderSetupByWindow.get(facade);
      if (flow) disconnectFolders(flow);
      for (const [key, held] of Object.entries(feedback.intents))
        if (
          held?.state === "unknown" &&
          (replacementStop(held) ||
            held.guide?.step === "stop" ||
            (held.guideOperationId && !facade.getSnapshot().intents[key]))
        )
          delete feedback.intents[key];
      if (feedback.intents[FLOW_STOP_INTENT]?.state === "unknown")
        delete feedback.intents[FLOW_STOP_INTENT];
    }
    report(
      command.kind === "onboarding.open-help" && result.state === "applied"
        ? "Opened in your default browser. Return to Farol to continue setup."
        : command.kind === "onboarding.open-help" && result.state === "refused"
          ? "Farol could not open that page in your browser."
          : actionFeedback(result),
      result,
    );
    return { state: "attempted", result };
  } catch {
    // Keep a local fence too if an adapter throws before retaining its
    // intent; an export fences nothing even then. A lost Stop is held by
    // its own receipt alone, which a confirmed second Stop replaces.
    const lost: Intent = { id, state: "unknown", code: null };
    const holds = !fencesNothing(id) && !isStop(id);
    feedback.unretained ||= holds;
    feedback.intents[id] = lost;
    report(
      holds
        ? "Outcome unknown. Do not repeat this action; inspect the existing result."
        : actionFeedback(lost),
      lost,
    );
    return { state: "attempted", result: null };
  } finally {
    feedback.changed();
  }
}
