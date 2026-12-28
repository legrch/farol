import type { Ref } from "react";
import { useEffect, useRef, useState, useImperativeHandle } from "react";
import type { RecoveryArchiveEntry } from "../../../ipc/chat/archive";
import type { ArchivePage } from "./list";
import { appendPage, checkCopy } from "./model";
import type { ArchiveCopy } from "./read";

/** The two operations, already bound to the session that reads. */
export type ArchiveReads = Readonly<{
  list(after: string): Promise<ArchivePage>;
  read(key: string, digest: string): Promise<ArchiveCopy>;
}>;
type Phase = "idle" | "loading" | "reading" | "ready" | "unknown";
export function StoredReplies({
  api,
  available,
  starting,
  otherBusy,
  onBusy,
  context = "recovery",
  checkRef,
  onChecked,
}: {
  api: ArchiveReads;
  available: boolean;
  starting: boolean;
  otherBusy: boolean;
  onBusy(value: boolean): void;
  context?: "recovery" | "retired";
  checkRef?: Ref<{ check(): void }>;
  onChecked?(status: "inspected" | "refused" | "unavailable" | "unknown"): void;
}) {
  const [rows, setRows] = useState<RecoveryArchiveEntry[]>([]);
  const [next, setNext] = useState("");
  const [loaded, setLoaded] = useState(false);
  const [unresolved, setUnresolved] = useState(false);
  const [reply, setReply] = useState<ArchiveCopy | null>(null);
  const [phase, setPhase] = useState<Phase>("idle");
  const epoch = useRef(0),
    pending = useRef(false);
  useEffect(() => {
    const current = ++epoch.current;
    return () => {
      epoch.current = current + 1;
    };
  }, [api]);
  const failed = phase === "unknown";
  const busy = phase === "loading" || phase === "reading";
  const disabled = !available || busy || otherBusy || failed;
  const perform = async (selected?: RecoveryArchiveEntry) => {
    if (
      disabled ||
      pending.current ||
      (selected && reply?.summary.key === selected.key)
    )
      return;
    if (!selected && loaded && next === "") return;
    const current = epoch.current;
    pending.current = true;
    onBusy(true);
    setPhase(selected ? "reading" : "loading");
    const after = loaded ? next : "";
    try {
      if (selected) {
        const copy = await api.read(selected.key, selected.digest);
        if (epoch.current !== current) return;
        setReply(checkCopy(selected, copy));
      } else {
        const page = await api.list(after);
        if (epoch.current !== current) return;
        setRows(appendPage(rows, page));
        setNext(page.next);
        setUnresolved(unresolved || page.unresolved);
        setLoaded(true);
      }
      setPhase("ready");
      onChecked?.("inspected");
    } catch {
      if (epoch.current === current) {
        setPhase("unknown");
        onChecked?.("unknown");
      }
    } finally {
      pending.current = false;
      if (epoch.current === current) onBusy(false);
    }
  };
  useImperativeHandle(checkRef, () => ({
    check: () => {
      if (failed) onChecked?.("unknown");
      else if (!available) onChecked?.("unavailable");
      else if (loaded) onChecked?.("inspected");
      else void perform();
    },
  }));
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
      {context === "retired" ? (
        <p className="recovery-note">
          Copies preserved from interrupted app sessions are available here
          separately from confirmed saved answers.
        </p>
      ) : null}
      {starting ? (
        <p role="status">Starting the stored reply reader…</p>
      ) : !available ? (
        <p role="status">
          {context === "recovery"
            ? "Stored replies are unavailable for this recovery session. Original records remain in place."
            : "Stored replies are unavailable in this app session. Original records remain in place."}
        </p>
      ) : null}
      {!loaded ? (
        <button
          type="button"
          disabled={disabled}
          onClick={() => void perform()}
        >
          Load stored replies
        </button>
      ) : null}
      {busy ? (
        <p role="status">
          {phase === "reading"
            ? "Reading the stored copy…"
            : "Reading stored replies…"}
        </p>
      ) : null}
      {failed ? (
        <p role="alert">
          This stored read could not be confirmed. The reader is paused and
          original records remain in place.{" "}
          {context === "recovery"
            ? "You can inspect available workspaces or Quit."
            : "Other app functions remain independent of this reader."}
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
                onClick={() => void perform(entry)}
              >
                <span>Stored reply {index + 1}</span>
                <small>{entry.conversationId || entry.resultId}</small>
              </button>
            </li>
          ))}
        </ul>
      ) : null}
      {loaded && next !== "" ? (
        <button
          type="button"
          disabled={disabled}
          onClick={() => void perform()}
        >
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
