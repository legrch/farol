import { useRef, useState } from "react";
import type { ChatHistoryContext } from "../../../../../src/pkg/ipc/history";
import type { HistoryPage } from "./list";
import { current, nextOffset, previousOffset, type Held } from "./model";
import type { HistoryAnswer, HistoryKey } from "./read";

/** The two operations, already bound to the session that reads. */
export type HistoryReads = Readonly<{
  list(offset: number): Promise<HistoryPage>;
  read(offset: number, key: HistoryKey): Promise<HistoryAnswer>;
}>;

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
  const [page, setPage] = useState<Held<HistoryPage> | null>(null);
  const [answer, setAnswer] = useState<Held<HistoryAnswer> | null>(null);
  const [pending, setPending] = useState(false);
  const [error, setError] = useState("");
  const busy = useRef(false);
  const available = context !== null;
  const visiblePage = current(page, context, epoch);
  const visibleAnswer = visiblePage && current(answer, context, epoch);
  const previous = visiblePage && previousOffset(visiblePage);
  const next = visiblePage && nextOffset(visiblePage);
  async function perform(ask: () => Promise<void>) {
    if (busy.current || !available) return;
    busy.current = true;
    setPending(true);
    setError("");
    try {
      await ask();
    } catch {
      setPage(null);
      setAnswer(null);
      setError(
        "Saved answers are unavailable. Refresh the app state before reading again.",
      );
    } finally {
      busy.current = false;
      setPending(false);
    }
  }
  const turn = (offset: number) =>
    void perform(async () => {
      setPage(null);
      setAnswer(null);
      setPage({ ...(await api.list(offset)), epoch });
    });
  const open = (offset: number, key: HistoryKey) =>
    void perform(async () => {
      setAnswer(null);
      setAnswer({ ...(await api.read(offset, key)), epoch });
    });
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
      {error && <p role="status">{error}</p>}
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
                      onClick={() => open(visiblePage.offset, e.key)}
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
                  onClick={() => turn(previous!)}
                >
                  Previous answers
                </button>
                <button
                  type="button"
                  disabled={pending || next === null}
                  onClick={() => turn(next!)}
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
