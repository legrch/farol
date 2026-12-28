import { Fragment } from "react";
import type { ReadConversationView } from "../../../../../src/pkg/product-settings/conversation";
import type { ReadConversationTurn } from "./state";

/** Text shown as it came: its line breaks and nothing of it as markup. */
function plainText(text: string) {
  return text.split("\n").map((line, index) => (
    <Fragment key={index}>
      {index > 0 && <br />}
      {line}
    </Fragment>
  ));
}

export function PreviousTurns({
  history,
}: Readonly<{ history: readonly ReadConversationTurn[] }>) {
  return (
    <section aria-label="Previous turns">
      <h3>Previous turns</h3>
      {history.map((turn) => (
        <p className="notice" key={turn.view.handleId}>
          {plainText(turn.view.result?.text ?? turn.text)}
        </p>
      ))}
    </section>
  );
}

/** The latest turn: its answer, what was confirmed of it and its result's ACK. */
export function CurrentTurn({
  view,
  label,
  text,
  offerDisabled,
  onAcknowledge,
}: Readonly<{
  view: ReadConversationView | null;
  label: string | null;
  text: string;
  offerDisabled: boolean;
  onAcknowledge(): void;
}>) {
  return (
    <section
      aria-label="Current Chat turn"
      data-handle-id={view?.handleId}
      data-turn-id={view?.binding.turnId}
      data-task-id={view?.binding.taskId}
      data-conversation-id={view?.conversationId}
      data-cursor={view?.cursor}
      data-phase={view?.phase}
      data-follow-ready={view?.followReady}
    >
      <p role="status">
        {view
          ? (label ??
            "The turn state is unknown. Automatic observation is paused.")
          : "No current turn is available."}
      </p>
      <p className="notice" aria-label="Chat answer">
        {plainText(view?.result?.text ?? text)}
      </p>
      {view && (
        <>
          {view.result && (
            <p>
              {view.result.complete ? "Result complete." : "Result incomplete."}
            </p>
          )}
          <dl>
            <dt>Result acknowledgement</dt>
            <dd>
              {view.result
                ? view.result.acknowledged
                  ? "Acknowledged"
                  : "Not acknowledged"
                : "No result offered"}
            </dd>
            <dt>Delivery acknowledgement</dt>
            <dd>{view.deliveryAcknowledged ? "Confirmed" : "Not confirmed"}</dd>
            <dt>Lifecycle settlement</dt>
            <dd>{view.lifecycleSettled ? "Settled" : "Not settled"}</dd>
            <dt>Resource release</dt>
            <dd>{view.released ? "Released" : "Not released"}</dd>
          </dl>
        </>
      )}
      <div className="control-row">
        <button type="button" disabled={offerDisabled} onClick={onAcknowledge}>
          Acknowledge result
        </button>
      </div>
    </section>
  );
}
