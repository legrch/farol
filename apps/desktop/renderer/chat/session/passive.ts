import type { WindowSnapshot } from "../../contract/snapshot";
import type { SignInPorts } from "./ports";

const readDelaysMs = [500, 1_500, 3_000, 5_000, 8_000, 10_000];

// Restored sessions may hydrate slowly. A signed-out first login keeps its
// bounded read window only while the original attempt is still current.
function eligible(
  state: WindowSnapshot,
  currentAttempt: () => boolean,
): boolean {
  const setup =
    state.configuration?.status === "ready"
      ? state.configuration.settings.setup
      : null;
  const saved =
    setup &&
    (setup.chatgpt.verified !== null ||
      (setup.journey.dismissed && setup.chatgpt.configured));
  return (
    state.route === "loaded" &&
    state.status === "current" &&
    state.runtime === "ready" &&
    (saved || currentAttempt()) &&
    state.signInObservation?.pending !== true &&
    state.signInObservation?.state !== "authenticated" &&
    (state.signInObservation?.state !== "signed_out" || currentAttempt()) &&
    state.update.phase !== "applying"
  );
}

/** Only passive page reads use this budget. Each expiry checks live facts. */
export function createPassiveReads(
  ports: Pick<SignInPorts, "timers" | "snapshot" | "lifecycle">,
  currentAttempt: () => boolean,
  observe: () => void,
) {
  let readTimer: ReturnType<typeof setTimeout> | null = null;
  let readAttempts = 0;

  function cancel(): void {
    if (readTimer !== null) ports.timers.clear(readTimer);
    readTimer = null;
  }

  function resetReads(): void {
    cancel();
    readAttempts = 0;
  }

  function scheduleReads(): void {
    const delay = readDelaysMs[readAttempts];
    if (
      delay === undefined ||
      ports.lifecycle.disposed() ||
      ports.lifecycle.booting() ||
      readTimer !== null ||
      !eligible(ports.snapshot(), currentAttempt)
    )
      return;
    readTimer = ports.timers.set(() => {
      readTimer = null;
      if (
        ports.lifecycle.disposed() ||
        !eligible(ports.snapshot(), currentAttempt)
      )
        return;
      readAttempts++;
      observe();
    }, delay);
  }

  return { scheduleReads, resetReads, cancel };
}
