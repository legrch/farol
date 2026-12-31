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
