import type { createContextHost } from "./context";

// What an engine's start does with the context store of an earlier version. It
// stays as that version left it, unless a fence record stands: that is
// reconciled, so what no summary can owe does not stay raised.

/** Once for an engine: the context owner starts over it and settles the last. */
export async function startEngineContext(
  done: Readonly<{
    contextHost: Pick<
      ReturnType<typeof createContextHost>,
      | "fenceRecorded"
      | "leaveContextStore"
      | "initializeCodexContextController"
      | "reconcileContextAfterRestart"
    >;
  }>,
  proceed: () => void,
): Promise<void> {
  const recorded = await done.contextHost.fenceRecorded();
  proceed();
  if (!recorded) {
    done.contextHost.leaveContextStore();
    return;
  }
  await done.contextHost.initializeCodexContextController();
  proceed();
  await done.contextHost.reconcileContextAfterRestart();
  proceed();
}
