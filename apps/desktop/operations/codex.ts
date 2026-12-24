import type { probeCodexHost } from "../provider/probe";
import type { OperationsRecorder } from "../renderer/operations-contract";

export type CodexRefusal = Readonly<{ code: string; version: string | null }>;

/** What the baseline inspector refused, where that is why a probe failed. */
export function codexRefusal(error: unknown): CodexRefusal | null {
  return (
    (error as Readonly<{ refused?: CodexRefusal }> | null)?.refused ?? null
  );
}

/** One support row for the first inspector that refused a host, in the order
 * they run: its kind names the inspector and its code the check. A host every
 * inspector accepts writes none. */
export function recordedCodexProbe(
  recorder: () => Pick<OperationsRecorder, "record">,
  probe: typeof probeCodexHost,
): typeof probeCodexHost {
  return async (input, dependencies) => {
    const started = performance.now();
    const row = (
      inspector: "base" | "handoff" | "followup" | "message" | "interrupt",
      code: string,
    ) =>
      recorder().record(
        { source: "Codex", kind: `host.codex-${inspector}-schema`, target: {} },
        code === "CODEX_HOST_TASK_SOURCE_UNCONFIRMED" ? "unknown" : "refused",
        code,
        performance.now() - started,
      );
    let result;
    try {
      result = await probe(input, dependencies);
    } catch (error) {
      const refused = codexRefusal(error);
      if (refused) row("base", refused.code);
      throw error;
    }
    const { handoff, followup } = result.taskSource;
    const { message, interrupt } = result.taskControlsRefused;
    if (handoff.status === "unavailable") row("handoff", handoff.code);
    else if (followup.status === "unavailable") row("followup", followup.code);
    else if (message) row("message", message);
    else if (interrupt) row("interrupt", interrupt);
    return result;
  };
}
