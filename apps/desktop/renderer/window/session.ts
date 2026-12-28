// The app session that the window's reads are asked of, and the two revisions
// that fence them: one of the window's current state, one of the chat history.
import type { ChatHistoryContext } from "../../../../src/pkg/ipc/history";
import type { WindowSnapshot } from "../../../../src/ui/renderer/contract";
import type { SignIn } from "../chat/session/observation";
import type { Change } from "../kit/change";
import type { ReadSession } from "../kit/session";
import { readSuperseded, readUnavailable, sameOrBothAbsent } from "./fence";

export type SessionPorts = Readonly<{
  snapshot: () => WindowSnapshot;
  patch: (change: Change) => void;
  disposed: () => boolean;
  /** Something was missed; the start of the window has to read again. */
  missed: () => void;
  signin: Pick<SignIn, "invalidate" | "scheduleReads">;
}>;

export type Session = Readonly<{
  /** What the window shows may be old: no read or command counts on it. */
  stale: () => void;
  staleRevision: () => number;
  invalidateHistory: () => void;
  adoptHistoryContext: (context: ChatHistoryContext | null) => void;
  /** The session one bridge method is asked through; absent, nothing is sent. */
  reads: (transport: () => unknown) => ReadSession;
}>;

export function createSession(ports: SessionPorts): Session {
  let staleRevision = 0;
  let historyRevision = 0;
  const revisions = () => ({ stale: staleRevision, history: historyRevision });

  function invalidateHistory(): void {
    historyRevision++;
    ports.patch({ chatHistoryEpoch: historyRevision });
  }

  return {
    stale() {
      staleRevision++;
      invalidateHistory();
      ports.missed();
      ports.patch({ status: "stale", evidence: null });
    },
    staleRevision: () => staleRevision,
    invalidateHistory,
    adoptHistoryContext(context) {
      if (sameOrBothAbsent(context, ports.snapshot().chatHistoryContext))
        return;
      invalidateHistory();
      ports.signin.invalidate();
      ports.patch({ chatHistoryContext: context });
      ports.signin.scheduleReads();
    },
    reads: (transport) => ({
      open() {
        const before = ports.snapshot();
        const context = before.chatHistoryContext;
        const captured = revisions();
        if (
          readUnavailable(ports.disposed(), before, Boolean(transport())) ||
          !context
        )
          return null;
        return {
          context,
          superseded: () =>
            readSuperseded({
              disposed: ports.disposed(),
              before,
              now: ports.snapshot(),
              context,
              captured,
              current: revisions(),
            }),
        };
      },
    }),
  };
}
