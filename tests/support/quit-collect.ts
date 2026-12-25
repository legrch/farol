import { createCleanups } from "../../apps/desktop/host/cleanups";
import { quitCollect } from "../../apps/desktop/host/collect";
import type { OwnedCloser } from "../../apps/desktop/quit/drain";

// Build the real Quit collection step over a characterization context whose
// fields stand in for main's owners. Each field is read when the collection
// runs, never when it is built. Test-only; it grants no host authority.
type Context = Record<string, any>; // eslint-disable-line @typescript-eslint/no-explicit-any

export function collectFromContext(
  context: Context,
): (value: { deadlineAt: number }) => readonly OwnedCloser[] {
  return (value) =>
    quitCollect({
      startupConfirmed: () => true,
      installedUpdates: context.installedUpdates,
      coreCloseReserveMs: 0,
      stagingCleanups: createCleanups(),
      hostCheckClients: context.hostCheckClients,
      told: async () => true,
      toldQuitBudgetMs: 2_000,
      desktopGoCore: () => context.desktopGoCore,
      closeTaskSaves: async (deadlineAt) =>
        context.closeTaskSaves?.(deadlineAt),
      commandsEnded: () => Promise.resolve(),
      taskSaveQuitBudgetMs: 8_000,
      connectorStartInFlight: () => context.connectorStartInFlight,
      startupConnectionChecking: () => context.startupConnectionChecking,
      connectorStartQuitBudgetMs: context.CONNECTOR_START_QUIT_BUDGET_MS,
      settleConnectorStops: async () => undefined,
      connectorStopsEnded: async () => undefined,
      flushOperationsLog: async () => context.flushOperationsLog?.(),
      disposeChatGptRoutes: () => context.disposeChatGptRoutes(),
      disposeRuntimeTaskViews: () => context.disposeTaskViews("runtime"),
      stopRuntime: () => context.stopRuntime(),
      now: () => Date.now(),
    })(value);
}
