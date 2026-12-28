import type { PreloadApi } from "../../../../../src/ui/renderer/contract";

/** Asks the host's own test, where the window is open and the host has one. */
export async function askSelfTest(
  host: Readonly<{
    api: Pick<PreloadApi, "selfTest">;
    disposed: () => boolean;
  }>,
  command: unknown,
): Promise<unknown> {
  if (host.disposed() || !host.api.selfTest)
    return { ok: false, code: "SELF_TEST_UNAVAILABLE" };
  return host.api.selfTest(command);
}
