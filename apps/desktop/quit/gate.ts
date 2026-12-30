import type { QuitStage } from "./drain";

// Whether the whole record phase of a Quit succeeded in time: the drain's own
// `record-end` result is "recorded" (a late settlement is classified
// "timed-out" by the drain) AND the run marker was removed. Only then may the
// desktop end itself without Electron's teardown.

type RecordGate = Readonly<{
  observe(stage: QuitStage): void;
  /** Only one side can cross the final marker-removal boundary. */
  claimRemoval(): boolean;
  claimForce(): boolean;
  /** Called by the record step after the marker removal succeeded. */
  markerRemoved(removed: boolean): void;
  complete(): boolean;
}>;

export function createRecordGate(): RecordGate {
  let result: string | null = null;
  let marker = false;
  let owner: "force" | "removal" | null = null;
  return {
    claimRemoval() {
      if (owner === "force" || result !== null) return false;
      owner = "removal";
      return true;
    },
    claimForce() {
      if (owner === "removal") return false;
      owner = "force";
      return true;
    },
    observe(stage) {
      if (stage.stage === "record-end") result = stage.result;
    },
    markerRemoved(removed) {
      marker = removed;
    },
    complete: () => result === "recorded" && marker,
  };
}
