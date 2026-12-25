// The one owner of the decisions of a Route B turn: thread holds, one turn or
// summary per thread, the limit, tool calls and how a turn settles. It follows
// the transitions of the Go rules (apps/engine/modules/chat/domain/turn, `Route`), so that
// their owner can replace today's one here and nowhere else. What only an owner
// elsewhere has is optional: the number of a response, the epoch and admission
// of a claimed turn and the grant of each Send.
//
// It holds IDs, digests and facts. Prompts, items, arguments, canonical JSON,
// stream numbering, text comparison and the response events stay in the
// adapter.
//
// An owner may be in another process: every method but `held` answers later, so
// each one decides and changes in one step, and nothing the caller read before
// an answer is still true after it. A rejected or missing answer is lost, never
// a refusal.

import type { SendGrant } from "../chat/conversation.ts";

// Go: `ID`. It names one admission and is never reused.
export type TurnRef = number;

// Go: the number of one response of a turn, when the owner counts them.
export type RoundRef = number;

export type TurnMention = Readonly<{
  id: string;
  // A function_call or function_call_output item.
  call: boolean;
}>;

export type TurnRequest = Readonly<{
  thread: string;
  // The canonical JSON of the host's turn identity, which names the durable
  // record; and its SHA-256, whose first 16 characters tag the call IDs.
  identity: string;
  key: string;
  // Digest of what a continuation may not change.
  binding: string;
  mentions: readonly TurnMention[];
}>;

export type Receipt =
  | Readonly<{ kind: "new"; turn: TurnRef; round?: RoundRef }>
  | Readonly<{ kind: "continuation"; turn: TurnRef }>
  | Readonly<{
      kind: "refused";
      code:
        | "FAROL_CONTINUATION_REQUIRED"
        | "FAROL_CONTINUATION_FOREIGN"
        | "FAROL_CONTINUATION_NOT_FOUND"
        | "FAROL_PROVIDER_BUSY"
        | "FAROL_PROVIDER_CLOSED"
        | "FAROL_TURN_STATE_INVALID"
        // The tasks are not open: nothing was taken or held.
        | "TASK_STATE_UNAVAILABLE"
        // The thread's task is closing: nothing was taken or held.
        | "TASK_CLOSING";
    }>;

export type AdmissionRefusal =
  | "FAROL_TURN_ALREADY_SUBMITTED"
  | "FAROL_TURN_INTENT_CONFLICT"
  | "FAROL_TURN_STATE_UNKNOWN"
  | "FAROL_TURN_JOURNAL_UNAVAILABLE"
  | "FAROL_TURN_STATE_INVALID"
  | "FAROL_PROVIDER_CLOSED";

export type Admitted =
  | Readonly<{ kind: "admitted" }>
  | Readonly<{ kind: "refused"; code: AdmissionRefusal }>;

// A refused step carries a turn code, or the code of the task's admission when
// the owner takes that too.
export type Claimed =
  | Readonly<{
      kind: "claimed";
      // The owner's number of the turn, which a Cancel of its page names, and
      // the task admission it took.
      epoch?: number;
      admission?: string;
    }>
  | Readonly<{ kind: "refused"; code: string }>;

export type Started =
  | Readonly<{
      kind: "started";
      epoch?: number;
      // The page asks here before every press of Send.
      sends?: SendGrant;
    }>
  | Readonly<{ kind: "refused"; code: string }>;

export type Issued =
  | Readonly<{ kind: "issued"; callId: string }>
  | Readonly<{
      kind: "refused";
      code: "FAROL_TOOL_CALL_STATE_INVALID" | "FAROL_PROVIDER_STREAM_INVALID";
    }>;

// What a continuation replays: for each call the digest of the call as issued,
// for each output the digest of the output, null when it is no bounded text.
export type Replay = Readonly<{
  key: string;
  binding: string;
  // The input is no list of items.
  unreadable: boolean;
  calls: readonly Readonly<{ id: string; digest: string }>[];
  outputs: readonly Readonly<{ id: string; digest: string | null }>[];
}>;

// How the response ends for a host that still listens.
export type Verdict =
  Readonly<{ kind: "completed" }> | Readonly<{ kind: "failed"; code: string }>;

export type OutputRefusal =
  | "FAROL_CONTINUATION_STATE_INVALID"
  | "FAROL_CONTINUATION_IDENTITY_INVALID"
  | "FAROL_CONTINUATION_BINDING_INVALID"
  | "FAROL_CONTINUATION_INPUT_INVALID"
  | "FAROL_CONTINUATION_CARDINALITY_INVALID"
  | "FAROL_CONTINUATION_CALL_INVALID"
  | "FAROL_CONTINUATION_OUTPUT_INVALID"
  | "FAROL_CONTINUATION_REPLAY_INVALID";

export type Reply =
  // `verdict` is set when the page had already ended: the host now hears how.
  | Readonly<{
      kind: "accepted";
      callId: string;
      // The response the output opened.
      round?: RoundRef;
      verdict: Verdict | null;
    }>
  | Readonly<{ kind: "refused"; reason: OutputRefusal }>;

export type PageEnd = Readonly<{
  state: "completed" | "not_submitted" | "unknown";
  // The page's own code, null when it completed.
  code: string | null;
  // The final text is the answer that was delivered.
  matches: boolean;
}>;

export type Settlement = Readonly<{
  // The delivered context is acknowledged.
  acknowledge: boolean;
  // `waiting`: a call is pending, so the end follows its accepted output.
  // `ended`: the host side already ended and hears nothing.
  host: Verdict | Readonly<{ kind: "waiting" }> | Readonly<{ kind: "ended" }>;
}>;

export type Summarized =
  | Readonly<{ kind: "taken" }>
  | Readonly<{
      kind: "refused";
      code: "FAROL_COMPACTION_TURN_ACTIVE" | "TASK_CLOSING";
    }>;

export type RouteTurnOwner = Readonly<{
  // Go `Receive`: routes a request to a continuation or a new turn, checks the
  // limit and holds the thread.
  receive(request: TurnRequest): Promise<Receipt>;
  // Go `Admit`, with the durable record written by the owner.
  admit(turn: TurnRef, intentSha256: string): Promise<Admitted>;
  // Go `Abandon`: the request was refused before its record was asked for.
  abandon(turn: TurnRef): Promise<void>;
  // Go `Claim` and `Advance`: the turn becomes the one of its thread, before
  // the first effect of the task's admission.
  claim(turn: TurnRef): Promise<Claimed>;
  // Go `Start`: the task admitted the turn, so its page may run.
  start(turn: TurnRef): Promise<Started>;
  // Go `Refuse`: the task did not admit the claimed turn.
  refuse(turn: TurnRef, code: string): Promise<Settlement["host"]>;
  // Go `Call`.
  call(
    turn: TurnRef,
    issue: Readonly<{ entropy: string; digest: string }>,
  ): Promise<Issued>;
  // Go `Output`.
  output(turn: TurnRef, replay: Replay): Promise<Reply>;
  // Go `Deliver`: the stream accepted output; `answer` marks non-empty answer
  // text.
  deliver(turn: TurnRef, answer: boolean): Promise<"delivered" | "broken">;
  // Go `Break`: the page's stream did not continue what was delivered.
  broken(turn: TurnRef): Promise<void>;
  // Go `Settle`: the page run ended. The record is released, when nothing was
  // submitted, before the answer.
  settle(turn: TurnRef, page: PageEnd): Promise<Settlement>;
  // Go `Finish`: the response of a round is written.
  finish(turn: TurnRef, round?: RoundRef): Promise<void>;
  // Go `Lost` and `Expire`: the host side ended. `unstarted` is a host that left
  // before the run was started, so the record is released.
  end(
    turn: TurnRef,
    cause: "unstarted" | "lost" | "expired",
    round?: RoundRef,
  ): Promise<void>;
  // Go `Close`.
  close(): Promise<void>;
  // Go `Summarize` and `Summarized`.
  summarize(thread: string): Promise<Summarized>;
  summarized(thread: string): Promise<void>;
  // Go `Held`: the thread's private context is in use. The task's close reads
  // it between its own synchronous steps, so it answers at once: a remote
  // owner needs a mirror here, or the close has to wait for it.
  held(thread: string): boolean;
  // Hears the turns whose host side the owner ended on its own: the response of
  // the round fails under the code.
  watch(ended: (turn: TurnRef, round: RoundRef, code: string) => void): void;
}>;

// The adapter's own refusal of a step: the host side ended, under its code, or
// the owner's answer was lost.
type Stopped = Readonly<{ kind: "refused"; code: string }>;

// The steps of one turn that the task's admission takes around its run. Both a
// host side that ended and a lost answer of the owner refuse the step: the run
// goes no further.
export type RouteTurnSteps = Readonly<{
  claim(): Promise<Claimed | Stopped>;
  start(): Promise<Started | Stopped>;
  refuse(code: string): Promise<void>;
}>;
