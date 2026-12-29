import type { Intent } from "../contract/intent";
import type { Outcome } from "./conversation/model";

/** Dispatch once after the sending latch. A lost reply leaves the effect unknown. */
export async function submit(
  dispatch: () => Promise<Intent>,
  onApplied?: () => void,
): Promise<Outcome> {
  try {
    const result = await dispatch();
    if (result.state === "applied") onApplied?.();
    return { kind: "answered", result };
  } catch {
    return { kind: "lost" };
  }
}
