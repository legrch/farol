import { createHash } from "node:crypto";
import { BridgeError } from "../bridge/client.ts";
import type { ConnectionCheckBridge } from "../bridge/check.ts";
import type { ComputerCheckPrepareRequest } from "../bridge/wire.ts";
import type { ChatGptTaskObserver } from "../../../src/apps/desktop/chatgpt/route.ts";
import type { ConnectionCheckSteps } from "../../../src/pkg/product-settings/evidence.ts";

export type ExplicitConnectionCheck = Readonly<{
  kind: "connector.test-connection";
  operationId: string;
  taskId: string;
}>;
export type ConnectionCheckCode =
  | "CONNECTION_CHECK_PREREQUISITES_REQUIRED"
  | "CONNECTION_CHECK_HOST_NOT_READY"
  | "CONNECTOR_APP_TARGET_REQUIRED"
  | "CONNECTION_CHECK_CONNECTOR_NOT_SET_UP"
  | "CONNECTION_CHECK_RUNTIME_NOT_RUNNING"
  | "CONNECTION_CHECK_SETUP_UNRESOLVED"
  | "CONNECTION_CHECK_BLOCKED"
  | "CONNECTION_CHECK_OUTCOME_UNKNOWN"
  | "CONNECTION_CHECK_ALREADY_ATTEMPTED"
  | "CONNECTION_CHECK_OWNER_CHANGED"
  | "CHATGPT_COMPOSER_DRAFT_PRESENT"
  | "CHATGPT_COMPOSER_UNAVAILABLE"
  | "CHATGPT_UI_UNRECOGNIZED"
  | "CHATGPT_TEMPORARY_CHAT_REQUIRED"
  | "CHATGPT_INSTANT_MODEL_REQUIRED"
  | "CHATGPT_APP_SELECTION_MISSING"
  | "CHATGPT_APP_SELECTION_AMBIGUOUS"
  | "CHATGPT_APP_SELECTION_CONFLICT"
  | "CHATGPT_APP_SELECTION_LOST"
  | "CHATGPT_SIGN_IN_REQUIRED"
  | "CHATGPT_ROUTE_UNAVAILABLE"
  | "CHATGPT_TASK_IN_PROGRESS";
export class ConnectionCheckRefusal extends Error {
  constructor(readonly code: ConnectionCheckCode) {
    super(code);
  }
}
export type ConnectionCheckCommandResult =
  | Readonly<{
      state: "verified";
      operationId: string;
      receiptDigest: string;
      retained: boolean;
      // What this check did at each best-effort preparation step; absent for a
      // replayed historical result.
      steps?: ConnectionCheckSteps;
    }>
  | Readonly<{
      state: "refused" | "unknown";
      operationId: string;
      code: ConnectionCheckCode;
    }>;
// What the page said of a message it did not send, as the check says it, or
// null where it gave no reason of its own.
const pageRefusals: Readonly<Record<string, ConnectionCheckCode>> = {
  CHATGPT_SIGN_IN_REQUIRED: "CHATGPT_SIGN_IN_REQUIRED",
  CHATGPT_PAGE_UNREACHABLE: "CHATGPT_ROUTE_UNAVAILABLE",
  CHATGPT_TASK_IN_PROGRESS: "CHATGPT_TASK_IN_PROGRESS",
  CHATGPT_COMPOSER_DRAFT_PRESENT: "CHATGPT_COMPOSER_DRAFT_PRESENT",
  CHATGPT_COMPOSER_UNAVAILABLE: "CHATGPT_COMPOSER_UNAVAILABLE",
  CHATGPT_UI_UNRECOGNIZED: "CHATGPT_UI_UNRECOGNIZED",
  CHATGPT_APP_SELECTION_MISSING: "CHATGPT_APP_SELECTION_MISSING",
  CHATGPT_APP_SELECTION_AMBIGUOUS: "CHATGPT_APP_SELECTION_AMBIGUOUS",
  CHATGPT_APP_SELECTION_CONFLICT: "CHATGPT_APP_SELECTION_CONFLICT",
  CHATGPT_APP_SELECTION_LOST: "CHATGPT_APP_SELECTION_LOST",
};
export const pageRefusal = (code: string | null): ConnectionCheckCode | null =>
  code !== null && Object.hasOwn(pageRefusals, code)
    ? pageRefusals[code]!
    : null;
// Ping binds no document: this digest only fills the field Go requires.
export type ConnectionCheckDocument = Readonly<{ documentDigest: string }>;
export type ConnectionCheckBrowser = Readonly<{
  selection: Omit<
    ComputerCheckPrepareRequest,
    "operationId" | "documentDigest"
  >;
  prepareDocument(): Promise<ConnectionCheckDocument>;
  send(
    prompt: string,
    observer: ChatGptTaskObserver & {
      connectionCheck: true;
      readConnectorReceipt(): Promise<boolean>;
    },
  ): Promise<Readonly<{ state: string; code: string | null }>>;
}>;
type GoOwner = Pick<
  ConnectionCheckBridge,
  "claim" | "prepare" | "advance" | "observe"
> &
  Readonly<{
    /** This engine is gone, and with it every receipt it could still have. */
    lost(): boolean;
  }>;
/** How long Ping keeps waiting for the model's connector call after the prompt
 * was sent, counted from the dispatch. */
export const CONNECTION_CHECK_RECEIPT_WAIT_MS = 90_000;
const CONNECTION_CHECK_RECEIPT_POLL_MS = 500;
/** Clock and wait of the receipt window; tests inject their own. */
export type ConnectionCheckTiming = Readonly<{
  receiptWaitMs: number;
  pollMs: number;
  now(): number;
  delay(ms: number): Promise<void>;
}>;
const realTiming: ConnectionCheckTiming = {
  receiptWaitMs: CONNECTION_CHECK_RECEIPT_WAIT_MS,
  pollMs: CONNECTION_CHECK_RECEIPT_POLL_MS,
  now: () => performance.now(),
  delay: (ms) => new Promise((resolve) => setTimeout(resolve, ms)),
};
// Go settled the check as unknown because the connector slot could not record
// the Send (apps/engine/modules/computer/desktop/check/outcome.go): a known terminal answer, not a lost reply.
const sendUnrecorded = (error: unknown) =>
  error instanceof BridgeError &&
  error.code === "computer_connection_check_send_unrecorded";
export const connectionCheckDigest = (value: string) =>
  createHash("sha256").update(value).digest("hex");

// Why Go lets no check begin (apps/engine/modules/computer/domain/connector/begin.go).
// It answers so before it records an attempt, so there is none to refuse.
const causes: readonly string[] = [
  "CONNECTION_CHECK_HOST_NOT_READY",
  "CONNECTION_CHECK_SETUP_UNRESOLVED",
  "CONNECTION_CHECK_CONNECTOR_NOT_SET_UP",
  "CONNECTION_CHECK_RUNTIME_NOT_RUNNING",
  "CONNECTOR_APP_TARGET_REQUIRED",
  "CONNECTION_CHECK_OWNER_CHANGED",
  "CONNECTION_CHECK_ALREADY_ATTEMPTED",
] satisfies ConnectionCheckCode[];
/** The cause a refused claim names, or null for any other failure of it. */
export const claimRefusal = (error: unknown): ConnectionCheckCode | null =>
  error instanceof BridgeError &&
  error.state === "refused" &&
  causes.includes(error.code)
    ? (error.code as ConnectionCheckCode)
    : null;

/** Why the connector cannot carry a Full check. Ping asks Go, whose rule names
 * the same causes in the same order (CheckFacts in domain/connector/begin.go):
 * an unconfirmed outcome comes first, then a connection not set up, then one
 * that is down, then an app not chosen. "Not set up" means no folder or
 * no tunnel: a connection that was stopped, or left by another build or
 * generation, is down and not never set up. */
export function connectionCheckRuntimeRefusal(input: {
  appSelected: boolean;
  workspaceKnown: boolean;
  tunnelPresent: boolean;
  runtimeState: "ready" | "unreachable" | "outcome_unknown" | "missing";
  buildCurrent: boolean;
  generationsCurrent: boolean;
  running: boolean;
  unresolvedEffect: boolean;
}): ConnectionCheckCode | null {
  if (input.unresolvedEffect || input.runtimeState === "outcome_unknown")
    return "CONNECTION_CHECK_SETUP_UNRESOLVED";
  if (!input.workspaceKnown || !input.tunnelPresent)
    return "CONNECTION_CHECK_CONNECTOR_NOT_SET_UP";
  if (
    input.runtimeState !== "ready" ||
    !input.buildCurrent ||
    !input.generationsCurrent ||
    !input.running
  )
    return "CONNECTION_CHECK_RUNTIME_NOT_RUNNING";
  return input.appSelected ? null : "CONNECTOR_APP_TARGET_REQUIRED";
}

// Mechanical Desktop adapter only: Go retains identity, mode, nonce, phases and
// receipts. No TS journal, authority owner, restart, repair or Send retry exists.
// capture runs ONLY after a confirmed FIRST claim; duplicate IDs observe before
// resolving today's runtime, app, selected browser document or settings scope.
export async function runExplicitConnectionCheck(
  command: ExplicitConnectionCheck,
  go: GoOwner,
  capture: () => Promise<ConnectionCheckBrowser>,
  timingOverride: Partial<ConnectionCheckTiming> = {},
): Promise<ConnectionCheckCommandResult> {
  const timing: ConnectionCheckTiming = { ...realTiming, ...timingOverride };
  const operationId = command.operationId;
  const unknown = (): ConnectionCheckCommandResult => ({
    state: "unknown",
    operationId,
    code: "CONNECTION_CHECK_OUTCOME_UNKNOWN",
  });
  const refused = (
    code: ConnectionCheckCode,
  ): ConnectionCheckCommandResult => ({ state: "refused", operationId, code });
  const fingerprint = connectionCheckDigest(
    JSON.stringify({
      schema: 1,
      kind: command.kind,
      operationId,
      taskId: command.taskId,
    }),
  );
  let first: boolean;
  try {
    first = (await go.claim({ operationId, fingerprint })).first;
  } catch (error) {
    if (error instanceof ConnectionCheckRefusal) return refused(error.code);
    if (error instanceof BridgeError && error.state === "refused")
      return refused(claimRefusal(error) ?? "CONNECTION_CHECK_BLOCKED");
    return unknown();
  }
  if (!first) {
    try {
      const prior = await go.observe(operationId);
      if (prior.phase === "verified" && prior.receiptDigest)
        return {
          state: "verified",
          operationId,
          receiptDigest: prior.receiptDigest,
          retained: true,
        };
      return prior.phase === "refused_before_send"
        ? refused("CONNECTION_CHECK_BLOCKED")
        : unknown();
    } catch {
      return unknown();
    }
  }
  let steps: ConnectionCheckSteps | undefined;
  let rpcUncertain = false;
  let dispatchRequested = false;
  let authorized = false;
  let authorizedAt = 0;
  let sendAcknowledged = false;
  const advance = async (
    stage: "dispatch" | "sent" | "confirm" | "unknown" | "refuse",
  ) => {
    try {
      return await go.advance({ operationId, stage });
    } catch (error) {
      // A lost Send acknowledgement, once the dispatch is authorized, says
      // nothing about the connector call: the receipt is still read (never the
      // acknowledgement again, and never a second Send) until the window
      // closes. Go's classified answer that it could not record the Send is
      // different: it has already settled the check as unknown, so the check
      // ends at once with no further publication. Every other lost reply
      // leaves the record in a state only observation may settle.
      if (stage !== "sent" || sendUnrecorded(error)) rpcUncertain = true;
      throw error;
    }
  };
  const refuseBeforeDispatch = async (code: ConnectionCheckCode) => {
    if (dispatchRequested || rpcUncertain) return unknown();
    try {
      await advance("refuse");
      return refused(code);
    } catch {
      return unknown();
    }
  };
  let browser: ConnectionCheckBrowser;
  let document: ConnectionCheckDocument;
  try {
    browser = await capture();
    document = await browser.prepareDocument();
  } catch (error) {
    return refuseBeforeDispatch(
      error instanceof ConnectionCheckRefusal
        ? error.code
        : "CONNECTION_CHECK_PREREQUISITES_REQUIRED",
    );
  }
  let prepared: Awaited<ReturnType<GoOwner["prepare"]>>;
  try {
    prepared = await go.prepare({
      ...browser.selection,
      operationId,
      documentDigest: document.documentDigest,
    });
  } catch {
    return unknown();
  } // A possibly published preparation is observation-only.
  const receiptAvailable = async () => {
    // Asked first: a Send that still waits for the receipt has to end too.
    if (go.lost()) throw new BridgeError("unavailable", "backend_unavailable");
    if (!authorized || rpcUncertain) return false;
    const value = await go.observe(operationId);
    if (
      value.operationId !== operationId ||
      value.mode !== prepared.mode ||
      value.checkId !== prepared.checkId
    )
      throw new BridgeError("unknown", "connection_check_crossed_observation");
    return (
      value.receiptAvailable &&
      (value.phase === "dispatch_intent" || value.phase === "send_acknowledged")
    );
  };
  type SendOutcome =
    | Readonly<{ threw: true }>
    | Readonly<{
        threw: false;
        result: Readonly<{ state: string; code: string | null }>;
      }>;
  let sendOutcome: SendOutcome | undefined;
  let wake: () => void = () => {};
  const sendSettled = new Promise<void>((resolve) => {
    wake = resolve;
  });
  // Ping is Farol's own best-effort check, not a system operation: no
  // document, owner or page identity is bound to its Send, so a double click
  // or an interruption may send it twice or not at all. Go still records the
  // one permit, the Send acknowledgement and the connector receipt.
  void browser
    .send(prepared.prompt, {
      connectionCheck: true,
      onProfileSteps: (reported) => {
        steps = reported;
      },
      onDispatchIntent: async () => {
        // This guard is consumed BEFORE the first RPC await. Neither a browser
        // callback repeated by a layout race nor a lost RPC reply can re-arm.
        if (dispatchRequested)
          throw new BridgeError("unknown", "connection_check_no_permit");
        dispatchRequested = true;
        const permit = await advance("dispatch");
        if (!permit.sendAuthorized || permit.phase !== "dispatch_intent")
          throw new BridgeError("unknown", "connection_check_no_permit");
        authorized = true;
        authorizedAt = timing.now();
      },
      onSendAcknowledged: async () => {
        if (!authorized || sendAcknowledged || rpcUncertain)
          throw new BridgeError("unknown", "connection_check_crossed_send_ack");
        sendAcknowledged = true;
        await advance("sent");
      },
      readConnectorReceipt: receiptAvailable,
    })
    .then(
      (result): SendOutcome => ({ threw: false, result }),
      (): SendOutcome => ({ threw: true }),
    )
    .then((outcome) => {
      sendOutcome = outcome;
      wake();
    });
  // The browser's own wait is not the check's. The model may call the
  // connector while ChatGPT is still "Thinking", long before the page-side wait
  // ends, or the page-side wait may end first (a page that moved, a failed
  // probe, a reply that looks finished). Neither says anything about the
  // connector call, and its receipt is read from Go, not from the page. So the
  // receipt is read from the moment of dispatch, concurrently with the Send,
  // and the result is returned as soon as it is there, with the Send still
  // running. The Send is never cancelled and never repeated; whoever called
  // this keeps its admission until the Send itself has settled.
  //
  // One terminal publication: the first of "verified" and "unknown" returns
  // and ends the loop. The window that began at the dispatch bounds the
  // waiting, not the truth: a receipt bound to this exact check that is there
  // when the window is judged is accepted, and a receipt that shows up after
  // the unknown was published publishes nothing further.
  const windowMs = () => timing.receiptWaitMs;
  for (;;) {
    if (sendOutcome) {
      // A Send that rejected is a Send that settled: once the dispatch was
      // authorized it says nothing about the connector call either, so the
      // receipt is still read until the window closes. Without a permit there
      // was nothing to wait for.
      const result = sendOutcome.threw ? undefined : sendOutcome.result;
      if (
        result &&
        !dispatchRequested &&
        (result.state === "failed_before_submit" ||
          result.state === "not_authenticated")
      ) {
        return refuseBeforeDispatch(
          pageRefusal(result.code) ?? "CONNECTION_CHECK_PREREQUISITES_REQUIRED",
        );
      }
      if (!authorized || rpcUncertain) return unknown();
    }
    // The next engine has no receipt of this check, and it is not started
    // before the check's admissions are given back.
    if (go.lost()) return unknown();
    // A failed read is "not yet", never an end: only the final state decides.
    // A lost browser acknowledgement is the same case: only the exact original
    // Go receipt confirms, and the browser is never activated a second time.
    let seen = false;
    try {
      seen = await receiptAvailable();
    } catch {
      seen = false;
    }
    // The reply may have been classified while that read was in flight: a known
    // terminal failure wins over a receipt read that began before it, and no
    // confirm or unknown advance follows.
    if (rpcUncertain) return unknown();
    if (seen) {
      try {
        const confirmed = await advance("confirm");
        if (confirmed.phase === "verified" && confirmed.receiptDigest)
          return {
            state: "verified",
            operationId,
            receiptDigest: confirmed.receiptDigest,
            retained: false,
            ...(steps ? { steps } : {}),
          };
      } catch {
        /* Preserve the original record and never replay any phase RPC. */
      }
      return unknown();
    }
    if (rpcUncertain) return unknown();
    if (authorized && timing.now() >= authorizedAt + windowMs()) {
      try {
        // Waiting ended, not custody. This is one monotonic UNKNOWN
        // publication, not a second Send or a replacement operation after an
        // uncertain RPC.
        await advance("unknown");
      } catch {
        /* Preserve the original record and never replay any phase RPC. */
      }
      return unknown();
    }
    const untilWindowEnds = authorized
      ? Math.max(0, authorizedAt + windowMs() - timing.now())
      : timing.pollMs;
    const pause = timing.delay(Math.min(timing.pollMs, untilWindowEnds));
    // A Send that settles ends the pause at once; one that has settled already
    // is not waited on again.
    await (sendOutcome ? pause : Promise.race([pause, sendSettled]));
  }
}
