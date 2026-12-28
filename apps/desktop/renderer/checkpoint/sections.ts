// The places of Setup, in their one order.
import { stepNames } from "./model";

/** Pure presentation of existing Setup evidence. No checks, grants or effects. */
export const setupSections = [
  ["overview", "Overview"],
  ["signin", stepNames.signin],
  ["folders", stepNames.folders],
  ["connection", stepNames.connection],
  ["attachment", stepNames.attachment],
] as const;
export type SetupSection = (typeof setupSections)[number][0];
/** Invalid external step values never create a phantom page. */
export function visibleSetupSection(step: unknown): SetupSection {
  return setupSections.some(([key]) => key === step)
    ? (step as SetupSection)
    : "overview";
}
