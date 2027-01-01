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
export function watchLauncher(
  gone: () => void,
  receive?: (bytes: Uint8Array) => void,
): (() => void) | null {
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
  if (receive) pipe.on("data", receive);
  pipe.resume();
  return stop;
}

/** The exact launcher announcement of a drained Quit (Go `quitFrame`). */
export const DRAINED_QUIT_FRAME =
  '{"schema":"farol.desktop-quit/1","drained":true}\n';

export const RESTART_QUIT_FRAME =
  '{"schema":"farol.desktop-quit/1","drained":true,"restart":true}\n';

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
  write: (fd: number, frame: string) => void = writeSync,
  restart = false,
): boolean {
  const frame =
    drained && restart
      ? RESTART_QUIT_FRAME
      : drained
        ? DRAINED_QUIT_FRAME
        : UNCONFIRMED_QUIT_FRAME;
  return sendFrame(frame, write);
}

export function sendFrame(
  frame: string,
  write: (fd: number, frame: string) => void = writeSync,
): boolean {
  try {
    if (!launcherListens()) return false;
    write(LAUNCHER_PIPE, frame);
    return true;
  } catch {
    return false;
  }
}
