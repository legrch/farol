// Fixed window states, for the tests of what Home says of them.
import type { Intent } from "../../apps/desktop/renderer/contract/intent";
import type { WindowSnapshot } from "../../apps/desktop/renderer/contract/snapshot";
import { homeView } from "../../apps/desktop/renderer/pages/homepage/model";
import { initial } from "../../apps/desktop/renderer/window/snapshot";
import { unavailableConnectionStatus } from "../../apps/desktop/ipc/computer/status";
import { buildId, published, readySettings } from "./setup-fixture";

const binding = { documentGeneration: 0, sequence: 1 };

// A finished setup whose connection is live.
export function finished(over: Partial<WindowSnapshot> = {}): WindowSnapshot {
  const settings = readySettings(true);
  settings.setup.journey.dismissed = true;
  return {
    ...initial,
    status: "current",
    runtime: "ready",
    buildId,
    connectionRuntime: "running",
    configuration: published(settings),
    connectionStatus: {
      ...unavailableConnectionStatus,
      revision: 1,
      state: "recent_transport",
      validUntilMillis: Date.now() + 60_000,
      attention: false,
    },
    signInObservation: {
      observationId: "fixture",
      buildId,
      counter: 1,
      pending: false,
      state: "authenticated",
      binding,
    },
    setupSignInCheck: { buildId, binding },
    ...over,
  };
}
// A finished setup its owner disconnected.
export function disconnected(): WindowSnapshot {
  const value = finished({
    connectionRuntime: "stopped",
    connectionStatus: {
      ...unavailableConnectionStatus,
      revision: 1,
      state: "stopped",
      validUntilMillis: Date.now() + 60_000,
    },
  });
  if (value.configuration?.status !== "ready") throw Error("no settings");
  value.configuration.settings.connectors.secureMcp.runtime = null;
  value.configuration.settings.connectors.secureMcp.confirmed = null;
  return { ...value, configuration: published(value.configuration.settings) };
}
export const view = (
  snapshot: WindowSnapshot,
  {
    checking = false,
    connectionPending = false,
    local = [] as readonly Intent[],
  } = {},
) =>
  homeView(snapshot, local, {
    checking,
    connectionPending,
    recent: [],
    keepResult: "",
  });
export const cardOf = (...args: Parameters<typeof view>) => view(...args).card;
