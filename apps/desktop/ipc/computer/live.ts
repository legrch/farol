import type { ProductConfigurationSnapshot } from "../configuration/contract";
import { connectorRuntimeUncertain } from "../configuration/uncertainty";
import { onboardingFacts } from "./onboarding";

type Ready = Extract<ProductConfigurationSnapshot, { status: "ready" }>;

// The one reading of whether the running connector is the saved one, for the
// window and the menu bar. Go withholds all steps during an edit or uncertain
// connector change; the saved runtime answers only then.
export function liveRuntime(
  configuration: Pick<Ready, "settings" | "steps">,
  buildId: string,
  running: boolean,
): boolean {
  const { settings, steps } = configuration;
  return (
    running &&
    (steps?.connection === true ||
      ((settings.computer.pendingEdit !== null ||
        connectorRuntimeUncertain(settings)) &&
        onboardingFacts(settings, buildId).runtimeCurrent))
  );
}
