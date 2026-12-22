import fs from "node:fs";
import { expect, it, vi } from "vitest";
import { z } from "zod";
import { OperationsDiagnosticsSchema } from "../../apps/desktop/renderer/operations-contract";
import {
  operationCodesByOutcome,
  mappedOperationOutcome,
  type OperationOutcomeCode,
} from "../../apps/desktop/renderer/operation-outcomes";
import {
  operationResult,
  observedOperationResult,
  observeOperation,
} from "../../apps/desktop/operations/observe";
import { createTotalOperationsRecorder } from "../../apps/desktop/operations/recorder";
import { recordedModelTurn } from "../../apps/desktop/operations/model-turn";
import { declaredOperationOutcomes } from "./operations-outcome-inventory";
import {
  chatTerminalOperationCode,
  recordableOperationCode,
} from "../../apps/desktop/renderer/operations-vocabulary";
import type { ProductConfigurationResult } from "../../src/pkg/product-settings/contract";
import {
  ProductTaskCommandResultSchema,
  type ProductTaskCommandResult,
} from "../../src/modules/chat/contract/product-task";
import type { ReadonlyComputerCallResponse } from "../../src/modules/computer/contract/readonly-computer-contract";
import type { MutableComputerCallResponse } from "../../src/modules/computer/contract/mutable-computer-contract";
import type { BackendLifecycleObservation } from "../../apps/desktop/bridge/client";
import { configurationOperation } from "../../apps/desktop/operations/configuration";
import { nativeRefusalReasons } from "../../apps/desktop/renderer/native-refusal";

type Mapped<T> = Exclude<T, OperationOutcomeCode> extends never ? true : false;
// Compiler coverage comes from the actual inferred contracts, including enums
// imported from other files, rather than depending only on literal extraction.
const closedContractCoverage: [
  Mapped<BackendLifecycleObservation["code"]>,
  Mapped<Extract<ProductConfigurationResult, { ok: false }>["error"]>,
  Mapped<Extract<ProductTaskCommandResult, { ok: false }>["error"]>,
  Mapped<Extract<ReadonlyComputerCallResponse, { ok: false }>["error"]["code"]>,
  Mapped<Extract<MutableComputerCallResponse, { ok: false }>["error"]["code"]>,
] = [true, true, true, true, true];

const metadata = { source: "You", kind: "general.update", target: {} } as const;

it("preserves original Computer Stop and C4 transition phase certainty", () => {
  // Dispatch/effect intents may have crossed their effect boundary already.
  // ACKs establish only the named sub-effect, not the whole operation.
  const phases = [
    ["claimed", "pending"],
    ["dispatch_intent", "unknown"],
    ["send_acknowledged", "pending"],
    ["refused_before_send", "refused"],
    ["intent", "pending"],
    ["withdraw_intent", "unknown"],
    ["withdraw_ack", "pending"],
    ["settings_intent", "unknown"],
    ["settings_ack", "pending"],
    ["publish_intent", "unknown"],
    ["publish_ack", "pending"],
    ["close_intent", "unknown"],
    ["close_ack", "pending"],
    ["admission_intent", "pending"],
    ["stop_intent", "unknown"],
    ["stop_ack", "pending"],
    ["cleanup_intent", "unknown"],
    ["cleanup_ack", "pending"],
    ["prerequisite_complete", "done"],
    ["refused_before_stop", "refused"],
    ["unresolved", "unknown"],
    ["committed-not-active", "unknown"],
    ["current-qualified", "done"],
  ] as const;
  for (const [code, outcome] of phases) {
    expect(mappedOperationOutcome(code), code).toBe(outcome);
    expect(operationResult({ status: "ok", code }), code).toEqual({
      outcome,
      code,
    });
    // A lost original acknowledgement always outweighs a historical phase.
    expect(
      operationResult({ status: "outcome_unknown", code }).outcome,
      code,
    ).toBe("unknown");
  }
});

it.each([
  ["WORKSPACE_TRANSITION_REFUSED", "refused"],
  ["WORKSPACE_TRANSITION_PENDING", "refused"],
  ["WORKSPACE_TRANSITION_OUTCOME_UNKNOWN", "unknown"],
  ["COMPUTER_STOP_PREREQUISITE_REFUSED", "refused"],
  ["COMPUTER_STOP_PREREQUISITE_PENDING", "refused"],
  ["COMPUTER_STOP_PREREQUISITE_CAPACITY", "refused"],
  ["COMPUTER_STOP_PREREQUISITE_UNKNOWN", "unknown"],
  ["computer_stop_refused", "refused"],
  ["computer_stop_pending", "refused"],
  ["computer_stop_capacity", "refused"],
  ["WORKSPACE_BOOT_IDENTITY_UNAVAILABLE", "unknown"],
  ["WORKSPACE_IDENTITY_INVALID", "refused"],
  ["WORKSPACE_IDENTITY_UNSUPPORTED", "refused"],
  ["WORKSPACE_IDENTITY_UNAVAILABLE", "unknown"],
  ["WORKSPACE_IDENTITY_CLOSED", "unknown"],
  ["WORKSPACE_ANCHOR_DIFFERENT_MOUNT", "refused"],
  ["WORKSPACE_ANCHOR_CLOSE_UNCONFIRMED", "unknown"],
  ["WORKSPACE_ANCHOR_UNAVAILABLE", "unknown"],
  ["WORKSPACE_CURRENT_NATIVE_CUSTODY_UNKNOWN", "unknown"],
  ["WORKSPACE_CURRENT_QUALIFICATION_UNAVAILABLE", "unknown"],
  ["CONTINUITY_NATIVE_OR_SETTINGS_CHANGED", "refused"],
  ["CONTINUITY_PUBLICATION_FENCED", "unknown"],
  ["ORIGINAL_STOP_SETTINGS_CHANGED", "refused"],
  ["ORIGINAL_STOP_SETTINGS_FENCED", "unknown"],
  ["computer_original_stop_input_invalid", "refused"],
  ["computer_original_stop_admission_crossed", "unknown"],
  ["computer_original_stop_unavailable", "unknown"],
  ["computer_continuity_status_crossed", "unknown"],
  ["host_original_stop_connector_unavailable", "unknown"],
] as const)(
  "classifies protected Computer ownership code %s as %s",
  (code, outcome) => {
    expect(mappedOperationOutcome(code)).toBe(outcome);
    expect(operationResult({ status: "ok", code })).toEqual({
      outcome,
      code,
    });
    expect(operationResult({ status: "outcome_unknown", code }).outcome).toBe(
      "unknown",
    );
  },
);

it("classifies GitHub release discovery failures without guessing new codes", () => {
  for (const code of [
    "UPDATE_INTERRUPTED",
    "UPDATE_INVALID_INSTALLED_VERSION",
    "UPDATE_INVALID_MANIFEST",
    "UPDATE_INVALID_RELEASE_METADATA",
    "UPDATE_MISSING_ASSET",
    "UPDATE_OVERSIZE",
    "UPDATE_PACKAGE_MISMATCH",
    "UPDATE_RELEASE_CATALOGUE_INCOMPLETE",
    "UPDATE_RELEASE_FORMAT_NEWER",
    "UPDATE_RELEASE_MISMATCH",
    "UPDATE_WRONG_PROVENANCE",
  ]) {
    expect(operationResult({ ok: false, error: code })).toEqual({
      outcome: "refused",
      code,
    });
    expect(operationResult({ status: "outcome_unknown", code }).outcome).toBe(
      "unknown",
    );
  }
  expect(
    operationResult({ ok: false, error: "UPDATE_NETWORK_FAILURE" }),
  ).toEqual({
    outcome: "failed",
    code: "UPDATE_NETWORK_FAILURE",
  });
  expect(
    operationResult({ ok: false, error: "UPDATE_FUTURE_ERROR" }).outcome,
  ).toBe("unknown");
});

it("records the connection prompt separately and only acknowledges its send", () => {
  const operationId = "44444444-4444-4444-8444-444444444444";
  const command = {
    kind: "chatgpt.run-deep-test",
    operationId,
    taskId: "",
    test: "connection",
  } as const;
  expect(configurationOperation(command)).toMatchObject({
    source: "You",
    kind: "chatgpt.run-connection-test",
  });
  expect(
    observedOperationResult("chatgpt.run-connection-test", {
      ok: true,
      evidence: {
        kind: "chatgpt.deep-test-result",
        operationId,
        state: "send_requested",
        code: null,
      },
    }),
  ).toEqual({ outcome: "done", code: "CHATGPT_SEND_REQUESTED" });
});

it("records a proven Deep test pre-submit refusal without inventing an unknown send", () => {
  const evidence = {
    kind: "chatgpt.deep-test-result",
    operationId: "44444444-4444-4444-8444-444444444444",
    state: "failed_before_submit",
    code: "CHATGPT_APP_SELECTION_LOST",
  };
  expect(
    observedOperationResult("chatgpt.run-deep-test", { ok: true, evidence }),
  ).toEqual({ outcome: "refused", code: "CHATGPT_APP_SELECTION_LOST" });
  expect(
    observedOperationResult("chatgpt.run-deep-test", {
      ok: true,
      evidence: { ...evidence, state: "outcome_unknown" },
    }),
  ).toEqual({ outcome: "unknown", code: "CHATGPT_APP_SELECTION_LOST" });
});

it.each(["helper_lifetime_deadline_expired", "helper_lifetime_unknown"])(
  "preserves the original helper lifetime uncertainty code %s",
  (code) => {
    expect(recordableOperationCode(code)).toBe(code);
    expect(
      operationResult({ status: "outcome_unknown", reason: code }),
    ).toEqual({ outcome: "unknown", code });
    expect(operationResult({ ok: true, code })).toEqual({
      outcome: "unknown",
      code,
    });
  },
);

it.each([
  "PROCESS_PREPARATION_DEADLINE",
  "PROCESS_PREPARATION_SCOPE_REFUSED",
  "PROCESS_PREPARATION_POLICY_MISMATCH",
  "PROCESS_PREPARATION_AUTHORIZATION_CHANGED",
  "PROCESS_CONTROL_LIFETIME_MISMATCH",
  "UPDATE_HELPER_LIFETIME_UNAVAILABLE",
  "helper_lifetime_unavailable",
])("records known preparation refusal %s without promoting UNKNOWN", (code) => {
  expect(operationResult({ status: "refused", code })).toEqual({
    outcome: "refused",
    code,
  });
  expect(operationResult({ status: "outcome_unknown", code })).toEqual({
    outcome: "unknown",
    code,
  });
  expect(operationResult({ status: "unknown", code })).toEqual({
    outcome: "unknown",
    code,
  });
});

it("observes a preparation refusal without altering the original reply", async () => {
  const record = vi.fn();
  const reply = {
    status: "refused",
    error: { code: "PROCESS_PREPARATION_DEADLINE" },
  };
  const original = Promise.resolve(reply);
  expect(
    observeOperation(
      { record },
      { ...metadata, kind: "computer_shell_start" },
      () => original,
    ),
  ).toBe(original);
  expect(await original).toBe(reply);
  expect(record.mock.calls[0]?.slice(1, 3)).toEqual([
    "refused",
    "PROCESS_PREPARATION_DEADLINE",
  ]);
});

it.each([
  ["computer_shell_read", { state: "running" }],
  ["computer_shell_cancel", { status: "requested" }],
] as const)(
  "records a completed %s observation without claiming command completion",
  async (kind, data) => {
    const record = vi.fn();
    const value = { status: "ok", data };
    const original = Promise.resolve(value);
    expect(
      observeOperation({ record }, { ...metadata, kind }, () => original),
    ).toBe(original);
    expect(await original).toBe(value);
    expect(record.mock.calls[0]?.[1]).toBe("done");
    expect(operationResult(value).outcome).toBe("pending");
    const unknown = Promise.resolve({
      ...value,
      code: "PROCESS_OUTCOME_UNKNOWN",
    });
    await observeOperation({ record }, { ...metadata, kind }, () => unknown);
    expect(record.mock.calls.at(-1)?.[1]).toBe("unknown");
  },
);

it("does not turn a rejected promise carrying a success code into done", async () => {
  const record = vi.fn();
  const error = { kind: "completed", code: "PHYSICAL_SEND_ACKNOWLEDGED" };
  const original = Promise.reject(error);
  expect(observeOperation({ record }, metadata, () => original)).toBe(original);
  await expect(original).rejects.toBe(error);
  expect(record.mock.calls[0]!.slice(1, 3)).toEqual([
    "unknown",
    "PHYSICAL_SEND_ACKNOWLEDGED",
  ]);
});

it.each([0, 1, 999, NaN, Infinity, 200.5])(
  "does not interpret an invalid numeric status %s as HTTP success",
  (status) => {
    expect(operationResult({ status })).toEqual({
      outcome: "unknown",
      code: "OPERATION_CODE_UNMAPPED",
    });
  },
);

it("counts lost unknown observations after normalizing an unlisted code", async () => {
  const recorder = createTotalOperationsRecorder({
    record: () => Promise.reject(Error("disk unavailable")),
  });
  recorder.record(metadata, "done", "UNLISTED_RESULT_CODE", 0);
  await new Promise<void>((resolve) => setImmediate(resolve));
  expect(recorder.diagnostics()).toEqual({
    unmappedCodes: 1,
    writeFailures: 1,
    droppedEntries: 1,
    unrecordedUncertainEntries: 1,
    rejectedMetadata: 0,
    recentRejections: [],
  });
});

it("counts a schema rejection apart from a write failure, with facts only", async () => {
  const recorder = createTotalOperationsRecorder({ record: vi.fn() });
  recorder.record(
    { ...metadata, prompt: "PRIVATE_TEXT" } as never,
    "unknown",
    null,
    1,
  );
  recorder.record(
    { source: "You", kind: "PRIVATE_KIND", target: {} } as never,
    "done",
    null,
    1,
  );
  await new Promise<void>((resolve) => setImmediate(resolve));
  const diagnostics = recorder.diagnostics();
  expect(diagnostics).toMatchObject({
    writeFailures: 0,
    rejectedMetadata: 2,
    droppedEntries: 2,
    unrecordedUncertainEntries: 1,
  });
  expect(diagnostics.recentRejections[0]!.kind).toBe("general.update");
  expect(diagnostics.recentRejections[1]!.kind).toBe("unparsed");
  expect(diagnostics.recentRejections[1]!.issues[0]).toEqual({
    path: "kind",
    code: "invalid_value",
  });
  expect(JSON.stringify(diagnostics)).not.toContain("PRIVATE");
});

it("keeps only the last five rejections and still counts a real write failure", async () => {
  const recorder = createTotalOperationsRecorder({
    record: () => Promise.reject(Error("disk unavailable")),
  });
  for (let index = 0; index < 7; index++)
    recorder.record(
      { source: "You", kind: "x", target: {} } as never,
      "done",
      null,
      1,
    );
  recorder.record(metadata, "done", null, 1);
  await new Promise<void>((resolve) => setImmediate(resolve));
  const diagnostics = recorder.diagnostics();
  expect(diagnostics.rejectedMetadata).toBe(7);
  expect(diagnostics.recentRejections).toHaveLength(5);
  expect(diagnostics.writeFailures).toBe(1);
});

it.each([
  ["ENOENT", "failed", "OPERATION_IO_FAILED"],
  ["EACCES", "failed", "OPERATION_IO_FAILED"],
  ["EPERM", "failed", "OPERATION_IO_FAILED"],
  ["ECONNREFUSED", "unknown", "unreachable"],
  ["ECONNRESET", "unknown", "transport_closed"],
  ["EPIPE", "unknown", "transport_closed"],
  ["ETIMEDOUT", "unknown", "timeout"],
] as const)("maps the errno %s to a known code", (errno, outcome, code) => {
  for (const value of [
    { code: errno },
    { error: { code: errno } },
    { error: errno },
    { ok: false, error: Object.assign(new Error("PRIVATE"), { code: errno }) },
  ])
    expect(operationResult(value), JSON.stringify(value)).toEqual({
      outcome,
      code,
    });
});

it("keeps an AbortError uncertain without reading its message", () => {
  const abort = Object.assign(new Error("PRIVATE"), { name: "AbortError" });
  expect(operationResult({ ok: false, error: abort })).toEqual({
    outcome: "unknown",
    code: "unconfirmed",
  });
});

it("maps Node's AbortError code the same way as its name", () => {
  const abort = Object.assign(new Error("PRIVATE"), {
    name: "AbortError",
    code: "ABORT_ERR",
  });
  for (const value of [
    { ok: false, error: abort },
    { error: { code: "ABORT_ERR" } },
  ])
    expect(operationResult(value)).toEqual({
      outcome: "unknown",
      code: "unconfirmed",
    });
});

it("keeps an invalid workspace label a write failure, not a metadata rejection", async () => {
  const labels = vi.fn();
  const recorder = createTotalOperationsRecorder({
    record: () => {},
    setWorkspaceLabels: labels,
  });
  recorder.setWorkspaceLabels([{ workspaceId: "", label: "a" }]);
  recorder.setWorkspaceLabels(
    Array.from({ length: 129 }, () => ({ workspaceId: "w", label: "a" })),
  );
  await new Promise<void>((resolve) => setImmediate(resolve));
  expect(recorder.diagnostics()).toMatchObject({
    writeFailures: 2,
    rejectedMetadata: 0,
    recentRejections: [],
  });
  expect(labels).not.toHaveBeenCalled();
});

it("clamps a long rejection path to the persisted schema bound", async () => {
  const long = "a".repeat(39);
  const issue = {
    code: "custom" as const,
    path: Array.from({ length: 20 }, () => long),
    message: "PRIVATE",
  };
  const recorder = createTotalOperationsRecorder({
    record: () => {
      throw new z.ZodError([issue]);
    },
  });
  recorder.record(metadata, "done", null, 1);
  await new Promise<void>((resolve) => setImmediate(resolve));
  const diagnostics = recorder.diagnostics();
  const path = diagnostics.recentRejections[0]!.issues[0]!.path;
  expect(path.length).toBeLessThanOrEqual(120);
  expect(path.endsWith("…")).toBe(true);
  // The store re-parses its persisted diagnostics with this schema.
  expect(() => OperationsDiagnosticsSchema.parse(diagnostics)).not.toThrow();
});

it("never leaves an errno or a model response status unmapped", () => {
  const unmapped = (value: unknown) => {
    const result = operationResult(value);
    return (
      result.code === "OPERATION_CODE_UNMAPPED" ||
      result.code === "provider_error"
    );
  };
  for (const errno of [
    "ENOENT",
    "EACCES",
    "ECONNREFUSED",
    "ECONNRESET",
    "EPIPE",
    "ETIMEDOUT",
    "ABORT_ERR",
  ])
    expect(unmapped({ error: { code: errno } }), errno).toBe(false);
  for (const status of ["incomplete", "in_progress", "queued"])
    expect(unmapped({ status }), status).toBe(false);
  expect(operationResult({ status: "incomplete" }).outcome).toBe("unknown");
  expect(operationResult({ status: "in_progress" }).outcome).toBe("pending");
  expect(operationResult({ status: "queued" }).outcome).toBe("pending");
  // A pending or uncertain status never turns a completed event into success.
  expect(
    operationResult({ outcome: "response.completed", status: "in_progress" })
      .outcome,
  ).toBe("pending");
  expect(
    operationResult({ outcome: "response.completed", status: "completed" })
      .outcome,
  ).toBe("done");
});

it("cannot complete a model turn after conflicting terminal frames or a lost stream", async () => {
  const record = vi.fn();
  const recorder = createTotalOperationsRecorder({ record });
  const frames = [
    { event: "response.failed", data: { error: "UNLISTED_FRAME_CODE" } },
    { event: "response.completed", data: {} },
  ];
  await recordedModelTurn(recorder, async () => ({ ok: true, events: frames }))(
    { body: {}, headers: {} },
  );
  const original = Error("opaque stream failure");
  const result = await recordedModelTurn(recorder, async () => ({
    ok: true,
    stream: (async function* () {
      yield frames[1]!;
      throw original;
    })(),
  }))({ body: {}, headers: {} });
  if (!result.ok || !("stream" in result)) throw Error("fixture");
  const consume = async () => {
    for await (const frame of result.stream) expect(frame).toBe(frames[1]);
  };
  await expect(consume()).rejects.toBe(original);
  expect(
    record.mock.calls.map(([, outcome, code]) => ({ outcome, code })),
  ).toEqual([
    { outcome: "unknown", code: "OPERATION_CODE_UNMAPPED" },
    { outcome: "unknown", code: "MODEL_TERMINAL_UNCONFIRMED" },
  ]);
  expect(recorder.diagnostics().unmappedCodes).toBe(1);
});

it("maps every declared TS contract/producer code and Go result kind exactly once", () => {
  expect(closedContractCoverage).toEqual([true, true, true, true, true]);
  const declared = declaredOperationOutcomes();
  const entries = Object.values(operationCodesByOutcome).flat();
  expect(new Set(entries).size).toBe(entries.length);
  const unmapped = [...declared].filter(
    ([code]) => mappedOperationOutcome(code) === undefined,
  );
  expect(
    unmapped.map(([code, sources]) => ({ code, sources: [...sources] })),
  ).toEqual([]);
  // A diagnostic's internal lookup state and native reason are not operation
  // outcome codes and must not become user-facing error classifications.
  for (const detail of [
    "found",
    "not_retained",
    "link_not_supported",
    ...nativeRefusalReasons,
  ]) {
    expect(declared.has(detail)).toBe(false);
    expect(mappedOperationOutcome(detail)).toBeUndefined();
  }
  // Ensure the inventory reaches each required owner, rather than testing the
  // mapping against a duplicate hand-maintained list of its own keys.
  expect(declared.get("PROCESS_PREPARATION_DEADLINE")).toContain(
    "modules/computer/app/services/process/launch.go",
  );
  expect(declared.get("PROCESS_CONTROL_LIFETIME_MISMATCH")).toContain(
    "modules/computer/app/services/process/control.go",
  );
  expect(declared.get("computer_connection_check_unknown")).toContain(
    "modules/computer/desktop/check/outcome.go",
  );
  expect(declared.get("computer_stop_pending")).toContain(
    "modules/computer/desktop/stop/outcome.go",
  );
  expect(declared.get("CHATGPT_CONVERSATION_UNCONFIRMED")).toContain(
    "src/pkg/product-settings/result.ts",
  );
  expect(declared.get("TASK_CANCEL_FAILED")).toContain(
    "src/modules/chat/contract/product-task.ts",
  );
  expect(declared.get("outcome_unknown")).toContain(
    "modules/computer/domain/mutation/state.go",
  );
  expect(declared.get("completed")).toContain(
    "modules/chat/domain/turn/turn.go",
  );
  expect(declared.get("UPDATE_HANDOFF_UNKNOWN")).toContain(
    "modules/release/domain/update/handoff.go",
  );
  expect(declared.get("chat_browser_send_reply_unknown")).toContain(
    "apps/desktop/browser/chat.ts",
  );
  expect(declared.get("refused")).toContain("apps/desktop/bridge/wire.ts");
});

it("never assigns a terminal class to codes that declare uncertain outcomes", () => {
  for (const code of declaredOperationOutcomes().keys()) {
    if (/unknown|unconfirmed|lost|indeterminate/iu.test(code))
      expect(mappedOperationOutcome(code), code).toBe("unknown");
  }
});

it("keeps self-test uncertainty and redaction metadata distinct", () => {
  for (const code of [
    "self_test_original_unconfirmed",
    "SELF_TEST_START_UNCONFIRMED",
    "FAROL_PROCESS_AUDIT_DRAIN_UNCONFIRMED",
  ])
    expect(operationResult({ status: "done", code })).toEqual({
      outcome: "unknown",
      code,
    });
  expect(operationResult({ phase: "settling" }).outcome).toBe("pending");
  expect(declaredOperationOutcomes().has("filtered-truncated")).toBe(false);
  expect(mappedOperationOutcome("filtered-truncated")).toBeUndefined();
});

it("uses the same mapping for string errors, object errors, Go kinds and nested receipts", () => {
  for (const [outcome, codes] of Object.entries(operationCodesByOutcome)) {
    for (const code of codes) {
      for (const value of [
        { error: code },
        { error: { code } },
        { error: { kind: code } },
        { kind: code },
        { outcome: code },
        { code },
        { evidence: { code } },
        { data: { phase: code } },
        { data: { failure: { code } } },
      ]) {
        const result = operationResult(value);
        expect(result.outcome, JSON.stringify(value)).toBe(
          outcome === "done" && "error" in value ? "unknown" : outcome,
        );
      }
    }
  }
});

it.each(["done", "refused", "failed", "pending", "unknown"])(
  "preserves unconfirmed evidence over a contradictory %s assertion",
  (status) => {
    for (const code of operationCodesByOutcome.unknown) {
      for (const value of [
        { ok: false, error: code, status },
        { ok: true, error: { kind: "refused", code }, status },
        { status, evidence: { state: code } },
        { status, data: { outcome: code } },
      ])
        expect(operationResult(value).outcome, code).toBe("unknown");
    }
    expect(
      operationResult({ status, connectorAttempt: { outcome: "unknown" } })
        .outcome,
    ).toBe("unknown");
    expect(
      operationResult({ status, connectorSetup: { state: "outcome_unknown" } })
        .outcome,
    ).toBe("unknown");
  },
);

it.each([
  { ok: false, error: "CHATGPT_CONVERSATION_UNCONFIRMED" },
  { ok: true, error: { code: "CHATGPT_CONVERSATION_UNCONFIRMED" } },
  { status: "refused", error: "CHATGPT_CONVERSATION_UNCONFIRMED" },
  { status: 500, error: "CHATGPT_CONVERSATION_UNCONFIRMED" },
])("preserves the exact configuration regression code %#", (value) => {
  expect(operationResult(value)).toEqual({
    outcome: "unknown",
    code: "CHATGPT_CONVERSATION_UNCONFIRMED",
  });
});

it("counts unlisted codes without retaining their content, through both recorder methods", async () => {
  const record = vi.fn();
  const finish = vi.fn();
  const recorder = createTotalOperationsRecorder({
    record,
    begin: () => finish,
  });
  for (const status of ["done", "refused", "failed"]) {
    const value = { status, ok: false, error: "PRIVATE_UNLISTED_ERROR" };
    const original = Promise.resolve(value);
    expect(observeOperation(recorder, metadata, () => original)).toBe(original);
    expect(await original).toBe(value);
  }
  recorder.record(metadata, "done", "PRIVATE_UNLISTED_ERROR", 0);
  recorder.begin(metadata)("refused", "CHATGPT_CONVERSATION_UNCONFIRMED", 0);
  expect(
    finish.mock.calls.slice(0, 3).map(([outcome, code]) => ({ outcome, code })),
  ).toEqual(
    Array.from({ length: 3 }, () => ({
      outcome: "unknown",
      code: "OPERATION_CODE_UNMAPPED",
    })),
  );
  expect(record).toHaveBeenCalledWith(metadata, "unknown", "provider_error", 0);
  expect(finish).toHaveBeenLastCalledWith(
    "unknown",
    "CHATGPT_CONVERSATION_UNCONFIRMED",
    0,
  );
  expect(recorder.diagnostics().unmappedCodes).toBe(4);
  expect(JSON.stringify([record.mock.calls, finish.mock.calls])).not.toContain(
    "PRIVATE_",
  );
});

it.each([
  { status: "future-state", ok: true },
  { status: "refused", error: { kind: "future-kind" } },
  { status: "failed", code: "FUTURE_FAILED" },
  { ok: true, reason: "FUTURE_DONE" },
  { status: "ok", data: { code: "FUTURE_REFUSED" } },
  { error: 17 },
  { ok: false },
])(
  "never guesses terminal success or refusal for unclassified input %#",
  (value) => {
    expect(operationResult(value).outcome).toBe("unknown");
  },
);

it.each([
  [{ status: "accepted" }, "pending"],
  [{ status: "refused", error: "SETUP_INCOMPLETE" }, "refused"],
  [{ status: 503 }, "failed"],
  [{ status: 403 }, "refused"],
  [{ ok: true, evidence: { state: "running" } }, "pending"],
  [{ ok: true }, "done"],
] as const)("keeps known settlement semantics %#", (value, outcome) => {
  expect(operationResult(value).outcome).toBe(outcome);
});

it.each([
  "CHATGPT_CONVERSATION_UNCONFIRMED",
  "TURN_OUTCOME_UNKNOWN",
  "PRIVATE_UNLISTED_ERROR",
])(
  "uses the shared mapping for failed model frames and handler reasons: %s",
  async (code) => {
    const record = vi.fn();
    const recorder = createTotalOperationsRecorder({ record });
    await recordedModelTurn(recorder, async () => ({
      ok: true,
      events: [{ event: "response.failed", data: { error: code } }],
    }))({ body: {}, headers: {} });
    await recordedModelTurn(recorder, async () => ({
      ok: false,
      reason: code,
    }))({ body: {}, headers: {} });
    expect(record.mock.calls.map(([, outcome]) => outcome)).toEqual([
      "unknown",
      "unknown",
    ]);
  },
);

it("does not infer successful shutdown from an unqualified child-close code", () => {
  expect(operationResult({ code: "backend_child_closed" })).toEqual({
    outcome: "unknown",
    code: "backend_child_closed",
  });
});

it.each(["unknown", "outcome_unknown", "pending"])(
  "retains %s even with the qualified backend exit code",
  (state) => {
    expect(
      operationResult({ code: "backend_requested_clean_exit", state }).outcome,
    ).toBe(state === "pending" ? "pending" : "unknown");
  },
);
it("recognizes the producer-qualified backend requested clean exit code", () => {
  expect(operationResult({ code: "backend_requested_clean_exit" })).toEqual({
    outcome: "done",
    code: "backend_requested_clean_exit",
  });
});

it("does not turn a nondispatch assessment into a successful operation", () => {
  for (const code of ["SAFE_TO_APPLY", "observing", "preparing"]) {
    expect(mappedOperationOutcome(code)).toBe("unknown");
    expect(operationResult({ outcome: code })).toMatchObject({
      outcome: "unknown",
    });
    expect(operationResult({ code })).toEqual({ outcome: "unknown", code });
  }
});

// The chat `turn.terminal` code is an open string on the wire. The runtime that
// builds it is TypeScript (src/modules/chat), not Go: these are the reasons its
// turn state machine, run-turn service and fixture provider produce themselves.
function chatTerminalReasons(): Set<string> {
  const read = (file: string) => fs.readFileSync(file, "utf8");
  const turn = read("src/modules/chat/domain/turn.ts");
  const run = read("src/modules/chat/app/service/run-turn.ts");
  const fixture = read("src/modules/chat/infra/client/scripted-provider.ts");
  const port = read("src/modules/chat/app/port/provider.ts");
  const reasons = new Set<string>();
  for (const [text, pattern] of [
    [turn, /terminalReason:\s*"([^"]+)"/gu],
    [turn, /\|\s*"(TURN_[A-Z_]+)"/gu],
    [turn, /markOutcomeUnknown\(\s*\w+,\s*"([^"]+)"/gu],
    [run, /(?:failTurn|markOutcomeUnknown)\(\s*\w+,\s*"([^"]+)"/gu],
    [fixture, /code:\s*"([A-Z_]+)"/gu],
    [port, /"(PROVIDER_RESULT_REJECTED)"/gu],
  ] as const)
    for (const match of text.matchAll(pattern)) reasons.add(match[1]!);
  return reasons;
}

it("maps every fixed chat terminal reason the runtime produces", () => {
  const reasons = chatTerminalReasons();
  // Guard the extraction itself so a source refactor cannot empty this check.
  for (const known of [
    "completed",
    "not_dispatched",
    "cancel_after_dispatch",
    "local_persistence_failed_before_dispatch",
    "provider_not_dispatched",
    "provider_outcome_unknown",
    "provider_stream_ended_without_terminal",
    "TURN_NO_DELTA",
    "PROVIDER_RESULT_REJECTED",
    "FIXTURE_PROVIDER_FAILURE",
  ])
    expect(reasons.has(known), known).toBe(true);
  for (const reason of reasons) {
    expect(mappedOperationOutcome(reason), reason).toBeDefined();
    expect(chatTerminalOperationCode(reason), reason).toBe(reason);
    expect(recordableOperationCode(reason), reason).toBe(reason);
  }
  expect(mappedOperationOutcome("provider_stream_ended_without_terminal")).toBe(
    "unknown",
  );
  expect(mappedOperationOutcome("provider_not_dispatched")).toBe("refused");
});

it("records an open or composite chat terminal code as one mapped code under the phase outcome", () => {
  const record = vi.fn();
  const recorder = createTotalOperationsRecorder({ record });
  for (const open of [
    "native-host:SOME_FUTURE_CODE",
    "contract:PRIVATE_DETAIL",
    "UPSTREAM_PROVIDER_CODE",
  ]) {
    const code = chatTerminalOperationCode(open);
    expect(code).toBe("CHAT_TERMINAL_CODE_UNRECOGNIZED");
    recorder.record(metadata, "failed", code, 0);
  }
  recorder.record(
    metadata,
    "unknown",
    chatTerminalOperationCode("native-host:SOME_FUTURE_CODE"),
    0,
  );
  expect(mappedOperationOutcome("CHAT_TERMINAL_CODE_UNRECOGNIZED")).toBe(
    "failed",
  );
  expect(recorder.diagnostics().unmappedCodes).toBe(0);
  expect(record.mock.calls.map(([, outcome, code]) => [outcome, code])).toEqual(
    [
      ...Array.from({ length: 3 }, () => [
        "failed",
        "CHAT_TERMINAL_CODE_UNRECOGNIZED",
      ]),
      ["unknown", "CHAT_TERMINAL_CODE_UNRECOGNIZED"],
    ],
  );
  expect(JSON.stringify(record.mock.calls)).not.toContain("PRIVATE_DETAIL");
  // The old raw recording counted each of these as an unmapped code.
  const raw = createTotalOperationsRecorder({ record: vi.fn() });
  raw.record(metadata, "failed", "native-host:SOME_FUTURE_CODE", 0);
  expect(raw.diagnostics().unmappedCodes).toBe(1);
});

it.each([
  "UPDATE_DOWNLOAD_EXTRACTION_UNCONFIRMED",
  "UPDATE_DOWNLOAD_STAGE_CHANGED",
  "UPDATE_DOWNLOAD_STAGE_DISPLACED",
  "UPDATE_READY_COMMIT_UNKNOWN",
  "UPDATE_STAGING_OUTCOME_UNKNOWN",
])(
  "classifies the interrupted-download recovery outcome %s as unknown, like the staging one",
  (code) => {
    expect(mappedOperationOutcome(code), code).toBe("unknown");
  },
);
it("keeps a recovered interrupted download a refusal-free known failure", () => {
  expect(mappedOperationOutcome("UPDATE_DOWNLOAD_INTERRUPTED")).toBe("refused");
});

it.each(["TASK_CANCEL_PAGE_CHANGED", "TASK_CANCEL_NOT_YET_BOUND"])(
  "reports the Cancel refusal %s as a refusal the contract declares",
  (code) => {
    expect(mappedOperationOutcome(code)).toBe("refused");
    expect(
      ProductTaskCommandResultSchema.safeParse({
        ok: false,
        error: code,
        state: { revision: 1, tasks: [] },
      }).success,
    ).toBe(true);
    expect(declaredOperationOutcomes().get(code)).toContain(
      "src/modules/chat/contract/product-task.ts",
    );
  },
);
