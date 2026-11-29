import type { QuitTerminal } from "./terminal";

// Force Quit: the owner's way to end Farol now when a drain is taking too
// long. It is the same outcome as a Force Quit from the Dock: no receipt is
// written and the run marker stays, so the next start treats the stop as
// unconfirmed and checks anything still running. It never claims a drain. It
// is one more caller of the single terminal owner, which records the reason in
// the trace and ends the process once, however it is combined with the drained
// hard exit.

export type ForceQuitPorts = Readonly<{ terminal: Pick<QuitTerminal, "run"> }>;

/** Later presses reach the terminal owner, which ignores a second run. */
export function createForceQuit(ports: ForceQuitPorts): () => void {
  return () => ports.terminal.run("force");
}
