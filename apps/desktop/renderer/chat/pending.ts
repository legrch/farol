import { useRef, useState } from "react";
import { fencingIntents } from "../command/admission/fences";
import type { WindowSnapshot } from "../contract/snapshot";
import { fenced } from "./conversation/model";
import { fenced as directFenced } from "./direct/model";
import type { Prepared } from "./readonly/prepare";

type Skipped = { readonly kind: "skipped" };
type Sent = Exclude<Prepared, Skipped>;

/** The ref closes the gap before React renders. Only the window retains intents. */
export function usePending(
  snapshot: WindowSnapshot,
  screen: "direct" | "readonly",
) {
  const busy = useRef(false);
  const [phase, setPhase] = useState<"idle" | "pending" | "uncertain">("idle");
  const [message, setMessage] = useState("");
  const pending = phase === "pending";
  const uncertain = phase === "uncertain";
  const blocked =
    uncertain ||
    (screen === "direct" ? directFenced(snapshot) : fenced(snapshot));
  const outcomeUnknown =
    uncertain ||
    (screen === "readonly" &&
      fencingIntents(snapshot).some((intent) => intent.state === "unknown"));

  async function perform<Result extends Sent>(
    ask: (sending: () => void) => Promise<Result | Skipped>,
    words: (outcome: Result) => string | null,
    doing?: string,
  ): Promise<Result | Skipped> {
    if (busy.current || uncertain) return { kind: "skipped" };
    let sent = false;
    let lost = false;
    try {
      const outcome = await ask(() => {
        sent = true;
        busy.current = true;
        setPhase("pending");
        if (doing !== undefined) setMessage(doing);
      });
      if (outcome.kind === "skipped") return outcome;
      // Direct chat relies on the window's receipt. A file preview also holds
      // its controls if the reply was lost before a receipt reached the view.
      lost =
        screen === "readonly" &&
        (outcome.kind === "lost" ||
          (outcome.kind === "answered" && outcome.result.state === "unknown"));
      const sentence = words(outcome);
      if (sentence !== null) setMessage(sentence);
      return outcome;
    } finally {
      if (sent) {
        busy.current = false;
        setPhase(lost ? "uncertain" : "idle");
      }
    }
  }

  return {
    pending,
    blocked,
    paused: pending || blocked,
    outcomeUnknown,
    message,
    perform,
  };
}
