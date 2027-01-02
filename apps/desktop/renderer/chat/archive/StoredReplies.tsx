import { useArchiveReader } from "./reader";
import type { ArchiveReads } from "./reads";

export function StoredReplies({
  api,
  available,
}: {
  api: ArchiveReads;
  available: boolean;
}) {
  const {
    rows,
    reply,
    unresolved,
    loaded,
    hasMore,
    busy,
    reading,
    failed,
    disabled,
    load,
    open,
  } = useArchiveReader(api, available);
  return (
    <section
      className="recovery-archive"
      aria-labelledby="stored-replies-title"
    >
      <h3 id="stored-replies-title">Stored replies</h3>
      <p className="recovery-note">
        These are stored copies. Previous outcomes remain unconfirmed; nothing
        will be sent or repeated.
      </p>
      <p className="recovery-note">
        Copies preserved from interrupted app sessions are available here
        separately from confirmed saved answers.
      </p>
      {!available ? (
        <p role="status">
          Stored replies are unavailable in this app session. Original records
          remain in place.
        </p>
      ) : null}
      {!loaded ? (
        <button type="button" disabled={disabled} onClick={load}>
          Load stored replies
        </button>
      ) : null}
      {busy ? (
        <p role="status">
          {reading ? "Reading the stored copy…" : "Reading stored replies…"}
        </p>
      ) : null}
      {failed ? (
        <p role="alert">
          This stored read could not be confirmed. The reader is paused and
          original records remain in place. Other app functions remain
          independent of this reader.
        </p>
      ) : null}
      {loaded && rows.length === 0 ? (
        <p>No readable stored replies were found in this observation.</p>
      ) : null}
      {unresolved ? (
        <p className="recovery-note">
          Some records remain unresolved or cannot be displayed.
        </p>
      ) : null}
      {rows.length > 0 ? (
        <ul className="recovery-reply-list" aria-label="Stored reply copies">
          {rows.map((entry, index) => (
            <li key={entry.key}>
              <button
                type="button"
                aria-label={`Open stored reply ${index + 1}`}
                aria-pressed={reply?.summary.key === entry.key}
                disabled={disabled}
                onClick={() => open(entry)}
              >
                <span>Stored reply {index + 1}</span>
                <small>{entry.conversationId || entry.resultId}</small>
              </button>
            </li>
          ))}
        </ul>
      ) : null}
      {hasMore ? (
        <button type="button" disabled={disabled} onClick={load}>
          Load more replies
        </button>
      ) : null}
      {reply ? (
        <div className="recovery-stored-copy">
          <div className="recovery-section-heading">
            <h3>Stored copy</h3>
            <span>Outcome unconfirmed</span>
          </div>
          <div
            className="recovery-copy-text"
            role="region"
            aria-label="Stored reply text"
            tabIndex={0}
          >
            <pre>{reply.text}</pre>
          </div>
          {reply.text === "" ? (
            <p className="recovery-note">This stored reply is empty.</p>
          ) : null}
        </div>
      ) : null}
    </section>
  );
}
