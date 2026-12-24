import { createHash } from "node:crypto";
import { BrowserWindow, screen, type Rectangle } from "electron";

import {
  atDeadline,
  type DeadlineClock,
} from "../../../src/pkg/deadline/deadline";

import {
  createQuitProgress,
  presentQuitProgress,
  reduceQuitProgress,
  type QuitProgressStage,
  type QuitProgressState,
  type QuitProgressView,
  QUIT_FORCE_GRACE_MS,
} from "./progress";

// One small window that says what Quit is still waiting for. It is strictly
// optional: nothing in the drain awaits it, closing it does not cancel Quit,
// and every callback after the attempt ends is ignored. Its one button, Force
// Quit, appears after a short grace period and runs the owner-supplied
// `onForce`; it never changes the drain itself. Electron's terminal exit
// destroys the window directly.

// Never keeps the process alive on its own.
const idleTimer: DeadlineClock["after"] = (callback, ms) => {
  const timer = setTimeout(callback, ms);
  timer.unref?.();
  return () => clearTimeout(timer);
};

export const QUIT_PROGRESS_DELAY_MS = 1_500;
export const QUIT_PANEL_SIZE = { width: 380, height: 270 } as const;
const SIZE = QUIT_PANEL_SIZE;
/** The button is a link to this address; the window intercepts it. */
export const QUIT_FORCE_URL = "farol-quit://force";

const CSS = [
  ":root{color-scheme:light dark}",
  "body{margin:0;padding:22px 24px;font:13px -apple-system,BlinkMacSystemFont,sans-serif;background:#faf9fc;color:#1d1b20;-webkit-user-select:none;cursor:default}",
  "@media (prefers-color-scheme:dark){body{background:#1f1e22;color:#ece9f0}}",
  "h1{font-size:15px;font-weight:600;margin:0 0 12px}",
  "ul{margin:0 0 14px;padding-left:18px}li{margin:3px 0}",
  "p{margin:0 0 14px;opacity:.7;font-size:12px}",
  "a.force{display:inline-block;padding:6px 14px;border-radius:6px;background:#b3261e;color:#fff;font-size:13px;font-weight:600;text-decoration:none;cursor:pointer}",
].join("");
const CSS_SHA256 = createHash("sha256").update(CSS).digest("base64");

function escape(text: string): string {
  return text.replace(
    /[&<>"']/gu,
    (c) =>
      ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[
        c
      ]!,
  );
}

export function quitProgressDocument(view: QuitProgressView): string {
  return [
    "<!doctype html><html><head><meta charset='utf-8'>",
    `<meta http-equiv='Content-Security-Policy' content="default-src 'none'; style-src 'sha256-${CSS_SHA256}'">`,
    `<title>${escape(view.title)}</title><style>${CSS}</style></head><body>`,
    `<h1>${escape(view.title)}</h1><ul>`,
    ...view.lines.map((line) => `<li>${escape(line)}</li>`),
    `</ul><p>${escape(view.footer)}</p>`,
    view.force
      ? `<a class='force' href='${QUIT_FORCE_URL}'>Force Quit</a>`
      : "",
    "</body></html>",
  ].join("");
}

export type QuitProgressWindowOptions = Readonly<{
  delayMs?: number;
  /** Runs once when the owner presses Force Quit. Must not throw or block. */
  onForce?: () => void;
  /** Hidden test launches never show it. */
  visible?: () => boolean;
  /** Bounds for test placement; the default centers on the active display. */
  placement?: () => Rectangle;
  now?: () => number;
}>;

export type QuitProgressWindow = Readonly<{
  observe(stage: QuitProgressStage): void;
  dispose(): void;
}>;

export function createQuitProgressWindow(
  options: QuitProgressWindowOptions,
): QuitProgressWindow {
  // Monotonic: a wall-clock change cannot make the Force Quit grace early or late.
  const now = options.now ?? (() => performance.now());
  let state: QuitProgressState = createQuitProgress();
  let startedAt: number | null = null;
  let lastDocument = "";
  let forced = false;
  let disposed = false;
  let panel: BrowserWindow | null = null;
  let showTimer: NodeJS.Timeout | undefined;
  let refreshTimer: NodeJS.Timeout | undefined;
  let cancelGrace: (() => void) | undefined;

  // A supplied placement policy that cannot select a display means no panel:
  // the optional window never falls back onto a display the policy excludes.
  const bounds = (): Rectangle | null => {
    if (options.placement) {
      try {
        return options.placement();
      } catch {
        return null;
      }
    }
    const area = screen.getDisplayNearestPoint(
      screen.getCursorScreenPoint(),
    ).workArea;
    return {
      x: Math.round(area.x + (area.width - SIZE.width) / 2),
      y: Math.round(area.y + (area.height - SIZE.height) / 3),
      ...SIZE,
    };
  };
  const render = () => {
    if (disposed || !panel || panel.isDestroyed() || startedAt === null) return;
    const view = presentQuitProgress(state, now() - startedAt);
    const document = quitProgressDocument(view);
    // An unchanged document is not reloaded: a reload could swallow a click.
    if (document === lastDocument) return;
    lastDocument = document;
    // The window starts non-focusable so it never takes focus by itself. A
    // window that cannot become key may not take a click, so it can once the
    // button is offered; showing it still does not activate it.
    if (view.force) {
      try {
        panel.setFocusable(true);
      } catch {
        // The button is best effort; Quit itself is unchanged.
      }
    }
    void panel.webContents
      .loadURL(`data:text/html;charset=utf-8,${encodeURIComponent(document)}`)
      .catch(() => undefined);
  };
  // Placement is checked again before the first show and whenever displays
  // change: a panel whose display went away is hidden, never moved onto a
  // display the policy excludes.
  const reconcile = (first: boolean) => {
    if (disposed || !panel || panel.isDestroyed()) return;
    try {
      const selected = bounds();
      if (!selected) {
        panel.hide();
        return;
      }
      panel.setBounds(selected);
      if (first || panel.isVisible()) panel.showInactive();
    } catch {
      try {
        panel.hide();
      } catch {
        // Terminal exit destroys the window anyway.
      }
    }
  };
  const onDisplays = () => reconcile(false);
  let watchingDisplays = false;
  const unwatchDisplays = () => {
    if (!watchingDisplays) return;
    watchingDisplays = false;
    try {
      screen.removeListener("display-removed", onDisplays);
      screen.removeListener("display-added", onDisplays);
      screen.removeListener("display-metrics-changed", onDisplays);
    } catch {
      // Nothing else depends on these listeners.
    }
  };
  const show = () => {
    if (disposed || panel || state.step === "exiting") return;
    try {
      if (options.visible && !options.visible()) return;
      const selected = bounds();
      if (!selected) return;
      panel = new BrowserWindow({
        ...selected,
        title: "Farol is quitting",
        show: false,
        resizable: false,
        maximizable: false,
        minimizable: false,
        fullscreenable: false,
        focusable: false,
        alwaysOnTop: true,
        titleBarStyle: "hiddenInset",
        backgroundColor: "#faf9fc",
        webPreferences: {
          sandbox: true,
          contextIsolation: true,
          nodeIntegration: false,
          devTools: false,
        },
      });
      panel.webContents.setWindowOpenHandler(() => ({ action: "deny" }));
      panel.webContents.on("will-navigate", (event) => {
        // Only this module's own data documents load here.
        if (event.url === QUIT_FORCE_URL) {
          event.preventDefault();
          // Offered only after the grace period; a stray address before that
          // changes nothing.
          if (!forced && !disposed && lastDocument.includes(QUIT_FORCE_URL)) {
            forced = true;
            try {
              options.onForce?.();
            } catch {
              // Force Quit's own failure cannot be reported by this window.
            }
          }
          return;
        }
        if (!event.url.startsWith("data:text/html")) event.preventDefault();
      });
      panel.once("closed", () => {
        panel = null;
        unwatchDisplays();
      });
      panel.once("ready-to-show", () => reconcile(true));
      screen.on("display-removed", onDisplays);
      screen.on("display-added", onDisplays);
      screen.on("display-metrics-changed", onDisplays);
      watchingDisplays = true;
      render();
      refreshTimer = setInterval(render, 1_000);
      // The button appears at the grace threshold itself, not at the next
      // one-second refresh after it: `render` asks the clock, so the clock has
      // to be there.
      cancelGrace = atDeadline(
        (startedAt ?? now()) + QUIT_FORCE_GRACE_MS,
        { now, after: idleTimer },
        render,
      );
      // Never keeps the process alive on its own.
      refreshTimer.unref?.();
    } catch {
      // A window that cannot open changes nothing about Quit.
      panel = null;
    }
  };

  return {
    observe(stage) {
      if (disposed) return;
      try {
        if (stage.stage === "drain-entered" && startedAt === null) {
          startedAt = now();
          showTimer = setTimeout(
            show,
            options.delayMs ?? QUIT_PROGRESS_DELAY_MS,
          );
          showTimer.unref?.();
        }
        state = reduceQuitProgress(state, stage);
        if (stage.stage === "exit-requested") clearTimeout(showTimer);
      } catch {
        // Observation can never change Quit.
      }
    },
    dispose() {
      if (disposed) return;
      disposed = true;
      unwatchDisplays();
      clearTimeout(showTimer);
      clearInterval(refreshTimer);
      cancelGrace?.();
      try {
        if (panel && !panel.isDestroyed()) panel.destroy();
      } catch {
        // Terminal exit destroys remaining windows anyway.
      }
      panel = null;
    },
  };
}
