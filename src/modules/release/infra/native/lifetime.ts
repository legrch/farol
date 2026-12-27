import { fstatSync, writeSync } from "node:fs";

/** Where the launcher puts its two private pipes, the one to write first. */
const PIPES = [7, 8] as const;

/**
 * The launcher's pipes, if this process inherited them. The engine takes them
 * over: it has the launcher keep an installer helper alive past this process,
 * and reads the answers. This process only announces its Quit on the first.
 */
export function desktopLifetimePipes(): typeof PIPES | undefined {
  try {
    return process.platform === "darwin" &&
      process.env.FAROL_DESKTOP_LIFETIME === "1" &&
      PIPES.every((descriptor) => fstatSync(descriptor).isFIFO())
      ? PIPES
      : undefined;
  } catch {
    return undefined;
  }
}

/** The exact launcher announcement of a drained Quit (Go `quitFrame`). */
export const DRAINED_QUIT_FRAME =
  '{"schema":"farol.desktop-quit/1","drained":true}\n';

/** Tells the launcher that this Quit drained, just before `app.exit`. If the
 * process then hangs in Electron's exit teardown, the launcher, which owns
 * the unreaped child, ends it after a short grace. Without its pipes nothing is
 * sent and nothing changes. */
export function announceDrainedQuit(
  write: (fd: number, frame: string) => void = (fd, frame) => {
    writeSync(fd, frame);
  },
): boolean {
  try {
    const pipes = desktopLifetimePipes();
    if (!pipes) return false;
    write(pipes[0], DRAINED_QUIT_FRAME);
    return true;
  } catch {
    return false;
  }
}
