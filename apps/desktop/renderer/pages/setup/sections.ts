import type { SetupCheckpoint } from "../../checkpoint/model";
import {
  setupSections,
  visibleSetupSection,
  type SetupSection,
} from "../../checkpoint/sections";

export type SetupCheckState =
  "verified" | "needed" | "pending" | "unknown" | "unavailable";
export type SetupChecklistEntry = Readonly<{
  step: SetupCheckpoint;
  label: string;
  description: string;
  optional: false;
  state: SetupCheckState;
  /** Current health only; completed Setup never grants a current capability. */
  liveState: SetupCheckState;
  status: string;
  action: "Review" | "Set up";
}>;
export function adjacentSetupSection(
  step: unknown,
  direction: -1 | 1,
): SetupSection | null {
  const index = setupSections.findIndex(
    ([key]) => key === visibleSetupSection(step),
  );
  return setupSections[index + direction]?.[0] ?? null;
}
