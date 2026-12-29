import { useEffect, useRef, useState } from "react";
import type { RecoveryArchiveEntry } from "../../../ipc/chat/archive";
import { appendPage, checkCopy } from "./model";
import type { ArchiveCopy } from "./read";
import type { ArchiveReads } from "./reads";

type Phase = "idle" | "loading" | "reading" | "ready" | "unknown";
export function useArchiveReader(api: ArchiveReads, available: boolean) {
  const [rows, setRows] = useState<RecoveryArchiveEntry[]>([]);
  // null before the first page, an empty cursor after the last page.
  const [next, setNext] = useState<string | null>(null);
  const [unresolved, setUnresolved] = useState(false);
  const [reply, setReply] = useState<ArchiveCopy | null>(null);
  const [phase, setPhase] = useState<Phase>("idle");
  const epoch = useRef(0);
  const pending = useRef(false);

  useEffect(() => {
    const current = ++epoch.current;
    return () => {
      epoch.current = current + 1;
    };
  }, [api]);

  const failed = phase === "unknown";
  const busy = phase === "loading" || phase === "reading";
  const disabled = !available || busy || failed;

  async function perform(selected?: RecoveryArchiveEntry) {
    if (
      disabled ||
      pending.current ||
      (selected && reply?.summary.key === selected.key)
    )
      return;
    if (!selected && next === "") return;
    const current = epoch.current;
    pending.current = true;
    setPhase(selected ? "reading" : "loading");
    try {
      if (selected) {
        const copy = await api.read(selected.key, selected.digest);
        if (epoch.current !== current) return;
        setReply(checkCopy(selected, copy));
      } else {
        const page = await api.list(next ?? "");
        if (epoch.current !== current) return;
        setRows(appendPage(rows, page));
        setNext(page.next);
        setUnresolved(unresolved || page.unresolved);
      }
      setPhase("ready");
    } catch {
      if (epoch.current === current) setPhase("unknown");
    } finally {
      pending.current = false;
    }
  }

  return {
    rows,
    reply,
    unresolved,
    loaded: next !== null,
    hasMore: next !== null && next !== "",
    busy,
    reading: phase === "reading",
    failed,
    disabled,
    load: () => void perform(),
    open: (entry: RecoveryArchiveEntry) => void perform(entry),
  };
}
