// What the page "connect this Mac" decides without drawing.
import { recoverableKeyFence } from "../../../../../src/ui/renderer/command-eligibility";
import type { WindowSnapshot } from "../../../../../src/ui/renderer/contract";

// The fence the key settles, retained by Go or only shown by the settings, read
// at the moment of sending. Go judges it.
export function recoveryClaim(snapshot: WindowSnapshot) {
  const recovery = recoverableKeyFence(snapshot);
  return recovery ? ({ recovery } as const) : {};
}
