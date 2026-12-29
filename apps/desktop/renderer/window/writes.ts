// The writes whose answer was lost, and the read of the saved settings that
// lets them go.
import { answeredByRead } from "../command/feedback/saved";
import { outcomeUnconfirmed } from "../command/feedback/unconfirmed";
import type { Intent } from "../contract/intent";
import type { NativeRefreshResult } from "../contract/facade";
import type { WindowSnapshot } from "../contract/snapshot";
import type { Change } from "../kit/change";
import type { Dispatch } from "./dispatch";
import { intentPatch } from "./latch";
import type { Readback } from "./readback";

export type WritePorts = Readonly<{
  snapshot: () => WindowSnapshot;
  patch: (change: Change) => void;
  release: Dispatch["release"];
  read: Readback["refresh"];
}>;

export type Writes = Readonly<{
  /** Reads the window's state again, and answers the writes that had ended. */
  refresh: () => Promise<NativeRefreshResult>;
  /**
   * A folder check past its bound, which no read can confirm: the saved
   * settings were read after it.
   */
  lapse: (intention: string) => void;
}>;

export function createWrites(ports: WritePorts): Writes {
  // The saved settings were read, so an unconfirmed write of what they show
  // holds nothing more. Nothing is sent again, and its own outcome stays as
  // recorded.
  function answer(write: Intent | undefined): void {
    if (!write || ports.snapshot().intents[write.id] !== write) return;
    ports.release(write.id);
    ports.patch(
      intentPatch(ports.snapshot(), write.id, {
        ...write,
        savedValueRead: true,
      }),
    );
  }
  return {
    async refresh() {
      // Taken before the read: only a write that had ended by then is answered.
      const writes = Object.values(ports.snapshot().intents).filter(
        answeredByRead,
      );
      // A read may predate a write that is still under way: only a settled one
      // answers it.
      const receipt = await ports.read(writes.length > 0);
      if (
        receipt.status === "adopted" &&
        receipt.settled &&
        ports.snapshot().configuration?.status === "ready"
      )
        for (const write of writes) answer(write);
      return receipt;
    },
    lapse(intention) {
      const write = ports.snapshot().intents[intention];
      if (outcomeUnconfirmed(write)) answer(write);
    },
  };
}
