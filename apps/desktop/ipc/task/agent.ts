// An Agent of an earlier version that still runs, or whose result was never
// taken: a Cancel records it as unknown, and until then the task cannot close.
export function agentOwesResult(
  agent: Readonly<{ phase: string; parentDelivery: string }> | null | undefined,
): boolean {
  return (
    agent?.phase === "running" ||
    (agent?.phase === "completed" && agent.parentDelivery !== "acknowledged")
  );
}
