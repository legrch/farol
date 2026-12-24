import type { RendererFacade, WindowSnapshot } from "./contract";
import { engineDown } from "../../pkg/ipc/runtime";
import { PreviousSelfTests } from "./previous";

export function DeepTestPrompt({
  snapshot,
  facade,
}: Readonly<{ snapshot: WindowSnapshot; facade: RendererFacade }>) {
  // Every result here is read from the engine.
  if (engineDown(snapshot.engine)) return null;
  const evidence = snapshot.evidence?.value;
  const attempts =
    evidence?.kind === "chatgpt.deep-test-status" ? evidence.attempts : [];
  return (
    <section>
      <button
        type="button"
        onClick={() =>
          void facade.configure(
            { kind: "chatgpt.deep-test-status" },
            `deep-test:status:${crypto.randomUUID()}`,
          )
        }
      >
        Review test results
      </button>
      {attempts.map((attempt) => (
        <div key={attempt.operationId}>
          <p>
            {attempt.state} · {attempt.operationId}
            {attempt.code ? ` · ${attempt.code}` : ""}
          </p>
          <button
            type="button"
            onClick={() =>
              void facade.configure(
                {
                  kind: "chatgpt.ack-deep-test",
                  operationId: attempt.operationId,
                },
                `deep-test:ack:${attempt.operationId}`,
              )
            }
          >
            Acknowledge result
          </button>
        </div>
      ))}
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
