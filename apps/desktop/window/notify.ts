import type { BrowserWindow } from "electron";
import { channels } from "../../../src/pkg/ipc/channels";

/** Tells the renderer to read the settings again, if a window is there. */
export function configurationNotice(
  window: () => BrowserWindow | null,
): () => void {
  return () => {
    const current = window();
    if (current && !current.isDestroyed())
      current.webContents.send(channels.configurationChanged);
  };
}
