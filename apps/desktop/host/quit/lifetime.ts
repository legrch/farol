import { fstatSync, writeSync } from "node:fs";
import { Socket } from "node:net";

/** The desktop writes Quit frames to 7 and reads the launcher's lifetime on 8. */
export const LAUNCHER_PIPE = 7;
export const LAUNCHER_LIFELINE = 8;

function launcherPipe(fd: number): boolean {
  try {
    return (
      process.platform === "darwin" &&
      process.env.FAROL_DESKTOP_LIFETIME === "1" &&
      fstatSync(fd).isFIFO()
    );
  } catch {
    return false;
  }
}

/** Says whether the launcher started this desktop and listens on its pipe. */
export function launcherListens(): boolean {
  return launcherPipe(LAUNCHER_PIPE);
}

/** A libuv pipe can be unreferenced. A blocking fs read could hold up exit. */
export function watchLauncher(gone: () => void): (() => void) | null {
  const enabled = process.env.FAROL_DESKTOP_LIFELINE === "1";
  delete process.env.FAROL_DESKTOP_LIFELINE;
  if (!enabled || !launcherPipe(LAUNCHER_LIFELINE)) return null;
  let pipe: Socket;
  try {
    pipe = new Socket({
      fd: LAUNCHER_LIFELINE,
      readable: true,
      writable: false,
    });
  } catch {
    return null;
  }
  let closed = false;
  const stop = () => {
    closed = true;
    pipe.destroy();
  };
  const lost = () => {
    if (closed) return;
    stop();
    gone();
  };
  pipe.once("end", lost);
  pipe.once("error", lost);
  pipe.unref();
  pipe.resume(); // Drop any bytes. Only EOF or a read error means loss.
  return stop;
}

/** The exact launcher announcement of a drained Quit (Go `quitFrame`). */
export const DRAINED_QUIT_FRAME =
  '{"schema":"farol.desktop-quit/1","drained":true}\n';

/** The exact announcement of an exit whose Quit is not confirmed (Go
 * `unconfirmedQuitFrame`). */
export const UNCONFIRMED_QUIT_FRAME =
  '{"schema":"farol.desktop-quit/1","drained":false}\n';

/** Tells the launcher that the desktop now ends itself, just before that. If
 * the process then hangs in Electron's exit teardown, the launcher, which owns
 * the unreaped child, ends it after a short grace. Only a drained Quit ended
 * that way counts as a clean exit. Without the launcher's pipe nothing is sent
 * and nothing changes. */
export function announceQuit(
  drained: boolean,
  write: (fd: number, frame: string) => void = (fd, frame) => {
    writeSync(fd, frame);
  },
): boolean {
  try {
    if (!launcherListens()) return false;
    write(LAUNCHER_PIPE, drained ? DRAINED_QUIT_FRAME : UNCONFIRMED_QUIT_FRAME);
    return true;
  } catch {
    return false;
  }
}
