import {
  ROUTE_OPEN_DEADLINE_MS,
  createOrdinaryReady,
  decideRetryAfterJoin,
  decideRetryFailedOpen,
  temporaryChatUrl,
  type OpenStepRace,
} from "./open";
import { raceDeadline } from "../../host/deadline";
import { monotonicClock, monotonicNow } from "../clock";
import type { LiveRoute } from "../surface/live";
import { protectsManualMessages } from "../options";
import { allowedChatGptPageUrl } from "../policy";
import { composerHoldsContentProbe } from "../scripts";
import type {
  ChatGptOpenResult,
  ChatGptRouteSurface,
} from "../surface/surface";

// Ordinary browser navigation in the window the route already has. It preserves
// Chromium's Back/Forward stack and never submits, retries a task, or edits a
// retained provider message.

export type HistoryState = Readonly<{ back: boolean; forward: boolean }>;

export function navigationHistory(live: LiveRoute): HistoryState {
  const current = live.surface();
  if (!current || current.isDestroyed()) return { back: false, forward: false };
  const history = current.webContents.navigationHistory;
  return {
    back: history?.canGoBack() ?? false,
    forward: history?.canGoForward() ?? false,
  };
}

export function travelHistory(live: LiveRoute, direction: -1 | 1): boolean {
  const current = live.surface();
  if (!current || current.isDestroyed()) return false;
  const history = current.webContents.navigationHistory;
  if (
    !history ||
    !(direction === -1 ? history.canGoBack() : history.canGoForward())
  )
    return false;
  if (direction === -1) history.goBack();
  else history.goForward();
  return true;
}

/** Loads one address in the window the route has, and proves the document. */
export async function navigateDocument(
  live: LiveRoute,
  awaitStep: OpenStepRace<ChatGptRouteSurface>,
  current: ChatGptRouteSurface,
  url: string,
  deadline: number,
): Promise<void> {
  const { options } = live;
  const beforeDocument = live.physicalGeneration();
  let readyDocument: number | null = null;
  // The same ordinary-browser milestone used by initial opening also applies
  // here. Slow subresources must not turn a usable new document into a timeout.
  // An event from the retained document cannot complete this navigation.
  const { ready, release } = createOrdinaryReady(current.webContents, {
    protectedSurface: () => protectsManualMessages(options),
    owned: () => live.owns(current.webContents),
    advanced: () => live.physicalGeneration() > beforeDocument,
    loadFailed: live.loadFailed,
    awaitingCommit: live.awaitingCommit,
    allowedUrl: () =>
      allowedChatGptPageUrl(current.webContents.getURL(), options.e2eOrigin),
    onReady: () => {
      readyDocument = live.physicalGeneration();
    },
  });
  try {
    const navigation = current.loadURL(url);
    await awaitStep(
      current,
      ready ? Promise.race([navigation, ready]) : navigation,
      deadline,
    );
    if (
      live.surface() !== current ||
      current.isDestroyed() ||
      live.loadFailed() ||
      live.awaitingCommit() ||
      (readyDocument !== null && readyDocument !== live.physicalGeneration())
    )
      throw new Error("ChatGPT document changed");
  } finally {
    release();
  }
}

type NewChatPorts = Readonly<{
  taskInFlight: () => boolean;
  open: () => Promise<ChatGptOpenResult>;
  navigate: (
    current: ChatGptRouteSurface,
    url: string,
    deadline: number,
  ) => Promise<void>;
}>;

export function openTemporaryChat(
  live: LiveRoute,
  ports: NewChatPorts,
): Promise<ChatGptOpenResult> {
  return openChat(live, ports, temporaryChatUrl(live.options.homeUrl));
}

/** A new ordinary chat: the home address, loaded anew. */
export function openOrdinaryChat(
  live: LiveRoute,
  ports: NewChatPorts,
): Promise<ChatGptOpenResult> {
  return openChat(live, ports, live.options.homeUrl);
}

async function openChat(
  live: LiveRoute,
  ports: NewChatPorts,
  url: string,
): Promise<ChatGptOpenResult> {
  if (ports.taskInFlight() || (await ports.open()).status !== "opened")
    return { status: "unreachable" };
  const current = live.surface();
  if (!current || current.isDestroyed()) return { status: "unreachable" };
  try {
    await ports.navigate(current, url, monotonicNow() + ROUTE_OPEN_DEADLINE_MS);
    live.options.onNavigationHistoryChanged?.(navigationHistory(live));
    return { status: "opened" };
  } catch {
    return { status: "unreachable" };
  }
}

/** Whether the current composer holds text or an attachment (or cannot be
 * read as empty). Read-only; Ping asks it before it navigates,
 * so that an unsent draft is never left behind. */
export async function composerHoldsContent(
  live: LiveRoute,
  open: () => Promise<ChatGptOpenResult>,
  appName: string,
): Promise<boolean> {
  // Fail closed here too: a route that is not open, or a window that is gone,
  // cannot prove an empty composer, and the navigation that follows could
  // otherwise drop a draft.
  if ((await open()).status !== "opened") return true;
  const surface = live.surface();
  if (!surface || surface.isDestroyed()) return true;
  try {
    const answer = await raceDeadline<unknown, null>(
      surface.webContents.executeJavaScript(
        composerHoldsContentProbe(appName),
        false,
      ),
      monotonicNow() + 5_000,
      monotonicClock,
      () => null,
    );
    // Fail closed: only an explicit "clean" answer lets the check navigate. A
    // timeout, script error or unrecognized answer counts as a draft, so the
    // owner's text is never left behind.
    return answer !== "clean";
  } catch {
    return true;
  }
}

/** A failed navigation leaves a retained surface that open() deliberately
 * refuses. An explicit owner retry may discard only that failed surface; it
 * never repeats a model submission or resets a successful conversation. */
export async function retryFailedOpen(
  ports: Readonly<{
    held: () => Readonly<{
      taskInFlight: boolean;
      signInMode: boolean;
    }>;
    opening: () => Promise<ChatGptOpenResult> | null;
    failedSurface: () => boolean;
    discard: () => void;
    open: () => Promise<ChatGptOpenResult>;
  }>,
): Promise<ChatGptOpenResult> {
  const joined = ports.opening();
  const plan = decideRetryFailedOpen({
    ...ports.held(),
    opening: joined !== null,
    failedSurface: ports.failedSurface(),
  });
  if (plan === "refuse") return { status: "unreachable" };
  if (plan === "join" && joined) {
    // Join the original cold preload. A navigation request is not a failed page
    // retry, and must not create another surface or repeat its load.
    const opened = await joined;
    if (decideRetryAfterJoin(opened.status, ports.held()) === "refuse")
      return { status: "unreachable" };
    return ports.open();
  }
  if (plan === "discard-failed") ports.discard();
  return ports.open();
}
