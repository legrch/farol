import { fail, validCode } from "../check.ts";
import {
  ChatGptPublicTurn,
  PublicTurnFrameSchema,
} from "../../chatgpt/scripts/public/turn.ts";
import { finishTurn } from "./observe.ts";
import type { BrowserLeases } from "./lease.ts";
import { shape, copy } from "./session.ts";
import type { BrowserCancel, BrowserCancelled } from "../../bridge/wire.ts";

export async function cancel(
  leases: BrowserLeases,
  input: BrowserCancel,
): Promise<BrowserCancelled> {
  shape("BrowserCancel", input);
  input = copy(input);
  const deadline = leases.deadline(input.deadlineMillis),
    s = leases.session(input.binding.lease);
  leases.bound(s, input.binding);
  if (s.cancelAttempted || !s.sendOutcome) fail("chat_browser_cancel_consumed");
  return leases.exclusive(
    s,
    async () => {
      s.cancelAttempted = true;
      const guard = leases.guard(s, deadline, true),
        binding = s.physical;
      if (!leases.current(s, deadline))
        fail("chat_browser_assignment_mismatch");
      const reply = await s.assigned.api.cancel(
        {
          operationId: s.lease.identity.operationId,
          binding: copy(binding),
          deadlineMillis: deadline,
        },
        guard,
      );
      if (!leases.current(s, deadline))
        fail("chat_browser_cancel_unknown", "unknown");
      if (
        reply.state === "confirmed-terminal" ||
        reply.state === "already-terminal"
      ) {
        const proof = reply.proof,
          parsed = PublicTurnFrameSchema.safeParse(proof?.frame);
        // Cancellation cannot invent/adopt the first provider conversation.
        if (
          !proof ||
          !s.cid ||
          !guard(proof.binding) ||
          !parsed.success ||
          !parsed.data.terminal ||
          proof.correlation.userTurnId !== s.userId ||
          proof.correlation.replyId !== s.replyId
        )
          fail("chat_browser_cancel_terminal_unqualified", "unknown");
        const check = new ChatGptPublicTurn(s.userId!, s.replyId!);
        check.observe(parsed.data, leases.time());
        if (!leases.current(s, deadline))
          fail("chat_browser_cancel_unknown", "unknown");
        s.settled = true;
        if (s.turnObservation) {
          finishTurn(leases, s, reply.state, "PHYSICAL_TERMINAL_CONFIRMED");
          s.endRecorded = true;
        }
        return {
          binding: copy(input.binding),
          status: reply.state,
          code: "PHYSICAL_TERMINAL_CONFIRMED",
        };
      }
      if (
        (reply.state === "requested" || reply.state === "unknown") &&
        (("binding" in reply && !guard(reply.binding)) ||
          !validCode(reply.code))
      )
        fail("chat_browser_cancel_unknown", "unknown");
      return {
        binding: copy(input.binding),
        status: reply.state === "requested" ? "requested" : "unknown",
        code:
          reply.state === "requested"
            ? "PHYSICAL_STOP_REQUESTED"
            : "PHYSICAL_STOP_UNCONFIRMED",
      };
    },
    true,
  );
}
