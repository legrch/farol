// The read of a page: it answers a pending change of the folders and does what
// the step of the page needs after a read.
import type { Intent } from "../../contract/intent";
import type { RendererFacade } from "../../contract/facade";
import { folderSetupByWindow } from "../../computer/folder/flow";
import type { FeedbackPage } from "../feedback/feedback";
import { actionFeedback } from "../feedback/words";
import { intention } from "./intents";
import type { Actions, PageProps } from "./actions";
import type { Receipts } from "../admission/permitted";

export type RefreshPage = Readonly<{
  facade: RendererFacade;
  feedback: Receipts;
  setupStep: PageProps["setupStep"];
  /** Whether the page left, or asked for a later read. */
  superseded(): boolean;
  allowed: Actions["allowed"];
  run: Actions["run"];
}>;

export async function refresh({
  facade,
  feedback,
  setupStep,
  superseded,
  allowed,
  run,
}: RefreshPage): Promise<Intent | null> {
  const destination = facade.getSnapshot().destination;
  const flow = folderSetupByWindow.get(facade);
  const pending = flow?.access.pendingReadback();
  // A change of the folders that the settings show is answered by any read.
  const held = pending
    ? intention(
        pending.command.kind,
        "workspaceId" in pending.command
          ? pending.command.workspaceId
          : undefined,
      )
    : null;
  if (
    !flow ||
    !pending ||
    !facade.refreshReadback ||
    !facade.reconcileWorkspaceReadback
  ) {
    await facade.refresh();
    if (held && facade.getSnapshot().intents[held]?.savedValueRead)
      flow?.access.answeredByRead();
    if (setupStep === "signin") {
      facade.refreshSignInStatus?.();
    } else if (
      setupStep === "attachment" &&
      facade.getSnapshot().destination === destination &&
      allowed("connector.check-attachment")
    ) {
      // Read the existing Go receipt; this command never creates a
      // challenge or opens/sends a ChatGPT test.
      return run({ kind: "connector.check-attachment" });
    }
    return null;
  }
  const receipt = await facade.refreshReadback();
  if (held && facade.getSnapshot().intents[held]?.savedValueRead) {
    flow.access.answeredByRead();
    feedback.changed();
    return null;
  }
  if (
    superseded() ||
    facade.getSnapshot().destination !== destination ||
    receipt.status !== "adopted" ||
    flow.access.pendingReadback() !== pending
  )
    return null;
  const id = intention(
    pending.command.kind,
    "workspaceId" in pending.command ? pending.command.workspaceId : undefined,
  );
  const resolved = facade.reconcileWorkspaceReadback(receipt, id, pending);
  if (
    resolved &&
    flow.access.reconcileReadback(
      receipt.configuration.settings,
      receipt.buildId,
    )
  ) {
    feedback.intents[id] = resolved;
    for (const [page, entry] of Object.entries(feedback.pages)) {
      if (entry?.result?.id === id && entry.result.state === "unknown")
        feedback.pages[page as FeedbackPage] = {
          ...entry,
          result: resolved,
          text: actionFeedback(resolved),
        };
    }
    feedback.changed();
  } else if (flow.access.lapseCheck()) {
    // The saved settings were read, so the check holds nothing more.
    facade.lapseFolderCheck?.(id);
    const answered = facade.getSnapshot().intents[id];
    if (answered) feedback.intents[id] = answered;
    for (const [page, entry] of Object.entries(feedback.pages))
      if (entry?.result?.id === id) delete feedback.pages[page as FeedbackPage];
    feedback.changed();
  }
  return resolved;
}
