import { useTurnControls, type ReadConversationProps } from "./controls";
import { full } from "./model";
import { CurrentTurn } from "./CurrentTurn";
import { PreviousTurns } from "./PreviousTurns";

export type { ReadConversationProps };

/** The window retains the turn and the unsent draft across screen changes. */
export function ReadConversation(props: ReadConversationProps) {
  const {
    title = "Read conversation",
    view,
    history,
    text,
    busy,
    blocked,
  } = props;
  const {
    field,
    label,
    pending,
    failure,
    offerDisabled,
    followEnabled,
    acknowledge,
    follow,
  } = useTurnControls(props);
  return (
    <section className="settings-group" aria-label={title}>
      <h2>{title}</h2>
      {history.length > 0 && <PreviousTurns history={history} />}
      <CurrentTurn
        view={view}
        label={label}
        text={text}
        offerDisabled={offerDisabled}
        onAcknowledge={acknowledge}
      />
      <label className="field">
        Follow-up message
        <textarea {...field} />
      </label>
      <p className="description">
        Follow becomes available when the current turn is ready. Use a nonblank
        prompt of at most 8192 UTF-8 bytes.
      </p>
      {full(history) && (
        <p role="status">
          The retained conversation has reached its turn limit.
        </p>
      )}
      <div className="control-row">
        <button
          type="button"
          className="primary"
          disabled={!followEnabled}
          onClick={follow}
        >
          Send follow-up
        </button>
      </div>
      {(blocked || busy || pending) && (
        <p role="status">Conversation actions are paused.</p>
      )}
      {failure && <p role="alert">{failure}</p>}
    </section>
  );
}
