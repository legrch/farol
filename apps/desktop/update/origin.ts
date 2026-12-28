import path from "node:path";
import type { InstalledUpdateResourcesOrigin } from "./startup";

// The pure refusal of a correlated relaunch's resources origin. It reads only the
// values it is handed; the caller keeps every filesystem read and recheck.

const SHARED_SLOT = "/Applications/Farol.app";

/** True when the resources origin is not one a correlated relaunch could supply. */
export function resourcesOriginRefused(input: {
  origin: InstalledUpdateResourcesOrigin;
  actualApp: string;
  userData: string;
}): boolean {
  const { origin } = input;
  return (
    origin.slot !== SHARED_SLOT ||
    !["private-launch", "shared-slot"].includes(origin.kind) ||
    origin.app !== input.actualApp ||
    (origin.kind === "private-launch"
      ? !/^[a-f0-9]{32}$/u.test(origin.operationId) ||
        origin.app !==
          path.join(
            input.userData,
            "installed-updates",
            origin.operationId,
            "launch-Farol.app",
          )
      : origin.app !== SHARED_SLOT)
  );
}
