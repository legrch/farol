import { fstatSync, writeSync } from "node:fs";

/** Where the launcher puts its one private pipe. */
export const LAUNCHER_PIPE = 7;

/** Says whether the launcher started this desktop and listens on its pipe. */
export function launcherListens(): boolean {
  try {
    return (
      process.platform === "darwin" &&
      process.env.FAROL_DESKTOP_LIFETIME === "1" &&
      fstatSync(LAUNCHER_PIPE).isFIFO()
    );
  } catch {
    return false;
  }
}

/** The exact launcher announcement of a drained Quit (Go `quitFrame`). */
export const DRAINED_QUIT_FRAME =
  '{"schema":"farol.desktop-quit/1","drained":true}\n';

/** Tells the launcher that this Quit drained, just before `app.exit`. If the
 * process then hangs in Electron's exit teardown, the launcher, which owns
 * the unreaped child, ends it after a short grace. Without its pipe nothing is
 * sent and nothing changes. */
export function announceDrainedQuit(
  write: (fd: number, frame: string) => void = (fd, frame) => {
    writeSync(fd, frame);
  },
): boolean {
  try {
    if (!launcherListens()) return false;
    write(LAUNCHER_PIPE, DRAINED_QUIT_FRAME);
    return true;
  } catch {
    return false;
  }
}
