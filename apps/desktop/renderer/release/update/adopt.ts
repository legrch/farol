// What the window knows of the installed update. Every observation of it,
// also an invalid one, is newer than the replies still under way.
import { InstalledUpdateViewSchema } from "../../../../../src/modules/release/contract/installed";
import type { WindowSnapshot } from "../../../../../src/ui/renderer/contract";
import type { Change } from "../../kit/change";
import { displayCode } from "../../kit/intent";

export type UpdateViewPorts = Readonly<{
  snapshot: () => WindowSnapshot;
  patch: (change: Change) => void;
  /** A view that no longer holds the window was adopted. */
  released: () => void;
}>;

export type UpdateView = Readonly<{
  adopt: (value: unknown) => void;
  /** The read of the status failed. */
  unread: () => void;
  /** What fences an older reply. */
  revision: () => number;
}>;

export function createUpdateView(ports: UpdateViewPorts): UpdateView {
  let revision = 0;
  function unavailable(code: string): void {
    revision++;
    if (ports.snapshot().update.phase !== "applying")
      ports.patch({ update: { phase: "unavailable", code } });
  }
  return {
    revision: () => revision,
    // Failed readback is a newer negative observation, not a settlement
    // of an already applying update or permission for an older reply.
    unread: () => unavailable("UPDATE_STATUS_UNAVAILABLE"),
    adopt(value) {
      const parsed = InstalledUpdateViewSchema.safeParse(value);
      // A newer invalid observation also fences older replies; it cannot revive
      // their status or release an already applying update. An invalid
      // projection cannot release the last known applying admission either:
      // the deferred presentation waits until a valid settlement arrives.
      if (!parsed.success) return unavailable("UPDATE_STATE_INVALID");
      revision++;
      const update = parsed.data;
      if (update.phase === "failed" || update.phase === "unavailable")
        update.code = displayCode(update.code);
      ports.patch({ update });
      if (update.phase !== "applying") ports.released();
    },
  };
}
