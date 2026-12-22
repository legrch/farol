import { currentCallPrefix } from "./identity";
import type { ProviderTurnJournal } from "./journal";
import { admissionCode } from "./outcome";
import type {
  Replay,
  OutputRefusal,
  RouteTurnOwner,
  TurnRef,
  TurnRequest,
  Verdict,
} from "./owner";
import { RouteBAdmission } from "./threads";

// Today's turn owner: the rules in this process, over the thread claims and the
// durable turn journal. A method changes state before its first await, except
// where an await is the record itself.

const MAX_ACTIVE_TURNS = 8;

type Turn = {
  request: TurnRequest;
  // How far the page side has come.
  stage: "reserved" | "admitted" | "claimed" | "started" | "returned";
  // The host side: the response, its slot and its tool calls.
  open: boolean;
  unhold: () => void;
  // Issued calls in order; `pending` means the last one.
  calls: { id: string; digest: string; output: string | null }[];
  pending: boolean;
  delivered: boolean;
  answered: boolean;
  broken: boolean;
  // What the host is still to hear of a page that ended with a call pending.
  verdict: Verdict | null;
};

const ENDED = { kind: "ended" } as const;
const STATE_INVALID = {
  kind: "refused",
  code: "FAROL_TURN_STATE_INVALID",
} as const;

// The digest of the pending call's output, or why the replay is refused. The
// order of the checks decides which reason the host is told.
function accepted(
  turn: Turn,
  replay: Replay,
): Readonly<{ output: string }> | Readonly<{ reason: OutputRefusal }> {
  const refused = (reason: OutputRefusal) => ({ reason });
  if (replay.key !== turn.request.key) {
    return refused("FAROL_CONTINUATION_IDENTITY_INVALID");
  }
  if (replay.binding !== turn.request.binding) {
    return refused("FAROL_CONTINUATION_BINDING_INVALID");
  }
  if (replay.unreadable) return refused("FAROL_CONTINUATION_INPUT_INVALID");
  const calls = new Map(replay.calls.map((call) => [call.id, call.digest]));
  const outputs = new Map(replay.outputs.map((item) => [item.id, item.digest]));
  if (
    calls.size !== replay.calls.length ||
    outputs.size !== replay.outputs.length ||
    calls.size !== turn.calls.length ||
    outputs.size !== turn.calls.length
  ) {
    return refused("FAROL_CONTINUATION_CARDINALITY_INVALID");
  }
  let pending = "";
  for (const [index, issued] of turn.calls.entries()) {
    const output = outputs.get(issued.id);
    if (calls.get(issued.id) !== issued.digest || output === undefined) {
      return refused("FAROL_CONTINUATION_CALL_INVALID");
    }
    if (output === null) return refused("FAROL_CONTINUATION_OUTPUT_INVALID");
    if (index === turn.calls.length - 1) pending = output;
    else if (output !== issued.output) {
      return refused("FAROL_CONTINUATION_REPLAY_INVALID");
    }
  }
  return { output: pending };
}

export function localOwner(
  options: Readonly<{
    journal: ProviderTurnJournal;
    threads?: RouteBAdmission;
  }>,
): RouteTurnOwner {
  const { journal, threads = new RouteBAdmission() } = options;
  const turns = new Map<TurnRef, Turn>();
  let last = 0;

  // Nothing reached ChatGPT, so a repeat of the request is a new attempt. A
  // record that cannot be removed stays, and a repeat is refused.
  const forget = (turn: Turn) =>
    journal.release(turn.request.identity).catch(() => undefined);
  const drop = (ref: TurnRef, turn: Turn) => {
    turns.delete(ref);
    turn.unhold();
  };

  return {
    receive: async (request) => {
      const tag = currentCallPrefix(request.key.slice(0, 16));
      const continues = request.mentions.some(
        ({ id, call }) =>
          call && id.startsWith(tag) && /^farol_call_[a-f0-9]{32}$/u.test(id),
      );
      // A reservation is not yet a turn of the host: a repeat that arrives
      // while it is admitted is answered by the record.
      const open = [...turns].filter(
        ([, turn]) => turn.open && turn.stage !== "reserved",
      );
      const same = open.find(([, turn]) => turn.request.key === request.key);
      if (same) {
        return continues
          ? { kind: "continuation", turn: same[0] }
          : { kind: "refused", code: "FAROL_CONTINUATION_REQUIRED" };
      }
      const mentioned = new Set(request.mentions.map(({ id }) => id));
      if (
        open.some(([, turn]) => turn.calls.some(({ id }) => mentioned.has(id)))
      ) {
        return { kind: "refused", code: "FAROL_CONTINUATION_FOREIGN" };
      }
      if (continues) {
        return { kind: "refused", code: "FAROL_CONTINUATION_NOT_FOUND" };
      }
      // KNOWN: a reservation takes no slot, so requests admitted slowly pass
      // the limit. The Go rules count it here.
      if (open.length >= MAX_ACTIVE_TURNS) {
        return { kind: "refused", code: "FAROL_PROVIDER_BUSY" };
      }
      turns.set((last += 1), {
        request,
        stage: "reserved",
        open: true,
        unhold: threads.hold(request.thread),
        calls: [],
        pending: false,
        delivered: false,
        answered: false,
        broken: false,
        verdict: null,
      });
      return { kind: "new", turn: last };
    },

    admit: async (ref, intentSha256) => {
      const turn = turns.get(ref);
      if (turn?.stage !== "reserved") return STATE_INVALID;
      let admission;
      try {
        admission = await journal.admit(turn.request.identity, intentSha256);
      } catch {
        drop(ref, turn);
        return { kind: "refused", code: "FAROL_TURN_JOURNAL_UNAVAILABLE" };
      }
      if (admission !== "admitted") {
        drop(ref, turn);
        return { kind: "refused", code: admissionCode(admission) };
      }
      turn.stage = "admitted";
      return { kind: "admitted" };
    },

    abandon: async (ref) => {
      const turn = turns.get(ref);
      if (turn?.stage === "reserved") drop(ref, turn);
    },

    claim: async (ref) => {
      const turn = turns.get(ref);
      if (turn?.stage !== "admitted") return STATE_INVALID;
      // A host side that ended runs nothing. Nothing was sent either way, so
      // the record goes with the refusal.
      const refused = !turn.open
        ? STATE_INVALID
        : threads.beginTurn(turn.request.thread)
          ? null
          : ({ kind: "refused", code: "ROUTE_B_THREAD_BUSY" } as const);
      if (refused) {
        turn.stage = "returned";
        await forget(turn);
        drop(ref, turn);
        return refused;
      }
      turn.stage = "claimed";
      return { kind: "claimed" };
    },

    start: async (ref) => {
      const turn = turns.get(ref);
      if (turn?.stage !== "claimed" || !turn.open) return STATE_INVALID;
      turn.stage = "started";
      return { kind: "started" };
    },

    refuse: async (ref, code) => {
      const turn = turns.get(ref);
      if (turn?.stage !== "claimed") return ENDED;
      turn.stage = "returned";
      threads.endTurn(turn.request.thread);
      await forget(turn);
      drop(ref, turn);
      return turn.open ? { kind: "failed", code } : ENDED;
    },

    call: async (ref, issue) => {
      const turn = turns.get(ref);
      if (turn?.broken) {
        return { kind: "refused", code: "FAROL_PROVIDER_STREAM_INVALID" };
      }
      if (!turn?.open || turn.pending || turn.stage === "returned") {
        return { kind: "refused", code: "FAROL_TOOL_CALL_STATE_INVALID" };
      }
      const callId = `${currentCallPrefix(turn.request.key.slice(0, 16))}${issue.entropy}`;
      turn.calls.push({ id: callId, digest: issue.digest, output: null });
      turn.pending = true;
      return { kind: "issued", callId };
    },

    output: async (ref, replay) => {
      const turn = turns.get(ref);
      if (!turn?.open || !turn.pending) {
        return { kind: "refused", reason: "FAROL_CONTINUATION_STATE_INVALID" };
      }
      const answer = accepted(turn, replay);
      if ("reason" in answer) return { kind: "refused", reason: answer.reason };
      const pending = turn.calls.at(-1)!;
      pending.output = answer.output;
      turn.pending = false;
      if (turn.verdict) turns.delete(ref);
      return { kind: "accepted", callId: pending.id, verdict: turn.verdict };
    },

    deliver: async (ref, answer) => {
      const turn = turns.get(ref);
      if (!turn || turn.broken) return "broken";
      if (!turn.open || turn.stage === "returned") {
        turn.broken = true;
        return "broken";
      }
      turn.delivered = true;
      turn.answered ||= answer;
      return "delivered";
    },

    broken: async (ref) => {
      const turn = turns.get(ref);
      if (turn) turn.broken = true;
    },

    settle: async (ref, page) => {
      const turn = turns.get(ref);
      if (!turn || turn.stage === "reserved" || turn.stage === "returned") {
        return { acknowledge: false, host: ENDED };
      }
      const complete =
        turn.open &&
        !turn.broken &&
        page.state === "completed" &&
        page.code === null &&
        page.matches &&
        turn.answered &&
        !turn.pending;
      const invalid = turn.broken
        ? "FAROL_PROVIDER_STREAM_INVALID"
        : (page.state === "completed" && !complete) ||
            (page.state === "not_submitted" &&
              (turn.delivered || turn.calls.length > 0))
          ? "FAROL_PROVIDER_RESULT_INVALID"
          : null;
      const state = invalid ? "unknown" : page.state;
      if (turn.stage !== "admitted") threads.endTurn(turn.request.thread);
      turn.stage = "returned";
      const verdict: Verdict = complete
        ? { kind: "completed" }
        : {
            kind: "failed",
            code: invalid ?? page.code ?? "FAROL_PROVIDER_RESULT_INVALID",
          };
      // The host side stays open over the release, so a repeat that arrives
      // meanwhile is still a repeat of an open turn.
      if (state === "not_submitted") await forget(turn);
      turn.unhold();
      const acknowledge = state === "completed";
      if (turn.open && turn.pending) {
        turn.verdict = verdict;
        return { acknowledge, host: { kind: "waiting" } };
      }
      turns.delete(ref);
      return { acknowledge, host: turn.open ? verdict : ENDED };
    },

    // Responses are not counted here: the adapter closes its own.
    finish: async () => undefined,

    end: async (ref, cause) => {
      const turn = turns.get(ref);
      if (!turn) return;
      if (cause === "unstarted" && turn.stage === "admitted") {
        await forget(turn);
        drop(ref, turn);
        return;
      }
      turn.open = false;
      turn.pending = false;
      // A page that still runs keeps the thread until it returns.
      if (turn.stage === "returned") turns.delete(ref);
    },

    close: async () => {
      for (const [ref, turn] of turns) {
        turn.open = false;
        turn.pending = false;
        if (turn.stage === "returned") turns.delete(ref);
      }
    },

    summarize: async (thread) =>
      threads.beginSummary(thread)
        ? { kind: "taken" }
        : { kind: "refused", code: "FAROL_COMPACTION_TURN_ACTIVE" },

    summarized: async (thread) => threads.endSummary(thread),

    held: (thread) => threads.owns(thread),

    // It ends a turn only when the adapter asks it to.
    watch: () => undefined,
  };
}
