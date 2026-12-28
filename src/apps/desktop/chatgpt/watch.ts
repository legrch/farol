import type { WebContents } from "electron";
import {
  createActivityWatch,
  type ActivityWatch,
} from "../../../../apps/desktop/chat/activity";
import {
  createReadinessObserver,
  createTaskScriptRunner,
  type ReadinessObserver,
  type SignInStatusReason,
  type TaskScriptRunner,
} from "../../../../apps/desktop/chat/observe";
import {
  createOpenStepRace,
  type OpenStepRace,
} from "../../../../apps/desktop/chat/open";
import { monotonicClock } from "./clock";
import type { LiveRoute } from "./live";
import { protectsManualMessages } from "./options";
import type { ChatGptPageObservation } from "./policy";
import { activityProbe } from "./scripts";
import type { ChatGptRouteSurface } from "./surface";

// The route's readers of its page, each over the same live window.

/** Polls whether the page is running a task. */
export function watchActivity(
  live: LiveRoute,
  updateAdmitted: () => boolean,
  reportConversation: (contents: WebContents) => void,
): ActivityWatch<WebContents> {
  return createActivityWatch<WebContents>({
    timers: {
      every: (callback, ms) => {
        const timer = setInterval(callback, ms);
        timer.unref?.();
        return () => clearInterval(timer);
      },
      after: (callback, ms) => {
        const timer = setTimeout(callback, ms);
        timer.unref?.();
        return () => clearTimeout(timer);
      },
    },
    page: {
      isDestroyed: (contents) => contents.isDestroyed(),
      probe: (contents) => contents.executeJavaScript(activityProbe, true),
    },
    route: { updateAdmitted, loaded: live.loaded },
    report: {
      activity: (state) => live.options.onTaskActivityChanged?.(state),
      conversation: reportConversation,
    },
  });
}

/** Reads whether the page is signed in and ready. */
export function observeReadiness(
  live: LiveRoute,
  blocked: () => boolean,
  diagnose: (
    reason: SignInStatusReason,
    pageState: ChatGptPageObservation["state"] | null,
  ) => void,
): ReadinessObserver<ChatGptRouteSurface> {
  return createReadinessObserver<ChatGptRouteSurface>({
    route: {
      surface: live.surface,
      documentGeneration: live.documentGeneration,
      loaded: live.loaded,
      awaitingCommit: live.awaitingCommit,
      disposing: live.disposing,
      blocked,
    },
    e2eOrigin: () => live.options.e2eOrigin,
    clock: monotonicClock,
    diagnose,
  });
}

/** Hands a turn's script to the exact document the turn is bound to. */
export function runScripts(
  live: LiveRoute,
  observationGeneration: () => number,
): TaskScriptRunner<WebContents> {
  return createTaskScriptRunner<WebContents>({
    route: {
      surface: live.surface,
      disposing: live.disposing,
      observationGeneration,
      physicalDocumentGeneration: live.physicalGeneration,
      documentLoadFailed: live.loadFailed,
      documentAwaitingCommit: live.awaitingCommit,
    },
    clock: monotonicClock,
  });
}

/** Bounds each step of an opening; a protected surface that hangs is destroyed. */
export function boundOpenSteps(
  live: LiveRoute,
  leaveSignIn: () => void,
): OpenStepRace<ChatGptRouteSurface> {
  return createOpenStepRace<ChatGptRouteSurface>({
    ...monotonicClock,
    owned: (candidate) => live.surface() === candidate,
    protectedSurface: () => protectsManualMessages(live.options),
    leaveSignIn,
  });
}
