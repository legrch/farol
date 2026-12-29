import { isDeepStrictEqual } from "node:util";
import { fail, validCode } from "../check.ts";
import {
  ChatGptPublicTurn,
  PublicTurnFrameSchema,
} from "../../chatgpt/scripts/public/turn.ts";
import type { BrowserLeases } from "./lease.ts";
import { shape, copy, type PreparedSession, wireBinding } from "./session.ts";
import { answered } from "../../operations/observe";
import { facts } from "../control.ts";
import { correlate } from "../correlation.ts";
import { split } from "../segment.ts";
import type {
  BrowserBinding,
  BrowserObservation,
  BrowserObserve,
  BrowserObserved,
} from "../../bridge/wire.ts";
import type { PhysicalBinding, PhysicalFrame } from "../../physical/api.ts";

export async function observe(
  leases: BrowserLeases,
  input: BrowserObserve,
): Promise<BrowserObserved> {
  shape("BrowserObserve", input);
  input = copy(input);
  const deadline = leases.deadline(input.deadlineMillis),
    s = leases.session(input.binding.lease);
  const after = BigInt(input.afterSequence);
  // An accepted event the owner has not taken is read again with the binding
  // it carries, the origin Home one. It is the next retained event at whatever
  // cursor precedes it; every other read must use the adopted binding.
  const next = s.events.find((event) => BigInt(event.sequence) > after);
  if (
    !isDeepStrictEqual(input.binding, s.binding) &&
    !(
      next?.kind === "accepted" &&
      BigInt(next.sequence) === after + 1n &&
      isDeepStrictEqual(input.binding, next.binding)
    )
  )
    fail("chat_browser_binding_mismatch");
  if (!leases.current(s, deadline)) fail("chat_browser_assignment_mismatch");
  if (after < s.floor) return { events: [], gap: true };
  if (after > s.delivered || !s.sendOutcome || s.sendOutcome === "not-sent")
    fail("chat_browser_cursor_invalid");
  return leases.exclusive(s, async () => {
    if (!leases.current(s, deadline)) fail("chat_browser_assignment_mismatch");
    // The Go cursor authorizes dropping only the delivered prefix.
    s.events = s.events.filter((event) => BigInt(event.sequence) > after);
    s.floor = after;
    if (!s.events.length && !s.terminal) {
      const guard = leases.guard(s, deadline, true),
        origin = s.origin;
      const binding = s.physical;
      const startedAt = leases.time();
      const reply = await s.assigned.api.observe(
        {
          operationId: s.lease.identity.operationId,
          binding: copy(binding),
          deadlineMillis: deadline,
        },
        guard,
      );
      if (!leases.current(s, deadline))
        fail("chat_browser_observe_assignment_unknown", "unknown");
      if (reply.state !== "observed") {
        if (
          !["refused", "awaiting-owner", "unknown"].includes(reply.state) ||
          !validCode(reply.code)
        )
          fail("chat_browser_observe_reply_unknown", "unknown");
        const signal = `${reply.state}/${reply.code}`;
        if (s.lastSignal !== signal)
          append(leases, s, s.binding, reply.state, { code: reply.code });
        s.lastSignal = signal;
        if (reply.state !== "awaiting-owner") s.terminal = true;
      } else {
        if (
          !isDeepStrictEqual(reply.originBinding, origin) ||
          !guard(reply.binding)
        )
          fail("chat_browser_observe_binding_unknown", "unknown");
        facts(
          s.translation,
          s.selection,
          reply.selection,
          s.target.required,
          startedAt,
          () => leases.time(),
        );
        delete s.lastSignal;
        accept(leases, s, reply.binding, reply.correlation);
        if (
          reply.frame !== null &&
          (reply.correlation.userTurnId === null ||
            reply.correlation.replyId === null)
        )
          fail("chat_browser_frame_correlation_unknown", "unknown");
        if (reply.frame !== null)
          frame(leases, s, reply.frame, reply.selection.observedAtMillis);
      }
    }
    const page: BrowserObservation[] = [];
    for (const event of s.events) {
      // Home adoption is an explicit Go journal transition. Do not put
      // bound events in the page that still echoes the Home request binding.
      if (!isDeepStrictEqual(event.binding, input.binding)) break;
      if (page.length >= input.limit) break;
      page.push(event);
    }
    if (s.events.length && !page.length)
      fail("chat_browser_page_binding_mismatch");
    const result = { events: copy(page), gap: false };
    if (!leases.current(s, deadline))
      fail("chat_browser_observe_assignment_unknown", "unknown");
    shape("BrowserObserved", result);
    const last = page.at(-1);
    if (last && BigInt(last.sequence) > s.delivered)
      s.delivered = BigInt(last.sequence);
    return result;
  });
}

const turnMetadata = {
  source: "ChatGPT",
  kind: "chatgpt.consult.turn",
  target: {},
} as const;

export function finishTurn(
  leases: BrowserLeases,
  s: PreparedSession,
  outcome:
    BrowserObservation["kind"] | "confirmed-terminal" | "already-terminal",
  code?: string,
): void {
  const report = answered({
    outcome,
    code: code || undefined,
  });
  const duration = Math.max(0, leases.time() - (s.sentAt ?? leases.time()));
  if (s.turnObservation) {
    const finish = s.turnObservation;
    s.turnObservation = undefined;
    finish(report, null, duration);
  } else leases.operations?.record(turnMetadata, report, null, duration);
}

function append(
  leases: BrowserLeases,
  s: PreparedSession,
  binding: BrowserBinding,
  kind: BrowserObservation["kind"],
  fields: Partial<
    Pick<
      BrowserObservation,
      "text" | "code" | "segmentId" | "providerConversationId"
    >
  > = {},
): void {
  if (kind === "accepted")
    s.turnObservation = leases.operations?.begin?.(turnMetadata);
  if (
    !s.endRecorded &&
    ["completed", "refused", "unknown", "awaiting-owner"].includes(kind)
  ) {
    finishTurn(leases, s, kind, fields.code);
  }
  if (s.events.length >= 1024) fail("chat_browser_page_overflow", "unknown");
  const event: BrowserObservation = {
    binding: copy(binding),
    sequence: String(++s.sequence),
    observedAtMillis: String(leases.time()),
    kind,
    text: "",
    code: "",
    userTurnId: s.userId ?? "",
    replyId: s.replyId ?? "",
    segmentId: "",
    providerConversationId: "",
    ...fields,
  };
  shape("BrowserObservation", event);
  s.events.push(event);
}
function accept(
  leases: BrowserLeases,
  s: PreparedSession,
  binding: PhysicalBinding,
  correlation: { userTurnId: string | null; replyId: string | null },
): void {
  const turn = correlate(
    binding,
    correlation,
    {
      userTurnId: s.target.previousUserTurnId,
      replyId: s.target.previousReplyId,
    },
    { userId: s.userId, replyId: s.replyId },
  );
  if (!turn) return;
  if (turn.replyId !== null) s.replyId = turn.replyId;
  if (!s.userId) {
    s.userId = turn.userTurnId;
    const prepared = copy(s.binding);
    s.cid = turn.conversationId;
    s.physical = copy(binding);
    append(leases, s, prepared, "accepted", { providerConversationId: s.cid });
    s.binding = wireBinding(s, binding);
  }
}
function frame(
  leases: BrowserLeases,
  s: PreparedSession,
  frame: PhysicalFrame,
  observedAtMillis: number,
): void {
  const parsed = PublicTurnFrameSchema.safeParse(frame);
  if (
    !parsed.success ||
    !s.userId ||
    !s.replyId ||
    parsed.data.userId !== s.userId ||
    (!s.semantic && parsed.data.messages[0]?.id !== s.replyId)
  )
    fail("chat_browser_frame_correlation_unknown", "unknown");
  const f = parsed.data;
  if (!s.semantic) s.semantic = new ChatGptPublicTurn(s.userId, s.replyId);
  const semantic = s.semantic.observe(f, observedAtMillis);
  for (const item of semantic.items) {
    const text =
      item.channel === "answer" && s.answerSegments++ > 0
        ? `\n\n${item.text}`
        : item.text;
    split(item.id, text, (segment) =>
      append(
        leases,
        s,
        s.binding,
        item.channel === "answer" ? "answer-delta" : item.channel,
        segment,
      ),
    );
  }
  if (semantic.completed) {
    s.terminal = true;
    s.settled = true;
    append(leases, s, s.binding, "completed");
    append(leases, s, s.binding, "quiescent");
  }
}
