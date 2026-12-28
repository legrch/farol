import { useEffect, useRef, useState } from "react";
import { fullCheckNotSent } from "./fullcheck";
import type { ProductConfigurationEvidence } from "../../../../../src/pkg/product-settings/contract";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { engineDown } from "../../../../../src/pkg/ipc/runtime";
import { PreviousSelfTests } from "../selftest/previous";

const reading = "Reading earlier results…";
const none = "No earlier Full check is waiting.";
const lost =
  "Farol could not read earlier results. Close this and open it again.";
const unreadable =
  "Farol could not read earlier results. Quit and reopen Farol.";

// Other ChatGPT work refuses an acknowledgement, and that work ends.
const againAfterMs = 4_000;
const timesAgain = 30;

type Attempt = Extract<
  ProductConfigurationEvidence,
  { kind: "chatgpt.deep-test-status" }
>["attempts"][number];

function ended(attempt: Attempt) {
  if (attempt.state === "send_requested" || attempt.state === "completed")
    return "A Full check was sent to ChatGPT. Its answer is in that chat.";
  if (attempt.state === "outcome_unknown")
    return "Could not confirm whether a Full check was sent. Check that chat; you can run it again.";
  return fullCheckNotSent(attempt.code);
}

type PromptProps = Readonly<{
  snapshot: WindowSnapshot;
  facade: RendererFacade;
}>;

export function DeepTestPrompt(props: PromptProps) {
  // Every result here is read from the engine. It can stop while the sheet is
  // open, so the hooks live below this return.
  return engineDown(props.snapshot.engine) ? null : (
    <EarlierResults {...props} />
  );
}

function EarlierResults({ snapshot, facade }: PromptProps) {
  const evidence = snapshot.evidence?.value;
  const held =
    evidence?.kind === "chatgpt.deep-test-status"
      ? evidence.attempts
      : undefined;
  // Why nothing is listed yet. A journal Farol cannot read needs a restart; a
  // lost reply only another read.
  const [read, setRead] = useState(reading);
  const [shown, setShown] = useState<readonly Attempt[]>([]);
  const delivered = useRef(new Set<string>());
  useEffect(() => {
    let live = true;
    const settle = (next: string) => {
      if (live) setRead(next);
    };
    const before = facade.getSnapshot().evidence;
    // A newer request can overtake the reply, and its attempts are then not
    // taken: none are waiting only where this read's results arrived.
    const arrived = () => {
      const after = facade.getSnapshot().evidence;
      return (
        after !== before && after?.value.kind === "chatgpt.deep-test-status"
      );
    };
    void facade
      .configure(
        { kind: "chatgpt.deep-test-status" },
        `deep-test:status:${crypto.randomUUID()}`,
      )
      .then(
        (result) =>
          settle(
            result.state === "applied"
              ? arrived()
                ? none
                : lost
              : result.code === "CHATGPT_TASK_JOURNAL_FAILED"
                ? unreadable
                : lost,
          ),
        () => settle(lost),
      );
    return () => {
      live = false;
    };
  }, [facade]);
  // A result shown here is delivered. The owner is never asked to confirm it.
  const retries = useRef(new Set<ReturnType<typeof setTimeout>>());
  const shownHere = useRef(true);
  useEffect(() => {
    shownHere.current = true;
    const waiting = retries.current;
    return () => {
      shownHere.current = false;
      for (const timer of waiting) clearTimeout(timer);
      waiting.clear();
    };
  }, []);
  useEffect(() => {
    const fresh = (held ?? []).filter(
      (attempt) => !delivered.current.has(attempt.operationId),
    );
    if (!fresh.length) return;
    setShown((before) => [...before, ...fresh]);
    // Only a refusal is sent again: an unknown outcome never is.
    const acknowledge = (operationId: string, left: number) => {
      void facade
        .configure(
          { kind: "chatgpt.ack-deep-test", operationId },
          `deep-test:ack:${operationId}`,
        )
        .then((result) => {
          if (
            !shownHere.current ||
            left === 0 ||
            result.state !== "refused" ||
            result.code !== "CHATGPT_TASK_IN_PROGRESS"
          )
            return;
          const timer = setTimeout(() => {
            retries.current.delete(timer);
            acknowledge(operationId, left - 1);
          }, againAfterMs);
          retries.current.add(timer);
        })
        .catch(() => undefined);
    };
    for (const { operationId } of fresh) {
      delivered.current.add(operationId);
      acknowledge(operationId, timesAgain);
    }
  }, [held, facade]);
  return (
    <section>
      {shown.map((attempt) => (
        <p key={attempt.operationId}>{ended(attempt)}</p>
      ))}
      {!shown.length && <p role="status">{read}</p>}
      <PreviousSelfTests
        facade={facade}
        workspaces={
          snapshot.configuration?.status === "ready"
            ? snapshot.configuration.settings.computer.workspaces
            : []
        }
      />
    </section>
  );
}
