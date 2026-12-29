import type { SignInPorts } from "./ports";
import { commandAllowed } from "../../command/admission/allowed";
import { refusalAnswered } from "../../computer/check/attempt";
import { isConnectorVerifyKey } from "../../computer/connection/verifying";
import type { Consequence } from "../../kit/change";
import type { Destination } from "../../contract/destination";
import type { Intent } from "../../contract/intent";
import type { WindowSnapshot } from "../../contract/snapshot";
import { createContinuation } from "./continuation";
import { createSample } from "./sample";
import { createPassiveReads } from "./passive";
import {
  endsSignInReads,
  signInCheckToRetain,
  staleAutomaticSignInCheck,
} from "./evidence";

export { endsSignInReads, signInCheckToRetain, staleAutomaticSignInCheck };

export type { SignInPorts };

export type SignIn = Readonly<{
  /** Whether the window is on the setup sign-in step. */
  onEntry: () => boolean;
  /** Whether sign-in is still observed for this window's setup. */
  observationEntry: () => boolean;
  /** Start one bounded host read, unless one is pending or not eligible. */
  observe: () => void;
  /** Drop the pending read's timer and fence its late reply. */
  retire: () => void;
  /** Retire the pending read and clear the published observation. */
  invalidate: () => void;
  /** Re-read when facts a loaded browser waited on have arrived. */
  reconcile: () => void;
  /** A command settled; read the page again, or drop what it outdated. */
  afterCommand: (key: string, result: Intent) => void;
  /** Forget the bounded passive reads of the previous document. */
  resetReads: () => void;
  /** Arm the next bounded passive read of a loaded document. */
  scheduleReads: () => void;
  /** After navigation, observe again when entering or revisiting sign-in. */
  reobserveAfterNavigation: (wasSignIn: boolean) => void;
  /** Return to setup once the awaited sign-in is confirmed and verified. */
  returnAfterConfirmed: () => void;
  /** Request the one verification of a newly authenticated document. */
  confirm: () => void;
  /** What a sign-in command is asked over. Nothing is changed or published. */
  capture: () => Asked;
  /** An owner sign-in attempt began: forget the previous document's proof. */
  startAttempt: (asked: Asked) => void;
  /** A verification began: it is of the observation it was asked over. */
  startVerification: (asked: Asked) => void;
  /** It was answered: keep the check it proves, and read the page again. */
  settleVerification: (
    result: Intent,
    observed: WindowSnapshot["signInObservation"],
  ) => void;
  /** Remember the sign-in return a started attempt awaits, and read for it. */
  recordReturnAttempt: (destination: Destination, intention: string) => void;
  /** The owner returned to setup explicitly; consume the continuation. */
  clearReturnAttempt: () => void;
  /** Drop the continuation when a patch changes what it was bound to. */
  supersedeReturnAttempt: (value: Partial<WindowSnapshot>) => void;
  /** End the reads that a change of the snapshot leaves nothing to say of. */
  endReads: Consequence;
  /** Window teardown: no timer may outlive the controller. */
  dispose: () => void;
}>;

/** Sign-in as a command found it: what the command supersedes, and no more. */
export type Asked = Readonly<{
  observed: WindowSnapshot["signInObservation"];
  check: WindowSnapshot["setupSignInCheck"];
  /** The automatic check that a new attempt forgets. */
  stale: string | null;
  /** The read that was the latest; a later one is not the command's to end. */
  generation: number;
}>;

export function createSignIn(ports: SignInPorts): SignIn {
  const automaticChecks = new Set<string>();
  let automaticRequested = false;
  const {
    currentAttempt,
    returnAfterConfirmed,
    supersedeReturnAttempt,
    recordReturnAttempt: rememberReturn,
    clearReturnAttempt,
  } = createContinuation(ports);
  const { observe, retire, generation } = createSample(
    ports,
    observationEntry,
    afterSample,
  );
  const passive = createPassiveReads(ports, currentAttempt, observe);
  const { resetReads } = passive;

  function afterSample(authenticated: boolean): void {
    if (authenticated) {
      confirm();
      returnAfterConfirmed();
      ports.effects.completeSetup();
    }
    scheduleReads();
  }

  function scheduleReads(): void {
    if (setupSettled() && !refusedSignedOut()) return;
    passive.scheduleReads();
  }

  function onEntry(): boolean {
    const state = ports.snapshot();
    return (
      state.destination.area === "setup" &&
      state.destination.setupStep === "signin"
    );
  }

  function setupSettled(): boolean {
    const state = ports.snapshot();
    return (
      state.configuration?.status === "ready" &&
      state.configuration.settings.setup.journey.dismissed
    );
  }

  // An action of Farol refused because the page was signed out.
  function refusedSignedOut(): boolean {
    const { intents } = ports.snapshot();
    return Object.values(intents).some(
      (intent) =>
        intent.state === "refused" &&
        !intent.cancelled &&
        intent.code === "CHATGPT_SIGN_IN_REQUIRED" &&
        !refusalAnswered(intent, intents),
    );
  }

  function observationEntry(): boolean {
    const state = ports.snapshot();
    // Finished setup does not keep reading or renewing ChatGPT sign-in. Once
    // an action was refused for a signed-out page, Home has to know whether
    // that still is so; nothing is verified.
    if (setupSettled()) return refusedSignedOut();
    return (
      onEntry() ||
      (automaticRequested &&
        state.destination.area === "chatgpt" &&
        state.setupSignInReturn !== null) ||
      (state.configuration?.status === "ready" &&
        state.configuration.settings.setup.chatgpt.verified !== null)
    );
  }

  function invalidate(): void {
    retire();
    ports.patch({ signInObservation: null });
  }

  // The command's payload is hashed between its asking and this step. A read
  // that began meanwhile, or a check that was kept, is not the one it was asked
  // over and stays.
  function supersede(asked: Asked): void {
    const latest = generation() === asked.generation;
    const kept = ports.snapshot().setupSignInCheck !== asked.check;
    if (latest) retire();
    // Told in one step: a read begun on hearing of it is a later one too.
    ports.patch({
      ...(kept ? {} : { setupSignInCheck: null }),
      ...(latest ? { signInObservation: null } : {}),
    });
  }

  // A loaded browser can precede current backend/configuration readiness.
  // Reconcile when those facts arrive too; no navigation or Send is needed.
  function reconcile(): void {
    const state = ports.snapshot();
    if (state.route === "loaded" && state.signInObservation === null) observe();
    // Configuration refresh can publish the final receipt after the sign-in
    // observation settled. Reevaluate the same one-shot completion predicate.
    ports.effects.completeSetup();
    returnAfterConfirmed();
    scheduleReads();
  }

  function afterCommand(key: string, result: Intent): void {
    // A read may have settled behind the command's pending fence (notably Back
    // to setup), and nothing can be read while a connector check owns its task.
    // A refusal for sign-in says the page is not what was last read. This pure
    // query cannot replay the command or settle an effect.
    const appCheck = isConnectorVerifyKey(key);
    if (
      (appCheck ||
        (result.state === "refused" &&
          result.code === "CHATGPT_SIGN_IN_REQUIRED")) &&
      observationEntry()
    ) {
      resetReads();
      invalidate();
      observe();
      return;
    }
    // A check that went through reached a signed-in page.
    if (
      result.state === "applied" &&
      result.code === null &&
      (appCheck || /^(?:connection-test|deep-test):run:/u.test(key)) &&
      ports.snapshot().signInObservation?.state === "signed_out"
    )
      invalidate();
  }

  function confirm(): void {
    const state = ports.snapshot();
    const observation = state.signInObservation;
    const check = state.setupSignInCheck;
    if (setupSettled()) return;
    const saved =
      state.configuration?.status === "ready"
        ? state.configuration.settings.setup.chatgpt.verified
        : null;
    // Confirm only while the owner is still in first-run setup.
    if (!automaticRequested && !saved) return;
    if (
      !observationEntry() ||
      state.route !== "loaded" ||
      !observation ||
      observation.pending ||
      observation.state !== "authenticated" ||
      !observation.binding ||
      !commandAllowed(state, "chatgpt.verify")
    )
      return;
    if (
      check?.buildId === state.buildId &&
      check.binding.documentGeneration ===
        observation.binding.documentGeneration &&
      check.binding.sequence <= observation.binding.sequence
    )
      return;
    const key = `${observation.buildId}:${observation.binding.documentGeneration}`;
    if (automaticChecks.has(key)) return;
    // One existing verifier per authenticated document. A lost write/response
    // retains its original fence; neither refresh nor navigation retries it.
    automaticChecks.add(key);
    void ports.configure(
      { kind: "chatgpt.verify" },
      "settings:chatgpt.verify:",
    );
  }

  return {
    onEntry,
    observationEntry,
    observe,
    retire,
    invalidate,
    reconcile,
    afterCommand,
    resetReads,
    scheduleReads,
    returnAfterConfirmed,
    confirm,
    reobserveAfterNavigation(wasSignIn) {
      const state = ports.snapshot();
      if (
        observationEntry() &&
        (state.signInObservation === null ||
          (!wasSignIn &&
            onEntry() &&
            state.signInObservation.state !== "authenticated")) &&
        (onEntry() || state.route === "loaded")
      ) {
        invalidate();
        observe();
      }
    },
    capture() {
      const state = ports.snapshot();
      return {
        observed: state.signInObservation,
        check: state.setupSignInCheck,
        stale: staleAutomaticSignInCheck(state),
        generation: generation(),
      };
    },
    startAttempt(asked) {
      automaticRequested = true;
      if (asked.stale !== null) automaticChecks.delete(asked.stale);
      // A new owner sign-in attempt cannot inherit the previous document's
      // authenticated observation or its Settings verification correlation.
      supersede(asked);
    },
    startVerification: supersede,
    settleVerification(result, observed) {
      const check = signInCheckToRetain(
        result,
        observed,
        ports.snapshot().buildId,
      );
      if (check) ports.patch({ setupSignInCheck: check });
      observe();
    },
    recordReturnAttempt(destination, intention) {
      rememberReturn(destination, intention);
      resetReads();
      scheduleReads();
    },
    clearReturnAttempt,
    supersedeReturnAttempt,
    endReads(state, change) {
      supersedeReturnAttempt(change);
      if (!endsSignInReads(state, change)) return change;
      retire();
      return { ...change, signInObservation: null };
    },
    dispose() {
      retire();
      passive.cancel();
    },
  };
}
