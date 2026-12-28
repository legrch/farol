import { BrowserWindow, type WebContents } from "electron";
import {
  resolveChatGptWindowPresentation,
  type ChatGptWindowPresentation,
} from "../../../../apps/desktop/chat/policy";

// The browser surface a route drives: a window of its own or a view inside the
// main window, behind the same few operations.

export type ChatGptOpenResult = Readonly<{
  status: "opened" | "unreachable";
}>;

export type ChatGptRouteSurface = Readonly<{
  kind: "window" | "embedded";
  webContents: WebContents;
  isDestroyed: () => boolean;
  loadURL: (url: string) => Promise<void>;
  hide: () => void;
  reveal: () => void;
  focus: () => void;
  setTitle: (title: string) => void;
  destroy: () => void;
  onPageTitleUpdated: (
    listener: (event: { preventDefault: () => void }) => void,
  ) => void;
  onClosing: (listener: () => void) => void;
  onClosed: (listener: () => void) => void;
  // A real close (fires "close" then "closed", so a caller gets one last
  // chance to read page state before the surface is gone), as opposed to
  // `destroy`'s immediate teardown. Optional: only a real window (not an
  // embedded task view) can offer it, and only the sign-in flow needs it.
  close?: () => void;
}>;

export type ChatGptRouteSurfaceFactory = (input: {
  title: string;
  webPreferences: Electron.WebPreferences;
}) => ChatGptRouteSurface;

/** A window of its own, where the shell embeds none. `presentation` is asked
 * each time the window is to be shown. */
export function createWindowSurface(
  {
    title,
    webPreferences,
  }: Readonly<{ title: string; webPreferences: Electron.WebPreferences }>,
  presentation: () => ChatGptWindowPresentation | undefined,
): ChatGptRouteSurface {
  const requested = { width: 1080, height: 760 } as const;
  const initial = resolveChatGptWindowPresentation(presentation(), requested);
  const candidate = new BrowserWindow({
    title,
    frame: true,
    titleBarStyle: "default",
    width: requested.width,
    height: requested.height,
    ...(initial.bounds ?? {}),
    minWidth: 720,
    minHeight: 560,
    backgroundColor: "#111216",
    show: false,
    webPreferences,
  });
  return {
    kind: "window",
    webContents: candidate.webContents,
    isDestroyed: () => candidate.isDestroyed(),
    loadURL: (url) => candidate.loadURL(url),
    hide: () => candidate.hide(),
    reveal: () => {
      const shown = resolveChatGptWindowPresentation(presentation(), requested);
      if (shown.reveal === "remain-hidden") return;
      if (candidate.isMinimized()) candidate.restore();
      if (shown.reveal === "show-inactive") {
        candidate.setBounds(shown.bounds);
        candidate.showInactive();
        return;
      }
      candidate.show();
    },
    focus: () => {
      if (resolveChatGptWindowPresentation(presentation(), requested).focus) {
        candidate.focus();
      }
    },
    setTitle: (title) => candidate.setTitle(title),
    destroy: () => candidate.destroy(),
    close: () => candidate.close(),
    onPageTitleUpdated: (listener) => {
      candidate.on("page-title-updated", (event) => listener(event));
    },
    onClosing: (listener) => {
      candidate.on("close", listener);
    },
    onClosed: (listener) => {
      candidate.on("closed", listener);
    },
  };
}
