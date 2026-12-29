import { useRef, useState } from "react";
import type { ChatHistoryContext } from "../../../ipc/chat/history";
import type { HistoryPage } from "./list";
import { current, nextOffset, previousOffset, type Held } from "./model";
import type { HistoryAnswer, HistoryKey } from "./read";
import type { HistoryReads } from "./reads";

export function useHistoryReader(
  api: HistoryReads,
  context: ChatHistoryContext | null,
  epoch: number,
) {
  const [page, setPage] = useState<Held<HistoryPage> | null>(null);
  const [answer, setAnswer] = useState<Held<HistoryAnswer> | null>(null);
  const [phase, setPhase] = useState<"idle" | "pending" | "failed">("idle");
  const busy = useRef(false);
  const available = context !== null;
  const visiblePage = current(page, context, epoch);
  const visibleAnswer = visiblePage && current(answer, context, epoch);
  const previous = visiblePage && previousOffset(visiblePage);
  const next = visiblePage && nextOffset(visiblePage);

  async function perform(ask: () => Promise<void>) {
    if (busy.current || !available) return;
    busy.current = true;
    setPhase("pending");
    try {
      await ask();
      setPhase("idle");
    } catch {
      setPage(null);
      setAnswer(null);
      setPhase("failed");
    } finally {
      busy.current = false;
    }
  }

  function turn(offset: number | null) {
    if (offset === null) return;
    void perform(async () => {
      setPage(null);
      setAnswer(null);
      setPage({ ...(await api.list(offset)), epoch });
    });
  }

  function open(key: HistoryKey) {
    if (!visiblePage) return;
    void perform(async () => {
      setAnswer(null);
      setAnswer({ ...(await api.read(visiblePage.offset, key)), epoch });
    });
  }

  return {
    available,
    pending: phase === "pending",
    failed: phase === "failed",
    visiblePage,
    visibleAnswer,
    previous,
    next,
    turn,
    open,
  };
}
