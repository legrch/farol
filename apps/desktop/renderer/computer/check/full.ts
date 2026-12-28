// The Full check as the window's frame holds it: what it says outlives the
// sheet that asks for it, and so does the run under way.
import { useRef, useState } from "react";
import type {
  RendererFacade,
  WindowSnapshot,
} from "../../../../../src/ui/renderer/contract";
import { clearEarlierResult } from "./clear";
import { clearOffered, fullCheckSaid } from "./fullcheck";
import { runFullCheck } from "./send";

export function useFullCheck(facade: RendererFacade, snapshot: WindowSnapshot) {
  const intent = Object.values(snapshot.intents)
    .filter((entry) => entry.id.startsWith("deep-test:run:"))
    .at(-1);
  const busy = useRef(false);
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
    run: () => runFullCheck({ busy, facade }, snapshot.destination.taskId),
    said: fullCheckSaid(intent, earlier),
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
