import {
  stepNames,
  type SetupCheckpoint,
} from "../../../apps/desktop/renderer/checkpoint";

/** Pure presentation of existing Setup evidence. No checks, grants or effects. */
export const setupSections = [
  ["overview", "Overview"],
  ["signin", stepNames.signin],
  ["folders", stepNames.folders],
  ["connection", stepNames.connection],
  ["attachment", stepNames.attachment],
] as const;
export type SetupSection = (typeof setupSections)[number][0];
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
/** Invalid external step values never create a phantom page. */
export function visibleSetupSection(step: unknown): SetupSection {
  return setupSections.some(([key]) => key === step)
    ? (step as SetupSection)
    : "overview";
}
export function adjacentSetupSection(
  step: unknown,
  direction: -1 | 1,
): SetupSection | null {
  const index = setupSections.findIndex(
    ([key]) => key === visibleSetupSection(step),
  );
  return setupSections[index + direction]?.[0] ?? null;
}
