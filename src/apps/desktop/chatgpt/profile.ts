import { setTimeout as delay } from "node:timers/promises";
import type { InstantProfilePorts } from "../../../../apps/desktop/chat/instant";
import type { TaskScriptRunner } from "../../../../apps/desktop/chat/observe";
import { ROUTE_OPEN_DEADLINE_MS } from "../../../../apps/desktop/chat/open";
import type { WebContents } from "electron";
import { monotonicNow } from "./clock";
import type { LiveRoute } from "./live";
import type { ChatGptRouteSurface } from "./surface";

/** The route's side of a profile preparation: one page script at a time, fenced
 * by the route; one navigation; plain facts about the document. */
export function profilePorts(
  live: LiveRoute,
  route: Readonly<{
    observationGeneration: () => number;
    runScript: TaskScriptRunner<WebContents>;
    navigate: (
      candidate: ChatGptRouteSurface,
      url: string,
      deadline: number,
    ) => Promise<void>;
  }>,
  candidate: ChatGptRouteSurface,
  generation: number,
): InstantProfilePorts {
  const contents = candidate.webContents;
  return {
    execute: (script, gesture, deadline) =>
      route.runScript(contents, script, gesture, deadline, generation),
    navigate: (url, deadline) =>
      route.navigate(
        candidate,
        url,
        Math.min(deadline, monotonicNow() + ROUTE_OPEN_DEADLINE_MS),
      ),
    snapshot: () => ({
      surfaceCurrent: live.surface() === candidate && !candidate.isDestroyed(),
      disposing: live.disposing(),
      documentLoadFailed: live.loadFailed(),
      documentAwaitingCommit: live.awaitingCommit(),
      documentGeneration: live.documentGeneration(),
      physicalDocumentGeneration: live.physicalGeneration(),
      operationGeneration: route.observationGeneration(),
      // Read only when asked: a destroyed window or frame may throw.
      url: () => contents.getURL(),
      frame: () => {
        const frame = contents.mainFrame;
        return frame
          ? {
              identity: frame,
              isDestroyed: () => frame.isDestroyed(),
              url: () => frame.url,
            }
          : null;
      },
    }),
    now: monotonicNow,
    delay: (ms) => delay(ms),
    report: live.options.onProfilePreparationDiagnostic,
  };
}
