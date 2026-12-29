import { installWait } from "./install";
import { isChatGptPage } from "../surface/policy";
import type { ChatGptSignInBlockedDiagnostic } from "../profile/signin";
import {
  SIGN_IN_RETURN_SENTINEL,
  collapseChatGptSidebarScript,
  signInBannerScript,
} from "../scripts";

type FrameIdentity = Readonly<{
  processId: number;
  routingId: number;
}>;

type ConsoleMessage = Readonly<{
  message: string;
  frame: (FrameIdentity & Readonly<{ url: string }>) | null | undefined;
}>;

// The part of an Electron `WebContents` the readiness listeners use.
// Structural, so a test can lend a fake that emits the events by hand.
export type ReadinessContents = Readonly<{
  getURL: () => string;
  mainFrame: FrameIdentity;
  executeJavaScript: (script: string, gesture?: boolean) => Promise<unknown>;
  on(
    event: "did-redirect-navigation",
    listener: (
      event: unknown,
      url: string,
      inPlace: boolean,
      isMainFrame: boolean,
    ) => void,
  ): unknown;
  on(
    event: "did-start-navigation",
    listener: (
      event: unknown,
      url: string,
      inPlace: boolean,
      isMainFrame: boolean,
    ) => void,
  ): unknown;
  on(event: "did-stop-loading", listener: () => void): unknown;
  on(
    event: "did-navigate",
    listener: (event: unknown, url: string) => void,
  ): unknown;
  on(
    event: "did-fail-load",
    listener: (
      event: unknown,
      code: number,
      description: string,
      url: string,
      isMainFrame: boolean,
    ) => void,
  ): unknown;
  on(
    event: "did-navigate-in-page",
    listener: (event: unknown, url: string, isMainFrame: boolean) => void,
  ): unknown;
  on(
    event: "dom-ready" | "did-finish-load" | "render-process-gone",
    listener: () => void,
  ): unknown;
  on(
    event: "console-message",
    listener: (details: ConsoleMessage) => void,
  ): unknown;
}>;

export type ReadinessLoad = "failed" | "loaded";

// The route's fields, read and written one at a time.
type ReadinessRouteState = Readonly<{
  load: () => ReadinessLoad;
  setLoad: (load: ReadinessLoad) => void;
  loadFailed: () => boolean;
  setLoadFailed: (failed: boolean) => void;
  awaitingCommit: () => boolean;
  setAwaitingCommit: (awaiting: boolean) => void;
  // `routeDocumentGeneration += 1`.
  advanceDocument: () => void;
  // `chatPhysicalDocumentGeneration += 1`.
  advancePhysicalDocument: () => void;
}>;

// The route's own window, which may be absent: each call is a no-op then.
type ReadinessSurface = Readonly<{
  hide: () => void;
  reveal: () => void;
  isWindow: () => boolean;
}>;

// Read when the original code read them.
type ReadinessOptions = Readonly<{
  // Protected task surface: no ordinary-browser readiness, no manual messages.
  requireApp: () => boolean;
  collapseSidebar: () => boolean;
  homeUrl: () => string;
  signInMode: () => boolean;
  title: () => string;
  // Someone listens for task activity.
  observesTaskActivity: () => boolean;
}>;

type ReadinessEvents = Readonly<{
  loadState: (state: "loading" | "loaded" | "failed") => void;
  conversationUrl: () => void;
  blocked: (diagnostic: ChatGptSignInBlockedDiagnostic) => void;
  signInReturn: () => void;
  // Another document took the page's place.
  committed: () => void;
  // The page's process is gone.
  crashed: () => void;
  // The page died while the task was running: the outcome is unknown.
  taskOutcomeUnknown: () => void;
}>;

type ReadinessGate = Readonly<{
  install: () => Promise<"installed" | "failed" | "stale">;
  // The gate could not be installed: the manual surface is made unusable.
  blockUnsafe: () => void;
}>;

type ReadinessActivity = Readonly<{
  start: () => void;
  running: () => boolean | null;
  stop: () => void;
}>;

export type RouteReadinessPorts = Readonly<{
  allowed: (url: string) => boolean;
  // The route still owns these contents.
  owns: () => boolean;
  state: ReadinessRouteState;
  surface: ReadinessSurface;
  options: ReadinessOptions;
  events: ReadinessEvents;
  gate: ReadinessGate;
  activity: ReadinessActivity;
}>;

/**
 * Registers the readiness, load-state and submission-gate listeners on the
 * route's contents, in this order: redirect, navigate, dom-ready, start,
 * fail, finish, console, in-page navigation, renderer gone, stopped. A full navigation
 * waits for its commit; a failure or a cancelled earlier navigation never
 * describes the successor's document; the submission gate is installed before
 * a finished load is trusted, and a gate that fails blocks the surface. An
 * in-page change that supersedes a pending install hands the finished load to
 * its replacement: only that latest install's success completes it, once.
 */
export function trackRouteReadiness(
  contents: ReadinessContents,
  ports: RouteReadinessPorts,
): void {
  const { allowed, owns, state, surface, options, events, gate, activity } =
    ports;
  let currentNavigationUrl: string | null = null;
  // The full navigation being followed. An in-page change moves the current
  // URL but never this one, so a late failure of the followed navigation still
  // ends the wait that a replacement install would otherwise claim.
  let followedNavigationUrl: string | null = null;
  // What the page was before the navigation now awaited, which a navigation
  // that brings no document leaves it as.
  let before: Readonly<{ load: ReadinessLoad; failed: boolean }> | null = null;
  const wait = installWait();
  const trackNavigationUrl = (
    _event: unknown,
    url: string,
    _inPlace: boolean,
    isMainFrame: boolean,
  ) => {
    if (isMainFrame && owns() && allowed(url)) {
      currentNavigationUrl = url;
      followedNavigationUrl = url;
    }
  };
  contents.on("did-redirect-navigation", trackNavigationUrl);
  contents.on("did-navigate", (_event, url) => {
    if (
      !owns() ||
      !allowed(url) ||
      (currentNavigationUrl !== null && url !== currentNavigationUrl)
    )
      return;
    currentNavigationUrl = url;
    followedNavigationUrl = url;
    before = null;
    events.committed();
    // Electron emits did-navigate only for a committed non-error page.
    // Its commit supersedes failures from an earlier same-URL navigation.
    state.setLoadFailed(false);
    state.setAwaitingCommit(false);
  });
  contents.on("dom-ready", () => {
    // Ordinary browser readiness belongs to every committed document, not
    // just the initial loadURL promise. This permits a read of the current
    // DOM while slow subresources load; it never authorizes submission.
    if (
      options.requireApp() ||
      !owns() ||
      state.loadFailed() ||
      state.awaitingCommit() ||
      !allowed(contents.getURL()) ||
      state.load() === "loaded"
    )
      return;
    state.setLoad("loaded");
    events.loadState("loaded");
    events.conversationUrl();
  });
  contents.on("did-start-navigation", (_event, url, inPlace, isMainFrame) => {
    if (!isMainFrame || !owns()) return;
    // A navigation the policy refuses (will-navigate/will-redirect)
    // never finishes and the current page stays: it must not leave
    // the route believing that page failed. A refused navigation
    // that commits or fails anyway is caught by did-navigate and
    // did-fail-load.
    if (!allowed(url)) return;
    if (!inPlace) {
      currentNavigationUrl = url;
      followedNavigationUrl = url;
      if (!state.awaitingCommit())
        before = { load: state.load(), failed: state.loadFailed() };
      state.setAwaitingCommit(true);
      wait.end();
    }
    state.advanceDocument();
    if (!inPlace) state.advancePhysicalDocument();
    if (!inPlace) state.setLoadFailed(false);
    if (!inPlace && options.requireApp()) {
      surface.hide();
    }
    state.setLoad(inPlace ? "loaded" : "failed");
    events.loadState(inPlace ? "loaded" : "loading");
  });
  contents.on(
    "did-fail-load",
    (_event, code, _description, url, isMainFrame) => {
      if (isMainFrame && owns()) {
        // Cancellation does not describe the successor's document. This
        // grants no readiness: a full navigation still needs its commit.
        if (code === -3) return;
        // A cancelled earlier auth navigation can fail after its successor
        // has begun. It must not poison that successor's readiness.
        if (followedNavigationUrl !== null && url !== followedNavigationUrl)
          return;
        wait.end();
        before = null;
        state.advanceDocument();
        state.setLoadFailed(true);
        state.setLoad("failed");
        events.loadState("failed");
        events.blocked({ kind: "load-failed", code });
      }
    },
  );
  // The finished load whose submission gate is not yet known to be installed.
  // An in-page change can supersede that install, and the latest install then
  // carries the same finished document to its conclusion, once.
  const concludeInstall = (
    id: number,
    installed: "installed" | "failed" | "stale",
  ) => {
    // Stale: a replacing install keeps the wait. Only the latest install may
    // act, on a failure as on a success.
    if (installed === "stale" || !wait.isLatest(id)) return;
    if (installed === "failed") {
      wait.end();
      gate.blockUnsafe();
      return;
    }
    if (!wait.claim(id)) return;
    if (state.loadFailed() || state.awaitingCommit()) return;
    completeLoad();
  };
  const completeLoad = () => {
    if (!owns()) return;
    if (
      options.collapseSidebar() &&
      isChatGptPage(contents.getURL(), options.homeUrl())
    ) {
      void contents
        .executeJavaScript(collapseChatGptSidebarScript(), true)
        .catch(() => undefined);
    }
    state.setLoad("loaded");
    events.loadState("loaded");
    events.conversationUrl();
    surface.reveal();
    if (options.observesTaskActivity()) {
      activity.start();
    }
    if (
      options.signInMode() &&
      surface.isWindow() &&
      isChatGptPage(contents.getURL(), options.homeUrl())
    ) {
      void contents
        .executeJavaScript(signInBannerScript(options.title()), true)
        .catch(() => undefined);
    }
  };
  contents.on("did-finish-load", () => {
    if (!owns()) return;
    if (state.loadFailed() || state.awaitingCommit()) return;
    const id = wait.begin(true);
    void gate.install().then((installed) => concludeInstall(id, installed));
  });
  contents.on("console-message", (details) => {
    // Only the page's own top-level frame may send the return signal: an
    // embedded frame of another origin on a ChatGPT page must not be able
    // to close the sign-in window.
    const frame = details.frame;
    if (
      options.signInMode() &&
      details.message === SIGN_IN_RETURN_SENTINEL &&
      frame !== null &&
      frame !== undefined &&
      frame.processId === contents.mainFrame.processId &&
      frame.routingId === contents.mainFrame.routingId &&
      isChatGptPage(frame.url, options.homeUrl()) &&
      owns()
    ) {
      events.signInReturn();
    }
  });
  contents.on("did-navigate-in-page", (_event, _url, isMainFrame) => {
    if (!isMainFrame || !owns()) return;
    if (!state.awaitingCommit()) currentNavigationUrl = _url;
    state.advanceDocument();
    events.loadState(state.load());
    events.conversationUrl();
    const id = wait.begin(false);
    void gate.install().then((installed) => concludeInstall(id, installed));
  });
  contents.on("render-process-gone", () => {
    if (!owns()) return;
    wait.end();
    before = null;
    events.crashed();
    if (activity.running() === true) {
      events.taskOutcomeUnknown();
    }
    activity.stop();
    state.advancePhysicalDocument();
    state.advanceDocument();
    state.setLoad("failed");
    events.loadState("failed");
    surface.hide();
  });
  // A navigation that ends with no new document and no failure (a download, a
  // refused redirect) leaves the old page as it was.
  contents.on("did-stop-loading", () => {
    if (
      options.requireApp() ||
      !owns() ||
      !state.awaitingCommit() ||
      before === null
    )
      return;
    const { load, failed } = before;
    before = null;
    state.setAwaitingCommit(false);
    state.setLoadFailed(failed);
    state.setLoad(load);
    events.loadState(load);
  });
}
