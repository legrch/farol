import { setupCompletionAllowed } from "../../checkpoint/completion";
import { isConnectorVerifyKey } from "../../computer/connection/verifying";
import { commandAllowed } from "../../command/admission/allowed";
import type { Intent } from "../../contract/intent";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";

/**
 * The generation key for automatic setup completion, or null while the
 * confirmed checks do not (or no longer) allow completing setup.
 */
export function setupCompletionKey(
  state: WindowSnapshot,
  disposed: boolean,
): string | null {
  if (
    disposed ||
    state.configuration?.status !== "ready" ||
    state.configuration.settings.setup.journey.dismissed ||
    !commandAllowed(state, "setup.progress") ||
    !setupCompletionAllowed(state.configuration.settings, {
      buildId: state.buildId ?? "",
      current:
        state.status === "current" &&
        state.runtime === "ready" &&
        state.update.phase !== "applying",
      signInObservation: state.signInObservation,
      signInCheck: state.setupSignInCheck ?? null,
    })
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
  return key === "settings:chatgpt.verify:" || isConnectorVerifyKey(key);
}

/** Refusals that precede transport may rearm automatic setup completion. */
export function rearmsSetupCompletion(result: Intent): boolean {
  return (
    result.state === "refused" &&
    (result.code === "CURRENT_STATE_REQUIRED" ||
      result.code === "SETUP_INCOMPLETE")
  );
}

export type CompletionPorts = Readonly<{
  snapshot: () => WindowSnapshot;
  disposed: () => boolean;
  configure: RendererFacade["configure"];
}>;

/** Finishes setup by itself, once every check of it is confirmed. */
export function createCompletion(ports: CompletionPorts): () => void {
  const completions = new Set<string>();
  const refusedProofs = new Map<string, string>();
  return function complete(): void {
    const state = ports.snapshot();
    const key = setupCompletionKey(state, ports.disposed());
    if (key === null) return;
    if (completions.has(key)) return;
    const proof = setupCompletionProof(state);
    if (proof === null) return;
    if (refusedProofs.get(key) === proof) return;
    // One completion write after confirmed checks. An uncertain result keeps
    // its original intent; rendering, polling and navigation never repeat it.
    completions.add(key);
    void ports
      .configure(
        { kind: "setup.progress", currentStep: "connect", dismissed: true },
        "settings:setup.progress:",
      )
      .then((result) => {
        // These refusals precede transport or the host's Settings publication.
        // A fresh document observation may rearm them, never the same poll.
        // Unknown replies and potentially published writes keep the old latch.
        if (!rearmsSetupCompletion(result)) return;
        refusedProofs.set(key, proof);
        completions.delete(key);
        complete();
      });
  };
}
