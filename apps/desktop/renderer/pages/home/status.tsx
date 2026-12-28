// The connection's status, with its details.
import type { RendererFacade } from "../../../../../src/ui/renderer/contract";
import type { Status } from "./model";

export function StatusCard({
  status,
  onCheck,
  facade,
}: {
  status: Status;
  onCheck: () => void;
  facade: RendererFacade;
}) {
  return (
    <section className="home-status-card" aria-label="Connection status">
      <span
        className="home-working-mark"
        data-attention={status.attention || undefined}
        aria-hidden="true"
      >
        {status.mark}
      </span>
      <div>
        <h2>{status.title}</h2>
        <p>
          {"said" in status.text ? (
            status.text.said
          ) : (
            <>
              {status.text.summary} · {status.text.workspaces}{" "}
              {status.text.noun}
            </>
          )}
        </p>
        <details className="home-connection-details">
          <summary>Connection details</summary>
          <p>Local connection checked {status.checked}.</p>
          {status.verification && (
            <p>
              {status.verification.name}: {status.verification.when}
            </p>
          )}
          {status.check && (
            <button disabled={status.check.disabled} onClick={() => onCheck()}>
              Check local connection
            </button>
          )}
        </details>
      </div>
      {status.review && (
        <button
          onClick={() =>
            facade.navigate({
              area: "setup",
              setupStep: status.review!.step,
            })
          }
        >
          {status.review.label}
        </button>
      )}
    </section>
  );
}
