/** The synchronous stop: from here on nothing is opened again. */
export function runtimeStop(
  ports: Readonly<{
    setStopping: (stopping: boolean) => void;
    taskSurfaceFailures: Readonly<{ clear: () => void }>;
  }>,
): () => void {
  return function stopRuntime(): void {
    ports.setStopping(true);
    ports.taskSurfaceFailures.clear();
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
