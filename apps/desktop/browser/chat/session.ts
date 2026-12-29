import type { OperationsRecorder } from "../../operations/recorder";
import type { QualifiedControlTranslation } from "../control.ts";
import { fail } from "../check.ts";
import { validate } from "../../bridge/wire.ts";
import type { ChatGptPublicTurn } from "../../chatgpt/scripts/public/turn.ts";
import type {
  BrowserLease,
  BrowserBinding,
  BrowserPrepare,
  BrowserPrepared,
  BrowserVerification,
  BrowserObservation,
} from "../../bridge/wire.ts";
import type {
  ChatGptPhysicalApi,
  PhysicalPartition,
  PhysicalBinding,
  PhysicalSelection,
  PhysicalWitness,
  PhysicalPrevious,
} from "../../physical/api.ts";

export type AssignedChatBrowser = Readonly<{
  lease: BrowserLease;
  api: ChatGptPhysicalApi;
  partition: PhysicalPartition;
}>;
export type GoChatBrowserDependencies = Readonly<{
  operations?: OperationsRecorder;
  lookup: (lease: BrowserLease) => AssignedChatBrowser | undefined;
  translations: readonly QualifiedControlTranslation[];
  // Explicit trusted harness input; never read from a wire request or environment.
  // Selection pins one loopback origin and excludes the production destination.
  e2eOrigin?: string | null;
  nowMillis?: () => number;
}>;
export type Session = {
  lease: BrowserLease;
  assigned: AssignedChatBrowser;
  target: BrowserPrepare["target"];
  translation: QualifiedControlTranslation;
  selection: PhysicalSelection;
  origin?: PhysicalBinding;
  physical?: PhysicalBinding;
  binding?: BrowserBinding;
  cid?: string;
  witness?: PhysicalWitness;
  witnessSnapshot?: PhysicalWitness;
  verification?: BrowserVerification;
  verifyAttempted: boolean;
  sendAttempted: boolean;
  sentAt?: number;
  turnObservation?:
    ReturnType<NonNullable<OperationsRecorder["begin"]>> | undefined;
  /** Cancel recorded the end of the turn; a later frame adds no second one. */
  endRecorded?: boolean;
  sendOutcome?: "submitted" | "not-sent" | "unknown";
  cancelAttempted: boolean;
  disposeAttempted: boolean;
  busy: boolean;
  failed: boolean;
  userId?: string;
  replyId?: string;
  semantic?: ChatGptPublicTurn;
  terminal: boolean;
  settled: boolean;
  answerSegments: number;
  readiness?: BrowserPrepared["readiness"];
  lastSignal?: string;
  sequence: bigint;
  delivered: bigint;
  floor: bigint;
  events: BrowserObservation[];
};
export type PreparedSession = Session & {
  origin: PhysicalBinding;
  physical: PhysicalBinding;
  binding: BrowserBinding;
};

export function prepared(s: Session | undefined): s is PreparedSession {
  return !!(s?.binding && s.origin && s.physical);
}

export function shape(name: string, input: unknown): void {
  if (!validate(name, input)) fail("chat_browser_invalid_boundary");
}
export function copy<T>(input: T): T {
  return structuredClone(input);
}
export function previous(
  userTurnId: string,
  replyId: string,
): PhysicalPrevious {
  if (Boolean(userTurnId) !== Boolean(replyId))
    fail("chat_browser_previous_pair");
  return userTurnId ? { userTurnId, replyId } : null;
}
export function wireBinding(s: Session, b: PhysicalBinding): BrowserBinding {
  return {
    lease: copy(s.lease),
    viewId: b.viewId,
    viewGeneration: String(b.viewGeneration),
    documentGeneration: String(b.documentGeneration),
    conversationId: b.conversationId ?? "",
    providerState: b.phase === "home" ? "home" : "bound",
  };
}
