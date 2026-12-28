// When the first typed message may be checked and sent, without drawing.
import { fencingIntents } from "../../../../../src/ui/renderer/command-eligibility";
import type { WindowSnapshot } from "../../../../../src/ui/renderer/contract";

export const inspectPrefix = "chat-direct:inspect:";
export const startIntention = (operationId: string): string =>
  `chat-direct:start:${operationId}`;

/** The unsent first message belongs to one build of the app. */
export const draftKey = (snapshot: WindowSnapshot): string =>
  JSON.stringify(["typed-first", snapshot.buildId]);

export function fenced(snapshot: WindowSnapshot): boolean {
  return (
    snapshot.status !== "current" ||
    snapshot.configuration?.status !== "ready" ||
    !snapshot.buildId ||
    snapshot.readPreview !== null ||
    snapshot.readConversation !== null ||
    snapshot.configuration.settings.setup.chatgpt.outcomeUnknown ||
    fencingIntents(snapshot).some(
      (i) => i.state === "pending" || i.state === "unknown",
    )
  );
}

/** The account check, while it is still of this build and configuration. */
export function currentPreview(snapshot: WindowSnapshot) {
  const p = snapshot.directChatPreview;
  return p &&
    p.buildId === snapshot.buildId &&
    snapshot.configuration?.status === "ready" &&
    p.revision === snapshot.configuration.settings.revision &&
    snapshot.intents[p.intention]?.state === "applied"
    ? p
    : null;
}

/** The one account check this window has asked for, whatever came of it. */
export const inspectAttempt = (snapshot: WindowSnapshot) =>
  Object.values(snapshot.intents).find((i) => i.id.startsWith(inspectPrefix));
