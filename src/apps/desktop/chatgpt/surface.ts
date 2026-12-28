import type { WebContents } from "electron";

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
