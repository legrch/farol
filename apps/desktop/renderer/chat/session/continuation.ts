import { commandAllowed } from "../../command/admission/allowed";
import type { WindowSnapshot } from "../../contract/snapshot";
import type { Destination } from "../../contract/destination";
import type { SignInPorts } from "./ports";

type ReturnAttempt = Readonly<{
  destination: Destination;
  navigationRevision: number;
  buildId: string | null;
  intention: string;
}>;

/** A return belongs to one navigation, build, destination and opening command. */
export function createContinuation(
  ports: Pick<
    SignInPorts,
    "snapshot" | "navigationRevision" | "lifecycle" | "effects"
  >,
) {
  let returnAttempt: ReturnAttempt | null = null;

  function currentAttempt(): boolean {
    const attempt = returnAttempt;
    const state = ports.snapshot();
    return (
      !!attempt &&
      ports.navigationRevision() === attempt.navigationRevision &&
      state.buildId === attempt.buildId &&
      state.destination.area === "chatgpt" &&
      state.destination.taskId === "" &&
      state.setupSignInReturn === attempt.destination &&
      state.intents[attempt.intention]?.state !== "unknown" &&
      state.intents[attempt.intention]?.state !== "refused"
    );
  }

  function returnAfterConfirmed(): void {
    const attempt = returnAttempt;
    const state = ports.snapshot();
    const observation = state.signInObservation;
    const check = state.setupSignInCheck;
    if (
      !attempt ||
      !currentAttempt() ||
      ports.lifecycle.disposed() ||
      state.status !== "current" ||
      state.runtime !== "ready" ||
      state.update.phase === "applying" ||
      state.route !== "loaded" ||
      state.intents[attempt.intention]?.state !== "applied" ||
      state.intents["settings:chatgpt.verify:"]?.state !== "applied" ||
      !commandAllowed(state, "chatgpt.sign-in-return") ||
      !observation ||
      observation.pending ||
      observation.state !== "authenticated" ||
      !observation.binding ||
      !check ||
      check.buildId !== observation.buildId ||
      check.binding.documentGeneration !==
        observation.binding.documentGeneration ||
      check.binding.sequence > observation.binding.sequence
    )
      return;
    returnAttempt = null;
    ports.effects.returnToSetup();
  }

  function supersedeReturnAttempt(value: Partial<WindowSnapshot>): void {
    const attempt = returnAttempt;
    if (
      attempt &&
      (ports.navigationRevision() !== attempt.navigationRevision ||
        (value.buildId !== undefined && value.buildId !== attempt.buildId) ||
        value.update?.phase === "applying")
    )
      returnAttempt = null;
  }

  return {
    currentAttempt,
    returnAfterConfirmed,
    supersedeReturnAttempt,
    recordReturnAttempt(destination: Destination, intention: string) {
      returnAttempt = {
        destination,
        navigationRevision: ports.navigationRevision(),
        buildId: ports.snapshot().buildId,
        intention,
      };
    },
    clearReturnAttempt() {
      returnAttempt = null;
    },
  };
}
