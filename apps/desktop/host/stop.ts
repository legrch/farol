/** Ends every runtime child and what waits on it, without awaiting any. */
export function runtimeStop(
  ports: Readonly<{
    setStopping: (stopping: boolean) => void;
    stopStreams: () => void;
    pendingComputer: Readonly<{ clear: () => void }>;
    taskSurfaceFailures: Readonly<{ clear: () => void }>;
    owned: ReadonlyMap<Readonly<{ requestStop: () => unknown }>, unknown>;
  }>,
): () => void {
  return function stopRuntime(): void {
    ports.setStopping(true);
    ports.stopStreams();
    ports.pendingComputer.clear();
    ports.taskSurfaceFailures.clear();
    for (const lifetime of ports.owned.keys()) lifetime.requestStop();
  };
}

/** Disposes every ChatGPT route this process made and forgets the task ones. */
export function chatGptRouteDisposal(
  managed: Set<Readonly<{ dispose: () => void }>>,
  live: Readonly<{ clear: () => void }>,
): () => void {
  return function disposeChatGptRoutes(): void {
    for (const route of [...managed]) route.dispose();
    managed.clear();
    live.clear();
  };
}

/** The one retained route as a list, empty before startup opens it. */
export function retainedRoutes<Route>(route: Route | null): Route[] {
  return route ? [route] : [];
}
