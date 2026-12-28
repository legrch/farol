import {
  ProductConfigurationCommandSchema,
  ProductConfigurationResultSchema,
  type ProductConfigurationCommand,
} from "../../../../../src/pkg/product-settings/contract";
import { commandAllowed } from "../../command/allowed";
import { refusalAnswered } from "../../computer/check/attempt";
import { isConnectorVerifyKey } from "../../computer/connection/verifying";
import type { Consequence } from "../../kit/change";
import type { Destination } from "../../contract/destination";
import type { Intent } from "../../contract/intent";
import type { PreloadApi } from "../../contract/preload";
import type { WindowSnapshot } from "../../contract/snapshot";

/*
 * The window's observation of ChatGPT sign-in. Two timers live here: the
 * 2.5 s settle timer that bounds one host read, and the saved-sign-in read
 * window that spaces the bounded passive re-reads of a loaded document. Both
 * are cleared on retirement and on disposal. The observation never upgrades
 * a status from unknown on its own: only an exact, in-time, same-build,
 * same-observation reply settles to anything else.
 *
 * The controller keeps every other piece of window state (navigation, the
 * automatic setup completion latches, the shared revision counters) and
 * reaches it only through the ports below.
 */

type TimerHandle = ReturnType<typeof setTimeout>;

/** What the sign-in observation reads and writes; the controller owns each. */
export type SignInPorts = Readonly<{
  /** The one bridge call an observation makes. */
  api: Pick<PreloadApi, "configure">;
  /** The live window snapshot, read again at every decision. */
  snapshot: () => WindowSnapshot;
  /** The controller's patch: publishes and applies its own retirement rules. */
  patch: (value: Partial<WindowSnapshot>) => void;
  /** The controller's `configure`, used for the one automatic verification. */
  configure: (
    command: ProductConfigurationCommand,
    intention: string,
  ) => Promise<Intent>;
  /** Timers and the monotonic clock the 2.5 s deadline is measured against. */
  timers: Readonly<{
    set: (run: () => void, ms: number) => TimerHandle;
    clear: (handle: TimerHandle) => void;
    now: () => number;
  }>;
  /**
   * The shared navigation revision. It is a getter on the controller's single
   * counter, never a copy, so a return attempt is fenced by every navigation.
   */
  navigationRevision: () => number;
  /** The controller's lifecycle flags, read again at every decision. */
  lifecycle: Readonly<{ disposed: () => boolean; booting: () => boolean }>;
  /** Setup effects the controller owns and the observation only triggers. */
  effects: Readonly<{ returnToSetup: () => void; completeSetup: () => void }>;
}>;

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

type ReturnAttempt = Readonly<{
  destination: Destination;
  navigationRevision: number;
  buildId: string | null;
  intention: string;
}>;

/** The 2.5 s host bound, and the delays between bounded passive reads. */
const settleDelayMs = 2_500;
const readDelaysMs = [500, 1_500, 3_000, 5_000, 8_000, 10_000];

/**
 * The automatic-check key a fresh sign-in attempt must forget: the previous
 * check, only while it still belongs to this build and its verification was
 * applied. Null when nothing is stale.
 */
export function staleAutomaticSignInCheck(
  state: WindowSnapshot,
): string | null {
  const prior = state.setupSignInCheck;
  if (
    prior &&
    prior.buildId === state.buildId &&
    state.intents["settings:chatgpt.verify:"]?.state === "applied"
  )
    return `${prior.buildId}:${prior.binding.documentGeneration}`;
  return null;
}

/**
 * The sign-in check a settled verification may retain: only an applied,
 * authenticated readiness that matches an authenticated, settled observation
 * of this very build. Null retains nothing.
 */
export function signInCheckToRetain(
  result: Intent,
  observed: WindowSnapshot["signInObservation"],
  buildId: string | null,
): NonNullable<WindowSnapshot["setupSignInCheck"]> | null {
  if (
    result.state === "applied" &&
    result.chatGptReadiness?.state === "authenticated" &&
    observed?.state === "authenticated" &&
    !observed.pending &&
    observed.binding !== null &&
    observed.buildId === buildId
  )
    return { buildId: observed.buildId, binding: observed.binding };
  return null;
}

/**
 * General configuration publication cannot overwrite this independent read.
 * Navigation retires pending reads. A settled document sample remains visible
 * across Setup/Settings until loss of its document/runtime context.
 */
export function endsSignInReads(
  state: WindowSnapshot,
  change: Partial<WindowSnapshot>,
): boolean {
  return (
    (change.destination !== undefined &&
      state.signInObservation?.pending === true &&
      JSON.stringify(change.destination) !==
        JSON.stringify(state.destination)) ||
    (change.status !== undefined && change.status !== "current") ||
    (change.configuration !== undefined &&
      change.configuration?.status !== "ready") ||
    (change.buildId !== undefined && change.buildId !== state.buildId) ||
    (change.runtime !== undefined && change.runtime !== state.runtime) ||
    change.update?.phase === "applying"
  );
}

export function createSignIn(ports: SignInPorts): SignIn {
  let counter = 0;
  const automaticChecks = new Set<string>();
  let automaticRequested = false;
  let returnAttempt: ReturnAttempt | null = null;
  let settleTimer: TimerHandle | null = null;
  let readTimer: TimerHandle | null = null;
  let readAttempts = 0;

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

  function retire(): void {
    counter++;
    if (settleTimer !== null) ports.timers.clear(settleTimer);
    settleTimer = null;
  }

  function invalidate(): void {
    retire();
    ports.patch({ signInObservation: null });
  }

  // The command's payload is hashed between its asking and this step. A read
  // that began meanwhile, or a check that was kept, is not the one it was asked
  // over and stays.
  function supersede(asked: Asked): void {
    const latest = counter === asked.generation;
    const kept = ports.snapshot().setupSignInCheck !== asked.check;
    if (latest) retire();
    // Told in one step: a read begun on hearing of it is a later one too.
    ports.patch({
      ...(kept ? {} : { setupSignInCheck: null }),
      ...(latest ? { signInObservation: null } : {}),
    });
  }

  function observe(): void {
    const current = ports.snapshot();
    if (
      ports.lifecycle.disposed() ||
      ports.lifecycle.booting() ||
      !observationEntry() ||
      current.status !== "current" ||
      current.runtime !== "ready" ||
      current.update.phase === "applying" ||
      current.configuration?.status !== "ready" ||
      !current.buildId ||
      current.signInObservation?.pending === true
    )
      return;
    const command = ProductConfigurationCommandSchema.safeParse({
      kind: "chatgpt.observe-sign-in",
      observationId: crypto.randomUUID(),
      buildId: current.buildId,
    });
    if (!command.success || command.data.kind !== "chatgpt.observe-sign-in")
      return;
    const request = command.data;
    const startedAt = ports.timers.now();
    const deadlineAt = startedAt + settleDelayMs;
    if (!Number.isFinite(startedAt) || !Number.isFinite(deadlineAt)) return;
    const mine = ++counter;
    const pending = {
      observationId: request.observationId,
      buildId: request.buildId,
      counter: mine,
      pending: true,
      state: "unknown" as const,
      binding: null,
    };
    // Publish the latch before transport; subscriptions/remounts cannot submit it.
    ports.patch({ signInObservation: pending });
    const active = () => {
      const state = ports.snapshot();
      return (
        !ports.lifecycle.disposed() &&
        counter === mine &&
        state.signInObservation === pending &&
        observationEntry() &&
        state.status === "current" &&
        state.runtime === "ready" &&
        state.update.phase !== "applying" &&
        state.configuration?.status === "ready" &&
        state.buildId === request.buildId
      );
    };
    const settle = (raw?: unknown) => {
      if (!active()) return;
      if (settleTimer !== null) ports.timers.clear(settleTimer);
      settleTimer = null;
      const parsed = ProductConfigurationResultSchema.safeParse(raw);
      const evidence =
        parsed.success && parsed.data.ok ? parsed.data.evidence : null;
      const now = ports.timers.now();
      const exact =
        Number.isFinite(now) &&
        now >= startedAt &&
        now < deadlineAt &&
        evidence?.kind === "chatgpt.sign-in-status" &&
        evidence.observationId === request.observationId &&
        evidence.buildId === request.buildId;
      // Never adopt the response's settings snapshot, effect intent or evidence cache.
      ports.patch({
        signInObservation: {
          ...pending,
          pending: false,
          state: exact ? evidence.state : "unknown",
          binding: exact ? evidence.binding : null,
        },
      });
      if (exact && evidence.state === "authenticated") {
        confirm();
        returnAfterConfirmed();
        ports.effects.completeSetup();
      }
      scheduleReads();
    };
    // Host observation is bounded to two seconds. A lost IPC reply also expires;
    // its later delivery cannot revive or settle any original effect UNKNOWN.
    if (!active()) return;
    settleTimer = ports.timers.set(() => settle(), settleDelayMs);
    void (async () => {
      try {
        settle(await ports.api.configure(request));
      } catch {
        settle();
      }
    })();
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

  function resetReads(): void {
    if (readTimer !== null) ports.timers.clear(readTimer);
    readTimer = null;
    readAttempts = 0;
  }

  // Any loaded document can still be hydrating, including within the same
  // build. Bound passive reads per document; never retry a Settings write or
  // an external Send. A signed-out first login keeps its bounded read window.
  function scheduleReads(): void {
    const state = ports.snapshot();
    if (setupSettled() && !refusedSignedOut()) return;
    const saved =
      state.configuration?.status === "ready"
        ? state.configuration.settings.setup.chatgpt.verified !== null ||
          (state.configuration.settings.setup.journey.dismissed &&
            state.configuration.settings.setup.chatgpt.configured)
        : null;
    if (
      ports.lifecycle.disposed() ||
      ports.lifecycle.booting() ||
      readTimer !== null ||
      readAttempts >= 6 ||
      state.route !== "loaded" ||
      state.status !== "current" ||
      state.runtime !== "ready" ||
      (!saved && !currentAttempt()) ||
      state.signInObservation?.pending === true ||
      state.signInObservation?.state === "authenticated" ||
      (state.signInObservation?.state === "signed_out" && !currentAttempt()) ||
      state.update.phase === "applying"
    )
      return;
    const delay = readDelaysMs[readAttempts];
    if (delay === undefined) return;
    // Restored provider sessions can hydrate slowly on a cold launch. These
    // bounded page reads never resend a login, verification or settings write.
    readTimer = ports.timers.set(() => {
      readTimer = null;
      const now = ports.snapshot();
      const verified =
        now.configuration?.status === "ready"
          ? now.configuration.settings.setup.chatgpt.verified !== null ||
            (now.configuration.settings.setup.journey.dismissed &&
              now.configuration.settings.setup.chatgpt.configured)
          : null;
      if (
        ports.lifecycle.disposed() ||
        (!verified && !currentAttempt()) ||
        now.signInObservation?.pending === true ||
        now.signInObservation?.state === "authenticated" ||
        (now.signInObservation?.state === "signed_out" && !currentAttempt()) ||
        now.status !== "current" ||
        now.runtime !== "ready" ||
        now.update.phase === "applying" ||
        now.route !== "loaded"
      )
        return;
      readAttempts++;
      observe();
    }, delay);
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
        generation: counter,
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
      returnAttempt = {
        destination,
        navigationRevision: ports.navigationRevision(),
        buildId: ports.snapshot().buildId,
        intention,
      };
      resetReads();
      scheduleReads();
    },
    clearReturnAttempt() {
      returnAttempt = null;
    },
    supersedeReturnAttempt,
    endReads(state, change) {
      supersedeReturnAttempt(change);
      if (!endsSignInReads(state, change)) return change;
      retire();
      return { ...change, signInObservation: null };
    },
    dispose() {
      retire();
      if (readTimer !== null) ports.timers.clear(readTimer);
      readTimer = null;
    },
  };
}
