import type { DesktopAdmission } from "../host/admission";
import type { DesktopIdentity } from "../host/settings";

// The local runtime step of startup: the installed execution resources are
// rechecked and the shell is ready. The runtime is this process: nothing is
// spawned or served. A refused recheck rejects, which ends startup at its
// boundary; a Quit or update that arrives while it waits leaves the state at
// starting. A lost engine does not: its restart waits for the end of startup.

/** What a ready runtime is known by; folder checks and reports record it. */
export type RuntimeReady = Readonly<{
  identity: DesktopIdentity["runtimeIdentity"];
}>;

export type RuntimeStartPorts = Readonly<{
  desktopAdmission: Pick<DesktopAdmission, "leaving">;
  runtimeStopping: () => boolean;
  setRuntime: (value: RuntimeReady) => void;
  setRuntimeState: (value: "ready") => void;
  activeDesktopIdentity: Readonly<{
    runtimeIdentity: RuntimeReady["identity"];
  }>;
  installedUpdates: Readonly<{
    resources: () => Readonly<{ recheck: () => Promise<void> }>;
  }>;
}>;

export function createRuntimeStart(ports: RuntimeStartPorts) {
  return async function startRuntime(): Promise<void> {
    if (ports.desktopAdmission.leaving()) return;
    await ports.installedUpdates.resources().recheck();
    if (ports.runtimeStopping() || ports.desktopAdmission.leaving()) return;
    ports.setRuntime({
      identity: ports.activeDesktopIdentity.runtimeIdentity,
    });
    ports.setRuntimeState("ready");
  };
}
