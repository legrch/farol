import {
  desktopCodexChildHomes,
  desktopCodexConfigPath,
} from "../host/settings";
import { createModelHost, type ModelHostPorts } from "../runtime/model";

// Binds the model host of apps/desktop/runtime/model.ts to the pure
// readers. Main lends only its own owners.

export type ModelAssemblyPorts = Pick<
  ModelHostPorts,
  | "env"
  | "app"
  | "dialog"
  | "os"
  | "window"
  | "buildIdentity"
  | "buildEnvironment"
  | "activeDesktopIdentity"
>;

export function assembleModelHost(ports: ModelAssemblyPorts) {
  return createModelHost({
    ...ports,
    desktopCodexConfigPath,
    desktopCodexChildHomes,
  });
}
