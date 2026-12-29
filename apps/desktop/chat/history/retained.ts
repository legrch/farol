import type {
  RetainedAnswer,
  RetainedConversationBridge,
} from "../../bridge/chat/retained.ts";
import type { ChatSaved, ChatTaskFinish } from "../../bridge/wire.ts";
import { withinQuitDeadline } from "../../quit/drain";

// The saved ChatGPT conversation is Go's: it reads its record, decides over it
// and writes it. This is the desktop's side: what Go last answered of it, shown
// without asking again, and what an update and Quit must wait for. Nothing here
// is sent twice.

export type RetainedBridge = Pick<
  RetainedConversationBridge,
  "recover" | "remove"
>;

type Known = Readonly<Pick<ChatSaved, "view" | "refusal">>;

/** A proven reset, with the shared operation it gave up, or null for none. */
export type Removal = Readonly<{ dismissed: string | null }>;

// What is shown before Go has answered, and after a change it did not answer as
// done: nothing is known until the next start or a replaced engine answered.
const UNKNOWN: Known = {
  view: "unavailable",
  refusal: "CHATGPT_CONVERSATION_STATE_FAILED",
};

export type RetainedConversation = Readonly<{
  view(): Known["view"];
  /** The view, as the evidence of a task names it. */
  continuity(): ChatSaved["continuity"];
  /** Why a new task is not admitted over the record; null admits. */
  refusal(): NonNullable<Known["refusal"]> | null;
  /** Taken where a preview is begun, for `holds`. */
  mark(): number;
  /** A preview begun at `mark` may be sent: nothing refuses a task and the record has not changed. */
  holds(mark: number): boolean;
  /** The start's one read: the retained address to open, or null for home. */
  recover(fixtureOrigin: string | null): Promise<string | null>;
  /**
   * The engine was replaced. Once the calls of the old one have ended, the new
   * one reads the record; only a record it really read ends what was left
   * unconfirmed. No mark taken before holds afterwards, and the open page stays.
   * Called after the ledger's reopen has resolved: that one waits for the
   * admitted commands, and Go reads this record after the ledger recovered.
   * `current` throws once that engine was given up on: nothing is asked or kept.
   */
  reopen(fixtureOrigin: string | null, current: () => void): Promise<void>;
  /**
   * The window read that a file was set aside, or the owner dismissed it: Go is
   * asked once more, which is how it keeps that. Until then the next start says
   * it again. Nothing of the answer is shown; one not answered done is asked
   * again at the next of these.
   */
  told(): Promise<void>;
  /**
   * What the finished task reports of the conversation. `send` is the one
   * command that finishes the task, asked once whatever is known here; without
   * `keep` it leaves the conversation as it is and answers null of it.
   */
  retain(
    outcome: ChatTaskFinish["state"],
    send: (keep: boolean) => Promise<RetainedAnswer | null>,
  ): Promise<ChatSaved["continuity"]>;
  /** Only a confirmed reset names the operation it dismissed. */
  remove(): Promise<
    | Removal
    | "CHATGPT_TASK_IN_PROGRESS"
    | "CHATGPT_TASK_PREVIEW_PENDING"
    | "CHATGPT_TASK_REQUIRES_REVIEW"
    | null
  >;
  /**
   * For an installed update: every call was answered and none may have left a
   * write unproven.
   */
  saved(): Promise<boolean>;
  /**
   * Quit: waits for `beside` and for the calls under way, then sends no more.
   * Rejects when one is unanswered at the deadline or a write is unproven.
   */
  seal(deadlineAt: number, beside: Promise<void>): Promise<void>;
}>;

const FAILED = "CHATGPT_CONVERSATION_STATE_FAILED";

export function createRetainedConversation(
  bridge: () => RetainedBridge | null,
  // Go set a record it could not use aside: the owner is told.
  setAside: () => void = () => {},
  // The start could not restore the conversation: the page opens without it.
  unread: () => void = () => {},
): RetainedConversation {
  let known = UNKNOWN;
  // How often what is known was set.
  let changes = 0;
  const keep = (next: Known) => {
    known = next;
    changes += 1;
  };
  // A change was answered unknown. That is final for this engine: no further
  // change leaves and no answer replaces what is shown.
  let unconfirmed = false;
  // A finished task came after the seal.
  let unkept = false;
  // An engine said that it set a file aside, and nobody has seen that yet.
  let untold: {
    go: RetainedBridge;
    fixtureOrigin: string | null;
  } | null = null;
  let sealed = false;
  const flying = new Set<Promise<unknown>>();

  const ask =
    (send: (go: RetainedBridge) => Promise<RetainedAnswer>) =>
    (): Promise<RetainedAnswer> => {
      const go = bridge();
      return go && !sealed
        ? send(go)
        : Promise.resolve({ status: "refused", code: FAILED });
    };

  // A call an update and Quit wait for: one that may write.
  function call(
    send: () => Promise<RetainedAnswer | null>,
  ): Promise<RetainedAnswer> {
    const answer = send().then(
      (got): RetainedAnswer => got ?? { status: "unknown", code: FAILED },
      // The bridge classifies its own failures; anything else may have been
      // sent.
      (): RetainedAnswer => ({ status: "unknown", code: FAILED }),
    );
    flying.add(answer);
    void answer.then(() => flying.delete(answer));
    return answer;
  }

  // What lasts of an answer is the view. One task's own continuity, unavailable
  // also where only its page was gone, is returned to it and not kept.
  const continuity = (): ChatSaved["continuity"] =>
    known.view === "new" ? "not_observed" : known.view;

  // A change keeps what Go answered. An unknown one leaves nothing known.
  async function change(
    send: () => Promise<RetainedAnswer | null>,
    refusedKeeps: boolean,
  ): Promise<RetainedAnswer> {
    if (unconfirmed) return { status: "refused", code: FAILED };
    const answer = await call(send);
    // One that was already under way may answer after the unknown one.
    if (answer.status === "done") {
      if (!unconfirmed) keep(answer.value);
    } else if (answer.status === "unknown") {
      unconfirmed = true;
      keep(UNKNOWN);
    } else if (!refusedKeeps) keep(UNKNOWN);
    return answer;
  }

  // Raises the notice for the engine that answered; only that one is told.
  function raise(go: RetainedBridge | null, fixtureOrigin: string | null) {
    untold = go && { go, fixtureOrigin };
    setAside();
  }

  // `close` takes no more calls from the tick that saw none under way.
  async function settled(close = false): Promise<void> {
    while (flying.size > 0) await Promise.all(flying);
    if (close) sealed = true;
  }

  return {
    view: () => known.view,
    continuity,
    refusal: () => known.refusal ?? null,
    mark: () => changes,
    holds: (mark) => !known.refusal && mark === changes,
    // It saves the record of a task the last run missed, so an unknown answer
    // is unconfirmed as that of any change.
    recover: async (fixtureOrigin) => {
      const go = sealed ? null : bridge();
      const answer = await change(
        ask((go) => go.recover(fixtureOrigin)),
        false,
      );
      // Without an engine nothing was asked, and the window says that itself.
      if (go && known.view === "unavailable") unread();
      if (answer.status !== "done") return null;
      if (answer.value.setAside) raise(go, fixtureOrigin);
      return answer.value.address ?? null;
    },
    reopen: async (fixtureOrigin, current) => {
      // A late answer of the old engine must not replace the new one's.
      await settled();
      current();
      const go = bridge();
      const answer = await call(ask((next) => next.recover(fixtureOrigin)));
      current();
      // Go reads once for a run: a repeat answers done with what it knows,
      // which is nothing where its read or its save failed.
      const read =
        answer.status === "done" && answer.value.view !== "unavailable";
      unconfirmed = answer.status === "unknown" || (!read && unconfirmed);
      keep(answer.status === "done" ? answer.value : UNKNOWN);
      if (answer.status === "done" && answer.value.setAside)
        raise(go, fixtureOrigin);
    },
    told: async () => {
      const said = untold;
      if (!said || bridge() !== said.go) return;
      untold = null;
      const answer = await call(ask((go) => go.recover(said.fixtureOrigin)));
      if (answer.status !== "done") untold ??= said;
    },
    // A record that was not saved leaves the conversation unavailable, also
    // where nothing was written: the save is never repeated.
    retain: async (outcome, send) => {
      // A task that sent nothing changes no record: nothing is owed for it, and
      // whatever answers it what was known stands.
      if (
        outcome === "not_authenticated" ||
        outcome === "failed_before_submit"
      ) {
        const unsent = await send(!sealed).catch(() => null);
        return unsent?.status === "done"
          ? unsent.value.continuity
          : continuity();
      }
      // The seal comes after every command ended, so one it refuses lost its
      // task's record: Quit and an update do not confirm that.
      unkept ||= sealed;
      if (sealed || unconfirmed) {
        await send(false).catch(() => null);
        keep(UNKNOWN);
        return "unavailable";
      }
      const answer = await change(() => send(true), false);
      return answer.status === "done" ? answer.value.continuity : "unavailable";
    },
    // A reset that certainly removed nothing leaves the view as it was.
    remove: async () => {
      const answer = await change(
        ask((go) => go.remove()),
        true,
      );
      if (
        answer.status === "refused" &&
        (answer.code === "CHATGPT_TASK_IN_PROGRESS" ||
          answer.code === "CHATGPT_TASK_PREVIEW_PENDING" ||
          answer.code === "CHATGPT_TASK_REQUIRES_REVIEW")
      )
        return answer.code;
      return answer.status === "done"
        ? { dismissed: answer.value.dismissed ?? null }
        : null;
    },
    saved: async () => {
      await settled();
      return !unconfirmed && !unkept;
    },
    seal: async (deadlineAt, beside) => {
      // The tasks end first, so what a finished one keeps still leaves.
      const [others] = await Promise.allSettled([beside]);
      try {
        await withinQuitDeadline(settled(true), deadlineAt, FAILED);
      } finally {
        sealed = true;
      }
      if (others.status === "rejected") throw others.reason;
      if (unconfirmed || unkept) throw new Error(FAILED);
    },
  };
}
