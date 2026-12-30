import { commandAllowed } from "../../command/admission/allowed";
import type { Intent } from "../../contract/intent";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { refused } from "../../kit/intent";
import type { Begin, Command } from "../../kit/steps";
import { setupChecklist } from "./checklist";

const FINISH = "settings:setup.progress:";

/** Receipts the window's pages still hold, which a gate reads too. */
type Local = (snapshot: WindowSnapshot) => readonly Intent[];

/** Whether setup may be finished now: the one rule for every way to finish. */
export function finishAllowed(
  snapshot: WindowSnapshot,
  local: readonly Intent[] = [],
): boolean {
  return (
    commandAllowed(snapshot, "setup.progress", undefined, local) &&
    setupChecklist(snapshot, snapshot.setupInputsChanged, local).ready
  );
}

/** The window without the mark of the Finish that is being sent. */
function withoutFinish(
  snapshot: WindowSnapshot,
  local: readonly Intent[],
): [WindowSnapshot, readonly Intent[]] {
  const own = (intent: Intent) =>
    intent.id === FINISH && intent.state === "pending";
  return [
    {
      ...snapshot,
      intents: Object.fromEntries(
        Object.entries(snapshot.intents).filter(([, item]) => !own(item)),
      ),
    },
    local.filter((item) => !own(item)),
  ];
}

/**
 * The evidence may change while the command is prepared: read it once more, as
 * the last thing before it is sent.
 */
export const finishSteps =
  (local: Local): Begin<Command<"setup.progress">> =>
  (command, intention) =>
    command.dismissed
      ? {
          prepare: (snapshot) =>
            finishAllowed(...withoutFinish(snapshot, local(snapshot)))
              ? null
              : { ends: refused(intention, "CURRENT_STATE_REQUIRED") },
        }
      : {};

/**
 * The generation key for setup completion, or null while the confirmed checks
 * do not (or no longer) allow completing setup.
 */
export function setupCompletionKey(
  state: WindowSnapshot,
  disposed: boolean,
  local: readonly Intent[] = [],
): string | null {
  if (
    disposed ||
    state.configuration?.status !== "ready" ||
    state.configuration.settings.setup.journey.dismissed ||
    !finishAllowed(state, local)
  )
    return null;
  const settings = state.configuration.settings;
  return `${state.buildId}:${settings.computer.generation}:${settings.connectors.secureMcp.generation}`;
}

/** The document observation that proved sign-in, or null without one. */
export function setupCompletionProof(state: WindowSnapshot): string | null {
  const binding = state.signInObservation?.binding;
  if (!binding) return null;
  return `${binding.documentGeneration}:${binding.sequence}`;
}

/** An intention whose applied result can complete the guided setup. */
export function completesSetupKey(key: string): boolean {
  return key === "settings:chatgpt.verify:";
}

/** Refusals that precede transport may rearm automatic setup completion. */
export function rearmsSetupCompletion(result: Intent): boolean {
  return (
    result.state === "refused" &&
    (result.code === "CURRENT_STATE_REQUIRED" ||
      result.code === "SETUP_INCOMPLETE")
  );
}

type CompletionPorts = Readonly<{
  snapshot: () => WindowSnapshot;
  disposed: () => boolean;
  local: Local;
  configure: RendererFacade["configure"];
}>;

export type Completion = Readonly<{
  /** Finishes setup by itself, once every check of it is confirmed. */
  complete(): void;
  /** The owner's Finish; null where setup may not be finished. */
  finish(): Promise<Intent | null>;
}>;

/** The window's one Finish, whoever asks for it. */
export function createCompletion(ports: CompletionPorts): Completion {
  // What was last sent for each generation, and on which proof.
  const sent = new Map<string, { proof: string; result: Intent | null }>();
  let running: Promise<Intent> | null = null;

  function send(owner: boolean): Promise<Intent | null> {
    if (running) return running;
    const state = ports.snapshot();
    const key = setupCompletionKey(state, ports.disposed(), ports.local(state));
    const proof = setupCompletionProof(state);
    if (key === null || proof === null) return Promise.resolve(null);
    const earlier = sent.get(key);
    // An uncertain result keeps its original intent and is never repeated. The
    // owner may press again after a definite answer. By itself the window sends
    // again only after a refusal that preceded transport, on a new proof.
    if (
      earlier?.result &&
      (earlier.result.state === "unknown" ||
        (!owner &&
          (earlier.proof === proof || !rearmsSetupCompletion(earlier.result))))
    )
      return Promise.resolve(earlier.result);
    let settle!: (result: Intent) => void;
    const shared = new Promise<Intent>((done) => {
      settle = done;
    });
    // Held before the command publishes anything that could ask again.
    running = shared;
    sent.set(key, { proof, result: null });
    void ports
      .configure(
        { kind: "setup.progress", currentStep: "connect", dismissed: true },
        FINISH,
      )
      .then((result) => {
        running = null;
        // Stopped before sending: nothing is held once that evidence changes.
        const now = ports.snapshot();
        if (
          result.state === "refused" &&
          result.code === "CURRENT_STATE_REQUIRED" &&
          !finishAllowed(now, ports.local(now))
        )
          sent.delete(key);
        else sent.set(key, { proof, result });
        settle(result);
        // A fresh document observation may have arrived meanwhile.
        if (rearmsSetupCompletion(result)) complete();
      });
    return shared;
  }

  function complete(): void {
    void send(false);
  }

  return { complete, finish: () => send(true) };
}
