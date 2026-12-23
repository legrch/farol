// Re-export only production modules used by the DEV Route B real-host E2E.
// The companion script bundles this entry because the repository's normal
// extensionless TypeScript imports are resolved by the build and Vitest, not
// by Node's native ESM loader.
export { createCodexContextController } from "../../apps/desktop/provider/context";
export { ContextSessionBridge } from "../../apps/desktop/bridge/session";
export { buildContextCore, startContextCore } from "../../tooling/context-core";
export { launchCodexAppServer } from "../../apps/desktop/provider/process";
export { startCodexCallerRelay } from "../../src/apps/desktop/codex-caller-relay";
export { runCodexChatGptHostRoute } from "../../apps/desktop/provider/route";
export { probeCodexHost } from "../../apps/desktop/provider/probe";
export { discoverExecutables } from "../../apps/desktop/host/discovery";
export {
  ROUTE_B_CHECK_PROMPT,
  runRouteBHostCheck,
} from "../../apps/desktop/runtime/check";
export {
  ROUTE_B_MODEL,
  startRouteBRuntime,
} from "../../apps/desktop/runtime/route";
// The product's turns are Go's, which this host check does not start: the
// turn owner in this process stands in, over a surface that admits no task.
export { claimedSurfaces, testOwner } from "../support/owner";
