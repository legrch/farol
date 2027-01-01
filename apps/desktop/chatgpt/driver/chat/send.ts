import { isDeepStrictEqual } from "node:util";
import { fail, validId, validCode } from "../check.ts";
import { account } from "../account.ts";
import { facts } from "../control.ts";
import { observeOperation } from "../../../operations/observe";
import type { BrowserLeases } from "./lease.ts";
import { shape, copy, previous } from "./session.ts";
import type {
  BrowserVerifySend,
  BrowserVerified,
  BrowserVerification,
  BrowserSend,
  BrowserSent,
} from "../../../engine/bridge/wire.ts";

export class BrowserSender {
  private readonly leases: BrowserLeases;
  private readonly evidenceIds = new Set<string>();

  constructor(leases: BrowserLeases) {
    this.leases = leases;
  }
  async verifySend(input: BrowserVerifySend): Promise<BrowserVerified> {
    shape("BrowserVerifySend", input);
    input = copy(input);
    const deadline = this.leases.deadline(input.deadlineMillis),
      s = this.leases.session(input.binding.lease);
    this.leases.bound(s, input.binding);
    if (
      s.verifyAttempted ||
      s.readiness !== "ready" ||
      !isDeepStrictEqual(input.requested, s.target.selection) ||
      !isDeepStrictEqual(input.required, s.target.required) ||
      input.previousUserTurnId !== s.target.previousUserTurnId ||
      input.previousReplyId !== s.target.previousReplyId
    )
      fail("chat_browser_verification_scope_mismatch");
    return this.leases.exclusive(s, async () => {
      s.verifyAttempted = true;
      const guard = this.leases.guard(s, deadline),
        origin = s.origin;
      if (!guard(origin)) fail("chat_browser_assignment_mismatch");
      const prior = previous(input.previousUserTurnId, input.previousReplyId);
      const startedAt = this.leases.time();
      const reply = await s.assigned.api.verifySend(
        {
          operationId: s.lease.identity.operationId,
          binding: copy(origin),
          deadlineMillis: deadline,
          previous: prior,
          intentDigest: input.intentDigest,
          selection: copy(s.selection),
        },
        guard,
      );
      if (reply.state !== "witnessed")
        fail(
          "chat_browser_verification_unconfirmed",
          reply.state === "unknown" ? "unknown" : "refused",
        );
      const w = reply.witness;
      if (
        !w ||
        !guard(w.binding) ||
        !isDeepStrictEqual(w.binding, origin) ||
        w.operationId !== s.lease.identity.operationId ||
        w.deadlineMillis !== deadline ||
        w.intentDigest !== input.intentDigest ||
        !isDeepStrictEqual(w.previous, prior) ||
        !validId(w.evidenceId) ||
        this.evidenceIds.has(w.evidenceId) ||
        this.evidenceIds.size >= 4096
      )
        fail("chat_browser_witness_mismatch");
      const observedAccount =
        w.account !== undefined
          ? account(w.account, origin.url, startedAt, () => this.leases.time())
          : undefined;
      const verification: BrowserVerification = {
        ...(observedAccount ? { account: observedAccount } : {}),
        binding: copy(input.binding),
        observed: facts(
          s.translation,
          s.selection,
          w.selection,
          input.required,
          startedAt,
          () => this.leases.time(),
        ),
        pinned: copy(s.target.selection),
        required: copy(input.required),
        previousUserTurnId: input.previousUserTurnId,
        previousReplyId: input.previousReplyId,
        intentDigest: input.intentDigest,
        evidenceId: w.evidenceId,
      };
      shape("BrowserVerification", verification);
      this.evidenceIds.add(w.evidenceId);
      // Keep the exact physical witness object: the dedicated API owns its mint.
      s.witness = w;
      s.witnessSnapshot = copy(w);
      s.verification = copy(verification);
      return { verification };
    });
  }
  async send(input: BrowserSend): Promise<BrowserSent> {
    if (!this.leases.operations) return this.sendObserved(input);
    return observeOperation(
      this.leases.operations,
      { source: "ChatGPT", kind: "chatgpt.consult.send", target: {} },
      () => this.sendObserved(input),
    );
  }
  private async sendObserved(input: BrowserSend): Promise<BrowserSent> {
    shape("BrowserSend", input);
    input = copy(input);
    const deadline = this.leases.deadline(input.deadlineMillis),
      s = this.leases.session(input.binding.lease);
    this.leases.bound(s, input.binding);
    if (
      s.sendAttempted ||
      !s.witness ||
      !s.verification ||
      !isDeepStrictEqual(input.verification, s.verification) ||
      input.intentDigest !== s.witness.intentDigest ||
      !isDeepStrictEqual(s.witness, s.witnessSnapshot) ||
      this.leases.time() >= s.witness.deadlineMillis
    )
      fail("chat_browser_send_witness_mismatch");
    const { witness, verification } = s;
    return this.leases.exclusive(s, async () => {
      s.sendAttempted = true;
      s.sentAt = this.leases.time();
      const guard = this.leases.guard(
          s,
          Math.min(deadline, witness.deadlineMillis),
          true,
        ),
        origin = s.origin;
      if (!guard(origin)) fail("chat_browser_assignment_mismatch");
      // Once dispatched, any exception, invalid reply or lost binding is an
      // unknown effect. The original operation remains available for read-only
      // observation, while the consumed Send can never be issued again.
      let result: BrowserSent;
      try {
        const reply = await s.assigned.api.send(
          {
            operationId: s.lease.identity.operationId,
            binding: copy(origin),
            deadlineMillis: deadline,
            witness,
            intentDigest: input.intentDigest,
            prompt: input.prompt,
          },
          guard,
        );
        if (
          !reply ||
          !("binding" in reply) ||
          !guard(reply.binding) ||
          reply.operationId !== s.lease.identity.operationId ||
          reply.evidenceId !== verification.evidenceId ||
          !["submitted", "not-sent", "unknown"].includes(reply.state) ||
          !validCode(reply.code)
        )
          fail("chat_browser_send_reply_unknown", "unknown");
        result = {
          binding: copy(input.binding),
          verificationId: verification.evidenceId,
          status: reply.state,
          code: reply.code,
        };
      } catch {
        result = {
          binding: copy(input.binding),
          verificationId: verification.evidenceId,
          status: "unknown",
          code: "PHYSICAL_SEND_UNKNOWN",
        };
      }
      s.sendOutcome = result.status;
      return result;
    });
  }
}
