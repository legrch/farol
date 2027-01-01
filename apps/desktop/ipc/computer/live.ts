import type { ProductConfigurationSnapshot } from "../configuration/contract";

type Ready = Extract<ProductConfigurationSnapshot, { status: "ready" }>;

// A saved runtime can stay current while Go holds the Setup steps.
export function liveRuntime(
  assessment: Ready["assessment"],
  running: boolean,
): boolean {
  return running && assessment?.runtimeCurrent === true;
}
