// The Full check as the window's frame holds it: what it says outlives the
// sheet that asks for it, and so does the run under way.
import { useRef, useState } from "react";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { clearEarlierResult } from "./clear";
import { clearOffered, fullCheckSaid } from "./fullcheck";
import { runFullCheck } from "./send";

export function useFullCheck(facade: RendererFacade, snapshot: WindowSnapshot) {
  const intent = Object.values(snapshot.intents)
    .filter((entry) => entry.id.startsWith("deep-test:run:"))
    .at(-1);
  const busy = useRef(false);
  // The chat each Full check was asked in, by operation ID. A chat with no task
  // is "", which the window keeps showing until the owner leaves it.
  const [askedIn] = useState(() => new Map<string, string>());
  const asked = intent && askedIn.get(intent.id.slice("deep-test:run:".length));
  const elsewhere =
    asked !== undefined && asked !== snapshot.destination.taskId;
  const [earlierResult, setEarlierResult] = useState<{
    refusal: string;
    state: "clearing" | "cleared" | "kept";
  } | null>(null);
  const earlier =
    earlierResult?.refusal === intent?.id ? earlierResult?.state : undefined;
  const clear = async (refusal: string) => {
    setEarlierResult({ refusal, state: "clearing" });
    const cleared = await clearEarlierResult(facade);
    setEarlierResult({ refusal, state: cleared ? "cleared" : "kept" });
  };
  return {
    intent,
    run: () => {
      const { taskId } = snapshot.destination;
      const operationId = runFullCheck({ busy, facade }, taskId);
      if (operationId) askedIn.set(operationId, taskId);
    },
    said: fullCheckSaid(intent, earlier, elsewhere),
    step:
      intent && clearOffered(intent, earlier)
        ? {
            label: "Clear earlier result",
            run: () => {
              if (!earlier) void clear(intent.id);
            },
          }
        : undefined,
  };
}
