import { expect, it, vi } from "vitest";
import { z } from "zod";
import { OperationsDiagnosticsSchema } from "../../apps/desktop/renderer/operations-contract";
import {
  operationCodesByOutcome,
  mappedOperationOutcome,
  type OperationOutcomeCode,
} from "../../apps/desktop/renderer/operation-outcomes";
import { observeOperation } from "../../apps/desktop/operations/observe";
import { createTotalOperationsRecorder } from "../../apps/desktop/operations/recorder";
import { recordedModelTurn } from "../../apps/desktop/operations/turn";
import { declaredOperationOutcomes } from "./operations-outcome-inventory";
import { recordableOperationCode } from "../../apps/desktop/renderer/operations-vocabulary";
import type { ProductConfigurationResult } from "../../src/pkg/product-settings/contract";
import {
  ProductTaskCommandResultSchema,
  type ProductTaskCommandResult,
} from "../../src/modules/chat/contract/product-task";
import type { ReadonlyComputerCallResponse } from "../../src/modules/computer/contract/readonly-computer-contract";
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
] = [true, true, true, true];

const metadata = { source: "You", kind: "general.update", target: {} } as const;

it("gives original Computer Stop and C4 transition phases their certainty", () => {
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
  for (const [code, outcome] of phases)
    expect(mappedOperationOutcome(code), code).toBe(outcome);
});

it.each([
  ["WORKSPACE_TRANSITION_REFUSED", "refused"],
  ["WORKSPACE_TRANSITION_PENDING", "refused"],
  ["WORKSPACE_TRANSITION_OUTCOME_UNKNOWN", "unknown"],
  ["COMPUTER_STOP_PREREQUISITE_REFUSED", "refused"],
  ["COMPUTER_STOP_PREREQUISITE_PENDING", "refused"],
  ["COMPUTER_STOP_PREREQUISITE_CAPACITY", "refused"],
  ["COMPUTER_STOP_PREREQUISITE_UNKNOWN", "unknown"],
  // Nothing answers these three any more; rows an earlier version saved do.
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
  ])
    expect(mappedOperationOutcome(code), code).toBe("refused");
  expect(mappedOperationOutcome("UPDATE_NETWORK_FAILURE")).toBe("failed");
  expect(mappedOperationOutcome("UPDATE_FUTURE_ERROR")).toBeUndefined();
});

it("names the connection prompt apart from the Deep test", () => {
  expect(
    configurationOperation({
      kind: "chatgpt.run-deep-test",
      operationId: "44444444-4444-4444-8444-444444444444",
      taskId: "",
      test: "connection",
    }),
  ).toMatchObject({ source: "You", kind: "chatgpt.run-connection-test" });
});

it.each(["helper_lifetime_deadline_expired", "helper_lifetime_unknown"])(
  "preserves the original helper lifetime uncertainty code %s",
  (code) => {
    expect(recordableOperationCode(code)).toBe(code);
    expect(mappedOperationOutcome(code)).toBe("unknown");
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
])("holds preparation refusal %s as a refusal", (code) => {
  expect(mappedOperationOutcome(code)).toBe("refused");
});

it("hands over a preparation refusal without altering the original reply", async () => {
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
    { answered: { value: reply } },
    null,
  ]);
});

it("hands over a rejection as one, whatever code it carries", async () => {
  const record = vi.fn();
  const error = { kind: "completed", code: "PHYSICAL_SEND_ACKNOWLEDGED" };
  const original = Promise.reject(error);
  expect(observeOperation({ record }, metadata, () => original)).toBe(original);
  await expect(original).rejects.toBe(error);
  expect(record.mock.calls[0]![1]).toEqual({
    answered: { value: error, rejected: true },
  });
});

it("counts a lost unknown observation", async () => {
  const recorder = createTotalOperationsRecorder({
    record: () => Promise.reject(Error("disk unavailable")),
  });
  recorder.record(metadata, "unknown", "UNLISTED_RESULT_CODE", 0);
  await new Promise<void>((resolve) => setImmediate(resolve));
  expect(recorder.diagnostics()).toEqual({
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

it("says when a model turn had conflicting terminal frames or lost its stream", async () => {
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
  expect(record.mock.calls.map(([, said]) => said)).toEqual([
    {
      stream: {
        first: { outcome: "response.failed", error: "?" },
        repeated: true,
        broken: false,
      },
    },
    {
      stream: {
        first: { outcome: "response.completed" },
        repeated: false,
        broken: true,
      },
    },
  ]);
});

it("maps every declared TS contract/producer code and Go result kind exactly once", () => {
  expect(closedContractCoverage).toEqual([true, true, true, true]);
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
    "apps/engine/modules/computer/app/services/process/launch.go",
  );
  expect(declared.get("PROCESS_CONTROL_LIFETIME_MISMATCH")).toContain(
    "apps/engine/modules/computer/app/services/process/control.go",
  );
  expect(declared.get("computer_connection_check_unknown")).toContain(
    "apps/engine/modules/computer/desktop/check/outcome.go",
  );
  expect(declared.get("CHATGPT_CONVERSATION_UNCONFIRMED")).toContain(
    "src/pkg/product-settings/result.ts",
  );
  expect(declared.get("TASK_CANCEL_FAILED")).toContain(
    "src/modules/chat/contract/product-task.ts",
  );
  expect(declared.get("outcome_unknown")).toContain(
    "apps/engine/modules/computer/domain/mutation/state.go",
  );
  expect(declared.get("completed")).toContain(
    "apps/engine/modules/chat/domain/turn/turn.go",
  );
  expect(declared.get("UPDATE_HANDOFF_UNKNOWN")).toContain(
    "apps/engine/modules/release/domain/update/handoff.go",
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
    expect(mappedOperationOutcome(code), code).toBe("unknown");
  expect(declaredOperationOutcomes().has("filtered-truncated")).toBe(false);
  expect(mappedOperationOutcome("filtered-truncated")).toBeUndefined();
});

it("hands no content of an unlisted code to either recorder method", async () => {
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
  expect(finish.mock.calls[0]![0]).toEqual({
    answered: { value: { error: "?", status: "done", ok: false } },
  });
  expect(record).toHaveBeenCalledWith(metadata, "done", "?", 0);
  expect(finish).toHaveBeenLastCalledWith(
    "refused",
    "CHATGPT_CONVERSATION_UNCONFIRMED",
    0,
  );
  expect(JSON.stringify([record.mock.calls, finish.mock.calls])).not.toContain(
    "PRIVATE_",
  );
});

it("does not turn a nondispatch assessment into a successful operation", () => {
  for (const code of ["SAFE_TO_APPLY", "observing", "preparing"])
    expect(mappedOperationOutcome(code), code).toBe("unknown");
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
