import type { QuitTerminal } from "./terminal";

// Force Quit: the owner's way to end Farol now when a drain is taking too
// long. It is the same outcome as a Force Quit from the Dock: no receipt is
// written and the run marker stays, so the next start treats the stop as
// unconfirmed and checks anything still running. It never claims a drain. It
// shares the terminal flush with the drained hard exit.

type ForceQuitPorts = Readonly<{ terminal: Pick<QuitTerminal, "run"> }>;

/** The progress window latches the first press. */
export function createForceQuit(ports: ForceQuitPorts): () => void {
  return () => ports.terminal.run("force");
}
