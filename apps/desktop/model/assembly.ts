import {
  desktopCodexChildHomes,
  desktopCodexConfigPath,
} from "../../../src/apps/desktop/desktop-environment";
import { detectCodexHostPresence } from "../../../src/apps/desktop/farol-model-host-presence";
import { FAROL_MODEL_ENABLED } from "../../../src/apps/desktop/foundation-feature-gates";
import { ROUTE_B_MODEL } from "../../../src/apps/desktop/route-b-runtime";
import { FAROL_PROVIDER_ID } from "../../../src/pkg/model-route/contract";
import { createModelHost, type ModelHostPorts } from "../runtime/model";

// Binds the model host of apps/desktop/runtime/model.ts to the build's fixed
// route constants and pure readers. Main lends only its own owners.

export type ModelAssemblyPorts = Pick<
  ModelHostPorts,
  | "env"
  | "app"
  | "dialog"
  | "os"
  | "window"
  | "configuration"
  | "modelLifecycle"
  | "statePaths"
  | "buildIdentity"
  | "buildEnvironment"
  | "activeDesktopIdentity"
>;

export function assembleModelHost(ports: ModelAssemblyPorts) {
  return createModelHost({
    ...ports,
    FAROL_MODEL_ENABLED,
    FAROL_PROVIDER_ID,
    ROUTE_B_MODEL,
    desktopCodexConfigPath,
    desktopCodexChildHomes,
    detectCodexHostPresence,
  });
}
