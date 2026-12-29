// The writes whose answer was lost, and the read of the saved settings that
// lets them go.
import { answeredByRead } from "../command/feedback/saved";
import { FLOW_STOP_INTENT } from "../command/feedback/stop";
import { classifyConfigurationResponse } from "../command/outcome";
import type { PreloadApi } from "../contract/preload";
import type { Intent } from "../contract/intent";
import type { NativeRefreshResult } from "../contract/facade";
import type { WindowSnapshot } from "../contract/snapshot";
import type { Change } from "../kit/change";
import type { Dispatch } from "./dispatch";
import { configurationIntent } from "./configure";
import { intentPatch } from "./latch";
import type { Readback } from "./readback";

export type WritePorts = Readonly<{
  observe: PreloadApi["configure"];
  snapshot: () => WindowSnapshot;
  patch: (change: Change) => void;
  release: Dispatch["release"];
  read: Readback["refresh"];
}>;

export type Writes = Readonly<{
  /** Reads the window's state again, and answers the writes that had ended. */
  refresh: () => Promise<NativeRefreshResult>;
}>;

export function createWrites(ports: WritePorts): Writes {
  // The saved settings were read, so an unconfirmed write of what they show
  // holds nothing more. Nothing is sent again, and its own outcome stays as
  // recorded.
  function answer(write: Intent | undefined, observation?: Intent): void {
    if (!write || ports.snapshot().intents[write.id] !== write) return;
    const guide = observation?.guide;
    if (guide?.state === "unknown" && guide.step === "stop") {
      const held = { ...write, guide };
      ports.patch({
        intents: {
          ...ports.snapshot().intents,
          [write.id]: held,
          [FLOW_STOP_INTENT]: { ...held, id: FLOW_STOP_INTENT },
        },
      });
      return;
    }
    const observedGuide = observation && {
      state: observation.state,
      code: observation.code,
      ...(observation.cancelled && { cancelled: true as const }),
    };
    ports.release(write.id);
    ports.patch(
      intentPatch(ports.snapshot(), write.id, {
        ...write,
        ...(guide && observedGuide && { guide, observedGuide }),
        savedValueRead: true,
      }),
    );
  }
  // Only an observation of this exact operation may precede the settings
  // read. A running operation, transport loss or malformed answer proves nothing.
  async function observe(write: Intent) {
    const operationId = write.guideOperationId;
    const workspaceId = write.id.split(":")[2];
    if (
      !workspaceId ||
      !operationId ||
      write.savedValueRead ||
      write.state !== "unknown" ||
      write.guide?.step === "stop"
    )
      return;
    try {
      const value = await ports.observe({
        kind: "computer.guide-folder",
        observe: true,
        workspaceId,
        operationId,
      });
      const outcome = classifyConfigurationResponse({
        settled: "fulfilled",
        value,
      });
      if (outcome.kind === "unconfirmed") return;
      const guide = outcome.result.guide;
      if (guide?.operationId === operationId)
        return { write, observedGuide: configurationIntent(write.id, outcome) };
    } catch {
      // The next refresh can read the operation again.
    }
    return undefined;
  }
  return {
    async refresh() {
      // Taken before the read: only a write that had ended by then is answered.
      const writes = Object.values(ports.snapshot().intents).filter(
        answeredByRead,
      );
      // A read may predate a write that is still under way: only a settled one
      // answers it.
      const missing = Object.values(ports.snapshot().intents).filter(
        (intent) => intent.guideOperationId && !intent.savedValueRead,
      );
      const guides = missing.length
        ? await Promise.all(missing.map(observe))
        : [];
      const receipt = await ports.read(
        writes.length > 0 || guides.some(Boolean),
      );
      if (
        receipt.status === "adopted" &&
        receipt.settled &&
        ports.snapshot().configuration?.status === "ready"
      ) {
        for (const write of writes) answer(write);
        for (const entry of guides)
          if (entry) answer(entry.write, entry.observedGuide);
      }
      return receipt;
    },
  };
}
