import { observeLocalRuntime } from "../../../src/apps/desktop/local-runtime-lifetime";
import { createPreviewRuntime, type PreviewRuntimePorts } from "./host";
import { readySchema, type RuntimeReady } from "./ready";

// Binds the preview runtime host of runtime/host.ts to the ready schema, the
// lifetime observer and the real timers, built once on first use. Main lends
// its own owners.

type HostPorts = PreviewRuntimePorts<RuntimeReady>;

export type RuntimeAssemblyPorts = Omit<
  HostPorts,
  "readySchema" | "observeLocalRuntime" | "setTimeout" | "clearTimeout"
>;

export function assemblePreviewRuntime(ports: RuntimeAssemblyPorts) {
  function previewRuntime() {
    return (previewRuntimeCache ??= createPreviewRuntime<RuntimeReady>({
      ...ports,
      readySchema,
      observeLocalRuntime,
      setTimeout,
      clearTimeout,
    }));
  }
  let previewRuntimeCache: ReturnType<
    typeof createPreviewRuntime<RuntimeReady>
  > | null = null;

  return {
    startRuntime(): Promise<void> {
      return previewRuntime().start();
    },
  };
}
