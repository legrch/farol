import { session, type Session, type WebContents } from "electron";
import {
  ROUTE_OPEN_DEADLINE_MS,
  createOrdinaryReady,
  hideAfterOpenTimeout,
  type OpenStepRace,
} from "../../../../apps/desktop/chat/open";
import { isChatGptPage } from "../../../../apps/desktop/chat/policy";
import { monotonicNow } from "./clock";
import { gateRoutePage } from "./gate";
import type { LiveRoute } from "./live";
import {
  protectsManualMessages,
  remoteWebPreferences,
  routePartition,
} from "./options";
import { allowedChatGptPageUrl } from "./policy";
import { collapseChatGptSidebarScript } from "./scripts";
import type { SignIn } from "./signin";
import {
  createWindowSurface,
  type ChatGptOpenResult,
  type ChatGptRouteSurface,
} from "./surface";

export type OpeningPorts = Readonly<{
  live: LiveRoute;
  entryUrl: () => string;
  title: () => string;
  signIn: Pick<SignIn, "closing" | "closed">;
  activity: Readonly<{ running: () => boolean | null; stop: () => void }>;
  // Hardens the session once, the first time the route opens in it.
  useSession: (routeSession: Session) => void;
  // Makes the new surface the route's own and hardens its page.
  adopt: (candidate: ChatGptRouteSurface) => void;
  unresponsive: (candidate: ChatGptRouteSurface, value: boolean) => void;
  // Forgets a closed surface. Says whether it was the route's own.
  release: (candidate: ChatGptRouteSurface) => boolean;
  captureConversation: (contents: WebContents) => string | null;
  retainedConversation: () => string | null;
  awaitStep: OpenStepRace<ChatGptRouteSurface>;
  // A gate that failed on the route's own page takes the page away.
  blockUnsafe: (contents: WebContents) => void;
  opened: () => void;
  failed: (candidate: ChatGptRouteSurface) => void;
}>;

/** Makes the route's window and loads its first page, hidden or revealed. */
export async function openRouteWindow(
  ports: OpeningPorts,
  reveal: boolean,
): Promise<ChatGptOpenResult> {
  const { live } = ports;
  const { options } = live;
  const parent = options.parent();
  const restoreParent = parent?.isVisible() ?? false;
  ports.useSession(
    session.fromPartition(routePartition(options), { cache: true }),
  );
  const page = {
    title: ports.title(),
    webPreferences: remoteWebPreferences(options),
  };
  const candidate = options.surfaceFactory
    ? options.surfaceFactory(page)
    : createWindowSurface(page, () => options.windowPresentation);
  ports.adopt(candidate);
  watchSurface(ports, candidate, () => {
    if (restoreParent && parent && !parent.isDestroyed()) {
      parent.show();
      parent.focus();
    }
  });

  if (reveal && !protectsManualMessages(options)) {
    candidate.reveal();
    candidate.focus();
  }
  // An ordinary browser can observe a committed DOM while slow subresources
  // still keep loadURL pending. Protected task surfaces keep their full-load
  // gate; this milestone neither admits submission nor authenticates a page.
  const { ready, release } = createOrdinaryReady(candidate.webContents, {
    protectedSurface: () => protectsManualMessages(options),
    owned: () => live.owns(candidate.webContents),
    advanced: () => true,
    loadFailed: live.loadFailed,
    awaitingCommit: live.awaitingCommit,
    allowedUrl: () =>
      allowedChatGptPageUrl(candidate.webContents.getURL(), options.e2eOrigin),
  });
  const deadline = monotonicNow() + ROUTE_OPEN_DEADLINE_MS;
  const unreachable = { status: "unreachable" } as const;
  // The document ended in an error, or another one is on its way.
  const documentLost = (): boolean => {
    if (!live.loadFailed() && !live.awaitingCommit()) return false;
    if (protectsManualMessages(options)) candidate.hide();
    return true;
  };
  try {
    const navigation = candidate.loadURL(ports.entryUrl());
    await ports.awaitStep(
      candidate,
      ready ? Promise.race([navigation, ready]) : navigation,
      deadline,
    );
    if (documentLost()) return unreachable;
    const gate = await ports.awaitStep(
      candidate,
      gateRoutePage(live, candidate.webContents),
      deadline,
    );
    if (gate === "stale") return unreachable;
    if (gate === "failed") {
      ports.blockUnsafe(candidate.webContents);
      return unreachable;
    }
    if (documentLost()) return unreachable;
    ports.opened();
    if (
      !protectsManualMessages(options) &&
      options.collapseSidebarByDefault &&
      isChatGptPage(candidate.webContents.getURL(), options.homeUrl)
    ) {
      void candidate.webContents
        .executeJavaScript(collapseChatGptSidebarScript(), true)
        .catch(() => undefined);
    }
    if (reveal && protectsManualMessages(options)) {
      candidate.reveal();
      candidate.focus();
    }
    return { status: "opened" };
  } catch (error) {
    ports.failed(candidate);
    hideAfterOpenTimeout(error, candidate, protectsManualMessages(options));
    return unreachable;
  } finally {
    release();
  }
}

// Follows one surface to its end: what it was showing, the sign-in that ends
// with it, and the window the owner goes back to.
function watchSurface(
  ports: OpeningPorts,
  candidate: ChatGptRouteSurface,
  restoreParent: () => void,
): void {
  const { live, activity, signIn } = ports;
  const { options } = live;
  candidate.webContents.on("unresponsive", () =>
    ports.unresponsive(candidate, true),
  );
  candidate.webContents.on("responsive", () =>
    ports.unresponsive(candidate, false),
  );
  let conversationUrl: string | null = null;
  let taskRunning = false;
  candidate.onPageTitleUpdated((event) => {
    event.preventDefault();
    candidate.setTitle(ports.title());
  });
  candidate.onClosing(() => {
    conversationUrl = ports.captureConversation(candidate.webContents);
    taskRunning = activity.running() === true;
    activity.stop();
    signIn.closing();
  });
  candidate.onClosed(() => {
    activity.stop();
    if (ports.release(candidate)) signIn.closed();
    if (!live.disposing()) {
      // A page that is no conversation says nothing about the one the route
      // had, which stays.
      options.onClosed?.(
        conversationUrl ?? ports.retainedConversation(),
        taskRunning,
      );
    }
    setTimeout(() => {
      if (
        !live.disposing() &&
        candidate.kind === "window" &&
        options.windowPresentation === undefined
      )
        restoreParent();
    }, 100);
  });
}
