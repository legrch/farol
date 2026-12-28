import type { z } from "zod";
import { engineDown } from "../../../../src/pkg/ipc/runtime";
import type { WindowSnapshot } from "../../../../src/ui/renderer/contract";
import type { BootstrapProjectionSchema } from "../snapshot";

type Bootstrap = z.infer<typeof BootstrapProjectionSchema>;

/** Bootstrap fields adopted unless a newer event already moved them. */
export function bootstrapPatch(input: {
  data: Bootstrap;
  state: WindowSnapshot;
  browserHistoryMoved: boolean;
  browserRouteMoved: boolean;
  windowAtStart: WindowSnapshot["window"];
}): Partial<WindowSnapshot> {
  const { data, state } = input;
  return {
    environment: data.environment,
    ...(!input.browserHistoryMoved && data.browserHistoryState
      ? { browserHistory: data.browserHistoryState }
      : {}),
    independentSession: data.independentSession === true,
    ...(!input.browserRouteMoved && data.browserRouteState
      ? { route: data.browserRouteState.state }
      : {}),
    buildId: data.build.buildId,
    installedVersion: {
      version: data.build.version,
      buildVersion: data.build.buildVersion ?? null,
      builtAt: data.build.builtAt,
      sourceCommit: data.build.sourceCommit,
      sourceDirty: data.build.sourceDirty,
    },
    runtime: data.runtimeState,
    connectionRuntime: data.connectionRuntime,
    ...(data.engine
      ? { engine: data.engine, engineRestarts: data.engineRestarts ?? 0 }
      : {}),
    window:
      state.window === input.windowAtStart ? data.windowState : state.window,
  };
}

/** Startup status once bootstrap has been adopted. */
export function startupStatus(
  state: WindowSnapshot,
  overflow: boolean,
): "stale" | "current" {
  return overflow ||
    state.configuration?.status !== "ready" ||
    state.runtime !== "ready" ||
    engineDown(state.engine)
    ? "stale"
    : "current";
}
