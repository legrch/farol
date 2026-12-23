import { lstat, unlink } from "node:fs/promises";
import path from "node:path";
import type {
  CodexCallerRelayRuntime,
  startCodexCallerRelay,
} from "../../../src/apps/desktop/codex-caller-relay";
import { createCell } from "../host/cell";

// The caller relay: the local endpoint main starts once the context is ready.
// The handle and the relay's directory witness are read by main as well (Quit
// closes it, Route B reads it), so the owner exposes them as cells and main
// reads and writes through them at the same places it always did. A failed
// start is not retried: the endpoint stays absent for this run.

export type CallerRelayDirectoryWitness = ReturnType<
  CodexCallerRelayRuntime["directoryWitness"]
>;

export type BridgePorts = Readonly<{
  statePaths: () => Readonly<{ callerRelay: string }>;
  isolatedE2EHome: string | undefined;
  startCodexCallerRelay: typeof startCodexCallerRelay;
}>;

export function createBridge(ports: BridgePorts) {
  const { statePaths, isolatedE2EHome, startCodexCallerRelay } = ports;

  const relay = createCell<CodexCallerRelayRuntime | null>(null);
  const directoryWitness = createCell<CallerRelayDirectoryWitness | null>(null);

  // The single-instance lock is held here, so a relay socket left in the
  // profile's short temporary directory belongs to a previous run of this same
  // profile.
  async function initializeCallerRelay(): Promise<void> {
    if (relay.get()) return;
    const root = statePaths().callerRelay;
    try {
      const stale = await lstat(path.join(root, "caller-relay.sock"));
      if (stale.isSocket() && stale.uid === process.getuid?.()) {
        await unlink(path.join(root, "caller-relay.sock"));
      }
    } catch {
      // No previous socket.
    }
    try {
      relay.set(
        await startCodexCallerRelay({
          root,
          ...(isolatedE2EHome !== undefined
            ? {
                onDirectoryPrepared: (witness) => {
                  directoryWitness.set(witness);
                },
              }
            : {}),
        }),
      );
    } catch {
      // Without the relay, Route B turns that offer host tools are refused.
      relay.set(null);
    }
  }

  return { relay, directoryWitness, initializeCallerRelay };
}
