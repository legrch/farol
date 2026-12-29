import { isDeepStrictEqual } from "node:util";
import { BridgeError } from "../../bridge/errors.ts";
import { fail, fixtureOrigin, sameView, validView, validId } from "../check.ts";
import { prepareGuard, sessionGuard, type GuardView } from "../guard.ts";
import { pin, qualify, type QualifiedControlTranslation } from "../control.ts";
import type { OperationsRecorder } from "../../operations/recorder";
import {
  shape,
  copy,
  previous,
  wireBinding,
  type Session,
  type PreparedSession,
  prepared,
  type AssignedChatBrowser,
  type GoChatBrowserDependencies,
} from "./session.ts";
import type {
  BrowserLease,
  BrowserBinding,
  BrowserPrepare,
  BrowserPrepared,
  BrowserDispose,
  BrowserDisposed,
} from "../../bridge/wire.ts";
import type {
  ChatGptPhysicalApi,
  PhysicalBinding,
  PhysicalGuard,
} from "../../physical/api.ts";
const physicalMethods: readonly (keyof ChatGptPhysicalApi)[] = [
  "prepare",
  "verifySend",
  "send",
  "observe",
  "cancel",
  "dispose",
];
function key(lease: BrowserLease): string {
  const i = lease.identity;
  return JSON.stringify([
    i.profileId,
    i.ownerId,
    i.sessionId,
    i.taskId,
    i.turnId,
    i.operationId,
    i.turnGeneration,
    lease.backendGeneration,
    lease.slotOrdinal,
    lease.slotGeneration,
  ]);
}
export class BrowserLeases {
  readonly operations: OperationsRecorder | undefined;
  private readonly lookup: GoChatBrowserDependencies["lookup"];
  private readonly translations: readonly QualifiedControlTranslation[];
  private readonly now: () => number;
  private readonly e2eOrigin: string | null;
  private readonly sessions = new Map<string, Session>();
  private readonly attempted = new Set<string>();
  constructor(deps: GoChatBrowserDependencies) {
    if (
      !deps ||
      typeof deps.lookup !== "function" ||
      !Array.isArray(deps.translations) ||
      (deps.nowMillis !== undefined && typeof deps.nowMillis !== "function")
    )
      fail("chat_browser_dependencies_missing");
    this.operations = deps.operations;
    this.e2eOrigin = fixtureOrigin(deps.e2eOrigin);
    this.lookup = deps.lookup;
    this.translations = copy(deps.translations);
    this.now = deps.nowMillis ?? Date.now;
    qualify(this.translations);
  }
  time(): number {
    const n = this.now();
    if (!Number.isSafeInteger(n) || n < 0) fail("chat_browser_clock_invalid");
    return n;
  }
  deadline(value: string): number {
    const n = Number(value),
      now = this.time();
    if (!Number.isSafeInteger(n) || n <= now || n - now > 15000)
      fail("chat_browser_deadline");
    return n;
  }
  private assignment(lease: BrowserLease): AssignedChatBrowser {
    const a = this.lookup(copy(lease));
    if (
      !a ||
      !isDeepStrictEqual(a.lease, lease) ||
      ![
        "persist:farol-app-chatgpt",
        "persist:farol-dev-chatgpt",
        "persist:farol-owner-preview-chatgpt",
      ].includes(a.partition) ||
      !a.api ||
      physicalMethods.some((name) => typeof a.api[name] !== "function")
    )
      fail("chat_browser_assignment_mismatch");
    return { lease: copy(lease), api: a.api, partition: a.partition };
  }
  current(s: Session, deadline: number): boolean {
    if (this.time() >= deadline) return false;
    try {
      const a = this.assignment(s.lease);
      return a.api === s.assigned.api && a.partition === s.assigned.partition;
    } catch {
      return false;
    }
  }
  private view(s: Session, deadline: number): GuardView {
    return {
      partition: s.assigned.partition,
      e2eOrigin: this.e2eOrigin,
      current: () => this.current(s, deadline),
      origin: () => s.origin,
      physical: () => s.physical,
      cid: () => s.cid,
      failed: () => s.failed,
    };
  }
  guard(s: Session, deadline: number, transition = false): PhysicalGuard {
    return sessionGuard(this.view(s, deadline), transition);
  }
  session(lease: BrowserLease): PreparedSession {
    const s = this.sessions.get(key(lease));
    if (!prepared(s)) fail("chat_browser_not_prepared");
    return s;
  }
  bound(s: Session, b: BrowserBinding): void {
    if (!s.binding || !isDeepStrictEqual(b, s.binding))
      fail("chat_browser_binding_mismatch");
  }
  async exclusive<T>(
    s: Session,
    run: () => Promise<T>,
    cleanup = false,
  ): Promise<T> {
    if (s.busy) fail("chat_browser_call_in_flight");
    if (s.failed && !cleanup)
      fail("chat_browser_observation_fenced", "unknown");
    s.busy = true;
    try {
      return await run();
    } catch (error) {
      s.failed = true;
      if (error instanceof BridgeError) throw error;
      fail("chat_browser_physical_unknown", "unknown");
    } finally {
      s.busy = false;
    }
  }
  async prepare(input: BrowserPrepare): Promise<BrowserPrepared> {
    shape("BrowserPrepare", input);
    input = copy(input);
    const deadline = this.deadline(input.deadlineMillis),
      k = key(input.lease);
    if (this.attempted.has(k) || this.attempted.size >= 4096)
      fail("chat_browser_prepare_consumed");
    const t = this.translations.find(
      (t) =>
        t.configSHA256 === input.target.resolution.configSHA256 &&
        t.translationId === input.target.resolution.translationId,
    );
    if (!t) fail("chat_browser_translation_unqualified");
    previous(input.target.previousUserTurnId, input.target.previousReplyId);
    if (
      input.target.mode === "new-saved"
        ? Boolean(
            input.target.conversationId || input.target.previousUserTurnId,
          )
        : !validId(input.target.conversationId)
    )
      fail("chat_browser_target_invalid");
    const selection = pin(input.target, t);
    const assigned = this.assignment(input.lease);
    let prior: PhysicalBinding | undefined;
    // The host has already assigned the validated Go Prepare. Retire only our
    // drained, physically settled transient correlation for that same route;
    // never allocate, queue, infer release from an ordinal or lift an unknown.
    for (const [oldKey, old] of this.sessions) {
      if (
        old.assigned.api !== assigned.api &&
        old.lease.slotOrdinal !== input.lease.slotOrdinal
      )
        continue;
      if (
        !prepared(old) ||
        old.busy ||
        old.failed ||
        !old.settled ||
        old.assigned.api !== assigned.api ||
        old.assigned.partition !== assigned.partition ||
        old.lease.identity.profileId !== input.lease.identity.profileId ||
        old.lease.backendGeneration !== input.lease.backendGeneration ||
        old.lease.slotOrdinal !== input.lease.slotOrdinal ||
        BigInt(input.lease.slotGeneration) <= BigInt(old.lease.slotGeneration)
      )
        fail("chat_browser_slot_fenced");
      prior = copy(old.physical);
      this.sessions.delete(oldKey);
    }
    if (this.sessions.size >= 5) fail("chat_browser_capacity");
    const s: Session = {
      lease: copy(input.lease),
      assigned,
      target: copy(input.target),
      translation: t,
      selection,
      verifyAttempted: false,
      sendAttempted: false,
      cancelAttempted: false,
      disposeAttempted: false,
      busy: false,
      failed: false,
      terminal: false,
      settled: false,
      answerSegments: 0,
      sequence: 0n,
      delivered: 0n,
      floor: 0n,
      events: [],
    };
    this.attempted.add(k);
    this.sessions.set(k, s);
    return this.exclusive(s, async () => {
      const guard = prepareGuard(this.view(s, deadline), s.target, prior);
      const reply = await s.assigned.api.prepare(
        {
          operationId: s.lease.identity.operationId,
          target:
            input.target.mode === "new-saved"
              ? { kind: "new-saved" }
              : {
                  kind: "owned-saved",
                  conversationId: input.target.conversationId,
                },
          deadlineMillis: deadline,
        },
        guard,
      );
      if (reply.state !== "prepared")
        fail(
          "chat_browser_prepare_unconfirmed",
          reply.state === "unknown" ? "unknown" : "refused",
        );
      if (
        !guard(reply.binding) ||
        (s.target.mode === "new-saved"
          ? reply.binding.phase !== "home"
          : reply.binding.phase !== "conversation" ||
            reply.binding.conversationId !== s.target.conversationId) ||
        ![
          "ready",
          "sign-in-required",
          "awaiting-owner",
          "unavailable",
        ].includes(reply.readiness)
      )
        fail("chat_browser_prepare_binding_unknown", "unknown");
      s.origin = copy(reply.binding);
      s.binding = wireBinding(s, reply.binding);
      s.physical = copy(reply.binding);
      s.readiness = reply.readiness;
      const result: BrowserPrepared = {
        saved: reply.binding.phase === "conversation",
        binding: copy(s.binding),
        readiness: reply.readiness,
        code: "PHYSICAL_PREPARED",
      };
      shape("BrowserPrepared", result);
      return result;
    });
  }
  async dispose(input: BrowserDispose): Promise<BrowserDisposed> {
    shape("BrowserDispose", input);
    input = copy(input);
    const deadline = this.deadline(input.deadlineMillis),
      s = this.session(input.lease);
    if (s.disposeAttempted) fail("chat_browser_dispose_consumed");
    return this.exclusive(
      s,
      async () => {
        s.disposeAttempted = true;
        s.failed = true;
        const origin = s.origin,
          guard = this.guard(s, deadline, true);
        if (!this.current(s, deadline))
          fail("chat_browser_assignment_mismatch");
        const binding = s.physical;
        const reply = await s.assigned.api.dispose(
          {
            operationId: s.lease.identity.operationId,
            binding: copy(binding),
            deadlineMillis: deadline,
          },
          guard,
        );
        const confirmed =
          this.current(s, deadline) &&
          reply.state === "destroyed" &&
          validView(reply.view, s.assigned.partition) &&
          sameView(origin, reply.view) &&
          validId(reply.destroyedWebContentsId);
        if (confirmed) this.sessions.delete(key(s.lease));
        return {
          lease: copy(input.lease),
          confirmed,
          code: confirmed
            ? "PHYSICAL_DESTROYED"
            : "PHYSICAL_DESTRUCTION_UNCONFIRMED",
        };
      },
      true,
    );
  }
}
