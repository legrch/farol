/**
 * Main-process metadata readback for the E2E run only: no token, socket client
 * or control API.
 */
export function exposeRelayDirectory(
  app: object,
  env: Readonly<Record<string, string | undefined>>,
  directory: () => unknown,
): void {
  if (env.FAROL_E2E !== "1") return;
  Object.defineProperty(app, "__farolE2ERelayDirectory", {
    get: directory,
  });
}
