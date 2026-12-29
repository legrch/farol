import type { DesktopAdmission } from "../host/admission";
import type { DesktopIdentity } from "../host/settings";

/** What a ready runtime is known by; folder checks and reports record it. */
export type RuntimeReady = Readonly<{
  identity: DesktopIdentity["runtimeIdentity"];
}>;

type RuntimeStartPorts = Readonly<{
  desktopAdmission: Pick<DesktopAdmission, "leaving">;
  runtimeStopping: () => boolean;
  setRuntime: (value: RuntimeReady) => void;
  setRuntimeState: (value: "ready") => void;
  activeDesktopIdentity: Readonly<{
    runtimeIdentity: RuntimeReady["identity"];
  }>;
}>;

export function createRuntimeStart(ports: RuntimeStartPorts) {
  return async function startRuntime(): Promise<void> {
    if (ports.runtimeStopping() || ports.desktopAdmission.leaving()) return;
    ports.setRuntime({
      identity: ports.activeDesktopIdentity.runtimeIdentity,
    });
    ports.setRuntimeState("ready");
  };
}
