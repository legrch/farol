import type { ChatHistoryContext } from "../../../ipc/chat/history";
import { useHistoryReader } from "./reader";
import type { HistoryReads } from "./reads";

/** Explicit local reads only. Unmounting never ACKs, resumes or creates work. */
export function ChatHistory({
  api,
  context,
  epoch,
}: {
  api: HistoryReads;
  /** null where saved answers are unavailable. */
  context: ChatHistoryContext | null;
  epoch: number;
}) {
  const {
    available,
    pending,
    failed,
    visiblePage,
    visibleAnswer,
    previous,
    next,
    turn,
    open,
  } = useHistoryReader(api, context, epoch);
  return (
    <section className="settings-group" aria-label="Saved Chat answers">
      <div className="section-heading">
        <h2>Saved Chat answers</h2>
        <button
          type="button"
          disabled={!available || pending}
          onClick={() => turn(0)}
        >
          Load saved answers
        </button>
      </div>
      <p className="description">
        Read answers retained before the last clean restart. These saved answers
        cannot be continued here.
      </p>
      {!available && (
        <p role="status">
          Saved answers are unavailable in the current app state.
        </p>
      )}
      {pending && <p role="status">Reading saved answers…</p>}
      {failed && (
        <p role="status">
          Saved answers are unavailable. Refresh the app state before reading
          again.
        </p>
      )}
      {visiblePage && (
        <>
          {visiblePage.total === 0 ? (
            <p>No saved answers from an earlier app session.</p>
          ) : (
            <>
              <p>
                {visiblePage.offset + 1}–
                {visiblePage.offset + visiblePage.entries.length} of{" "}
                {visiblePage.total} saved answers
              </p>
              <ul>
                {visiblePage.entries.map((e) => (
                  <li
                    key={JSON.stringify([
                      e.key.backendGeneration,
                      e.key.operationId,
                    ])}
                  >
                    <button
                      type="button"
                      disabled={pending}
                      onClick={() => open(e.key)}
                    >
                      Read turn {e.turnGeneration}
                    </button>
                    <span className="description"> · {e.conversationId}</span>
                  </li>
                ))}
              </ul>
              <div className="control-row">
                <button
                  type="button"
                  disabled={pending || previous === null}
                  onClick={() => turn(previous)}
                >
                  Previous answers
                </button>
                <button
                  type="button"
                  disabled={pending || next === null}
                  onClick={() => turn(next)}
                >
                  Next answers
                </button>
              </div>
            </>
          )}
        </>
      )}
      {visibleAnswer && (
        <article
          aria-label="Saved answer"
          data-result-id={visibleAnswer.entry.resultId}
        >
          <h3>Turn {visibleAnswer.entry.turnGeneration}</h3>
          <p
            className="notice"
            style={{ whiteSpace: "pre-wrap", overflowWrap: "anywhere" }}
          >
            {visibleAnswer.text}
          </p>
          <details>
            <summary>Details</summary>
            <p>Conversation: {visibleAnswer.entry.conversationId}</p>
            <p>Result: {visibleAnswer.entry.resultId}</p>
          </details>
        </article>
      )}
    </section>
  );
}
