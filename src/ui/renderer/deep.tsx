import { useEffect, useRef, useState } from "react";
import { fullCheckNotSent } from "../../../apps/desktop/renderer/fullcheck";
import type { ProductConfigurationEvidence } from "../../pkg/product-settings/contract";
import type { RendererFacade, WindowSnapshot } from "./contract";
import { engineDown } from "../../pkg/ipc/runtime";
import { PreviousSelfTests } from "./previous";

const reading = "Reading earlier results…";
const none = "No earlier Full check is waiting.";
const lost =
  "Farol could not read earlier results. Close this and open it again.";
const unreadable =
  "Farol could not read earlier results. Quit and reopen Farol.";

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

export function DeepTestPrompt({
  snapshot,
  facade,
}: Readonly<{ snapshot: WindowSnapshot; facade: RendererFacade }>) {
  // Every result here is read from the engine.
  if (engineDown(snapshot.engine)) return null;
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
    void facade
      .configure(
        { kind: "chatgpt.deep-test-status" },
        `deep-test:status:${crypto.randomUUID()}`,
      )
      .then(
        (result) =>
          settle(
            result.state === "applied"
              ? none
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
  useEffect(() => {
    const fresh = (held ?? []).filter(
      (attempt) => !delivered.current.has(attempt.operationId),
    );
    if (!fresh.length) return;
    setShown((before) => [...before, ...fresh]);
    for (const { operationId } of fresh) {
      delivered.current.add(operationId);
      void facade
        .configure(
          { kind: "chatgpt.ack-deep-test", operationId },
          `deep-test:ack:${operationId}`,
        )
        .catch(() => undefined);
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
