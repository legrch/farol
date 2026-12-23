// The verdicts of the context session model, computed here from the current
// TypeScript and replayed by modules/chat/domain/session. `vitest -u` rewrites
// the rows; nobody edits them by hand.
import { describe, expect, it } from "vitest";
import * as model from "../../src/modules/chat/domain/context-continuity";
import type {
  CompactionRequest,
  ContextBinding,
  ContextErrorCode,
  ContextOperation,
  ContextPhase,
  ContextSession,
  SummaryDispatch,
  ValidatedCheckpointIdentity,
} from "../../src/modules/chat/domain/context-continuity";

const phases = Object.keys({
  active: true,
  quiescing: true,
  checkpoint_requested: true,
  validated: true,
  durably_stored: true,
  handoff_offered: true,
  host_context_confirmed: true,
  old_epoch_retired: true,
  blocked: true,
  outcome_unknown: true,
} satisfies Record<ContextPhase, true>) as ContextPhase[];

const dispatches = Object.keys({
  not_observed: true,
  observed: true,
  result_received: true,
} satisfies Record<SummaryDispatch, true>) as SummaryDispatch[];

const codes = Object.keys({
  CONTEXT_OPERATION_INVALID: true,
  CONTEXT_OPERATION_CONFLICT: true,
  CONTEXT_OPERATION_IN_PROGRESS: true,
  CONTEXT_INVALID_TRANSITION: true,
  CHECKPOINT_BINDING_MISMATCH: true,
  CHECKPOINT_OPERATION_MISMATCH: true,
  CHECKPOINT_SOURCE_MISMATCH: true,
  CHECKPOINT_STALE_EPOCH: true,
} satisfies Record<ContextErrorCode, true>) as ContextErrorCode[];

const binding: ContextBinding = {
  ownerId: "owner-1",
  taskId: "task-1",
  hostThreadId: "thread-1",
  sessionId: "session-1",
  providerProfileId: "profile-1",
  modelId: "model-1",
  mode: "standard",
};
const bindingFields = Object.keys(binding) as (keyof ContextBinding)[];

const request: CompactionRequest = {
  operationId: "operation-1",
  source: "retained_agent",
  sourceBoundary: "boundary-1",
};

// 80 astral characters are 160 UTF-16 units: the domain counts units.
const lengths = [
  "",
  "a",
  "a".repeat(160),
  "a".repeat(161),
  "😀".repeat(80),
  "😀".repeat(80) + "a",
  "\ud800",
  " ",
];

const operations: (ContextOperation | null)[] = [null];
for (const summaryDispatch of dispatches)
  for (const checkpointId of [null, "checkpoint-1"])
    for (const hostContextRef of [null, "host-1"])
      operations.push({
        ...request,
        sourceEpoch: 2,
        summaryDispatch,
        checkpointId,
        hostContextRef,
      });

const states: ContextSession[] = [];
for (const phase of phases)
  for (const operation of operations)
    states.push({
      binding,
      epoch: 2,
      phase,
      operation,
      lastCheckpointId: "checkpoint-0",
      lastCompletedOperationId: "operation-0",
      lastCompletedRequest: {
        operationId: "operation-0",
        source: "canonical_history",
        sourceBoundary: "boundary-0",
      },
      blockedCode:
        phase === "blocked" || phase === "outcome_unknown"
          ? "SOURCE_RETIREMENT_UNKNOWN"
          : null,
    });
// A head that never completed anything, or whose record predates the request.
for (const phase of phases)
  for (const lastCompletedOperationId of [null, "operation-1", "operation-0"])
    states.push({
      binding,
      epoch: 1,
      phase,
      operation: null,
      lastCheckpointId: null,
      lastCompletedOperationId,
      lastCompletedRequest: null,
      blockedCode: null,
    });
for (const lastCompletedRequest of [
  request,
  { ...request, sourceBoundary: "boundary-9" },
  { ...request, source: "canonical_history" as const },
  { ...request, operationId: "operation-9" },
])
  states.push({
    binding,
    epoch: 3,
    phase: "active",
    operation: null,
    lastCheckpointId: "checkpoint-1",
    lastCompletedOperationId: lastCompletedRequest.operationId,
    lastCompletedRequest,
    blockedCode: null,
  });
// Every blocked code a retirement may be resumed from, and two it may not.
for (const phase of phases)
  for (const blockedCode of [
    null,
    "SOURCE_RETIREMENT_UNKNOWN",
    "SOURCE_RETIREMENT_SUPERSEDED",
    "CONTEXT_SUMMARY_CLEANUP_FAILED",
    "CONTEXT_RETIREMENT_STORE_FAILED",
    "SUMMARY_OBSERVATION_FAILED",
  ])
    states.push({
      binding,
      epoch: 2,
      phase,
      operation: operations[operations.length - 1]!,
      lastCheckpointId: null,
      lastCompletedOperationId: null,
      lastCompletedRequest: null,
      blockedCode,
    });

const identity: ValidatedCheckpointIdentity = {
  checkpointId: "checkpoint-2",
  operationId: "operation-1",
  binding,
  epoch: 2,
  source: "retained_agent",
  sourceBoundary: "boundary-1",
};
const identities: ValidatedCheckpointIdentity[] = [
  identity,
  { ...identity, checkpointId: "" },
  ...bindingFields.map((field) => ({
    ...identity,
    binding: { ...binding, [field]: "other" },
  })),
  { ...identity, epoch: 1 },
  { ...identity, epoch: 3 },
  { ...identity, operationId: "operation-9" },
  { ...identity, source: "canonical_history" },
  { ...identity, sourceBoundary: "boundary-9" },
  { ...identity, binding: { ...binding, mode: "other" }, epoch: 3 },
  { ...identity, epoch: 3, operationId: "operation-9" },
  { ...identity, operationId: "operation-9", sourceBoundary: "boundary-9" },
];

const requests: CompactionRequest[] = [
  request,
  { ...request, operationId: "operation-9" },
  { ...request, source: "canonical_history" },
  { ...request, sourceBoundary: "boundary-9" },
  { ...request, operationId: "operation-0" },
  {
    operationId: "operation-0",
    source: "canonical_history",
    sourceBoundary: "boundary-0",
  },
  {
    operationId: "operation-9",
    source: "canonical_history",
    sourceBoundary: "boundary-0",
  },
  { ...request, source: "other" as never },
  ...lengths.map((operationId) => ({ ...request, operationId })),
  ...lengths.map((sourceBoundary) => ({ ...request, sourceBoundary })),
];

type Call = (session: ContextSession, argument: never) => unknown;
const transitions: Record<string, readonly unknown[]> = {
  beginCompaction: requests,
  requestCheckpoint: [null],
  restoreActiveBeforeSummaryDispatch: [null],
  markSummaryDispatchObserved: [null],
  recordValidatedCheckpoint: identities,
  markCheckpointStored: [null],
  offerCheckpointHandoff: [null],
  restoreStoredBeforeHostOffer: [null],
  confirmHostContext: ["host-2", ...lengths],
  markOldEpochRetired: [null],
  activateNextEpoch: [null],
  blockContext: ["SUMMARY_OBSERVATION_FAILED", "", "a".repeat(161)],
  markContextOutcomeUnknown: ["HOST_HANDOFF_UNKNOWN", ""],
  resumeSourceRetirementCleanup: [null],
};
const predicates = [
  "createContextSession",
  "sameContextBinding",
  "sameContextSessionIdentity",
  "validContextBinding",
  "validCompactionRequest",
  "sameCompactionRequest",
];

const outcomes: string[] = [];
function outcomeIndex(session: ContextSession, result: unknown): number {
  const value = result as
    | { ok: true; value: ContextSession }
    | { ok: false; error: { code: string } };
  const outcome = value.ok
    ? {
        set: Object.fromEntries(
          Object.entries(value.value).filter(
            ([name, field]) =>
              JSON.stringify(field) !==
              JSON.stringify(session[name as keyof ContextSession]),
          ),
        ),
      }
    : { code: value.error.code };
  const text = JSON.stringify(outcome);
  const found = outcomes.indexOf(text);
  if (found >= 0) return found;
  return outcomes.push(text) - 1;
}

function rows() {
  const runs = Object.entries(transitions).flatMap(([name, calls]) =>
    calls.map((argument) => {
      const call = model[name as keyof typeof model] as unknown as Call;
      return {
        transition: name,
        argument,
        results: states.map((session) =>
          outcomeIndex(session, call(session, argument as never)),
        ),
      };
    }),
  );

  const bindings: ContextBinding[] = [binding];
  for (const field of bindingFields)
    for (const value of [...lengths, "other"])
      bindings.push({ ...binding, [field]: value });

  return {
    created: model.createContextSession(binding),
    bindings: bindings.map((candidate) => ({
      binding: candidate,
      valid: model.validContextBinding(candidate),
      same: model.sameContextBinding(binding, candidate),
      sameSession: model.sameContextSessionIdentity(binding, candidate),
    })),
    requests: requests.map((candidate) => ({
      request: candidate,
      valid: model.validCompactionRequest(candidate),
      same: model.sameCompactionRequest(request, candidate),
    })),
    states,
    runs,
    outcomes: outcomes.map((text) => JSON.parse(text) as unknown),
  };
}

function lines(document: Record<string, unknown>): string {
  const sections = Object.entries(document).map(([name, value]) =>
    Array.isArray(value)
      ? `${JSON.stringify(name)}: [\n${value.map((row) => JSON.stringify(row)).join(",\n")}\n]`
      : `${JSON.stringify(name)}: ${JSON.stringify(value)}`,
  );
  return `{\n${sections.join(",\n")}\n}\n`;
}

describe("context session rows", () => {
  it("cover every exported function, phase and refusal code", async () => {
    expect([...Object.keys(transitions), ...predicates].sort()).toEqual(
      Object.keys(model).sort(),
    );
    const document = rows();
    expect(new Set(document.states.map((state) => state.phase))).toEqual(
      new Set(phases),
    );
    const refused = new Set(
      (document.outcomes as { code?: string }[]).flatMap((outcome) =>
        outcome.code === undefined ? [] : [outcome.code],
      ),
    );
    expect([...refused].sort()).toEqual([...codes].sort());
    await expect(lines(document)).toMatchFileSnapshot(
      "../fixtures/context-session-rows.json",
    );
  });

  // Only the exact request that owns an unresolved operation is answered, and
  // nothing returns it to a phase a summary could be sent from.
  it("never reopen an unknown operation for a resubmission", () => {
    for (const session of states.filter(
      (state) => state.phase === "outcome_unknown" && state.operation,
    )) {
      for (const candidate of requests) {
        const begun = model.beginCompaction(session, candidate);
        if (begun.ok) expect(begun.value.phase).toBe("outcome_unknown");
      }
      expect(model.requestCheckpoint(session).ok).toBe(false);
      expect(model.restoreActiveBeforeSummaryDispatch(session).ok).toBe(false);
      expect(model.markSummaryDispatchObserved(session).ok).toBe(false);
    }
  });
});
