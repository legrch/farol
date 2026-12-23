import {
  classifyConfigurationResponse,
  configurationEffectOutcome,
} from "../../src/ui/outcome";
import { ConnectorProcessBridge } from "../../apps/desktop/bridge/process";
import type {
  ComputerConnectorOpened,
  ComputerConnectorProcessResult,
  Outcome,
} from "../../apps/desktop/bridge/wire";
import fs from "node:fs";
import { createHash } from "node:crypto";
import {
  ProductSettingsSchema,
  ProductConfigurationCommandSchema,
  ProductConfigurationEvidenceSchema,
  type ProductConfigurationSnapshot,
} from "../../src/pkg/product-settings/contract";
import type { ComputerReadRequest } from "../../apps/desktop/bridge/wire";
import {
  unknownWorkspace,
  type OperationWorkspaceLabels,
} from "../../apps/desktop/operations/target";
import os from "node:os";
import path from "node:path";
import { afterEach, expect, it, vi } from "vitest";
import {
  operationKinds,
  recordableOperationCodes,
} from "../../apps/desktop/renderer/operations-vocabulary";
import { mappedOperationOutcome } from "../../apps/desktop/renderer/operation-outcomes";
import { createTotalOperationsRecorder } from "../../apps/desktop/operations/recorder";
import {
  OperationEntrySchema,
  type OperationMetadata,
} from "../../apps/desktop/renderer/operations-contract";
import {
  createSupportExport,
  writeSupportExport,
} from "../../src/apps/desktop/support-export";
import { OperationsStore } from "../../apps/desktop/operations/store";
import { queuedEntry } from "../../apps/desktop/operations/queue";
import {
  BridgeError,
  RequestNotSentError,
} from "../../apps/desktop/bridge/errors";
import {
  answered,
  fakeOperationsLog,
  type FakeLog,
} from "../support/operations-log";
import {
  operationResult,
  observeOperation,
} from "../../apps/desktop/operations/observe";
import {
  configurationOperation,
  configurationResultTarget,
} from "../../apps/desktop/operations/configuration";
import {
  recordedModelTurn,
  recordedCompaction,
} from "../../apps/desktop/operations/model-turn";
import type { ProductConfigurationCommand } from "../../src/pkg/product-settings/contract";
import { routeBModelTurnHandler } from "../../src/apps/desktop/farol-model-endpoint";
import { recordedUpdaterPorts } from "../../apps/desktop/operations/updater";
import type { FarolModelSseEvent } from "../../src/apps/desktop/farol-model-endpoint";
const identity = (id: string) =>
  createHash("sha256").update(id, "utf8").digest("hex");
const roots: string[] = [];
const stores: OperationsStore[] = [];
afterEach(async () => {
  await Promise.all(stores.splice(0).map((store) => store.shutdown(5000)));
  roots
    .splice(0)
    .forEach((root) => fs.rmSync(root, { recursive: true, force: true }));
});
function setup(
  queueLimit?: number,
  queueByteLimit?: number,
  log = fakeOperationsLog(),
) {
  let now = 1792670400000;
  const store = new OperationsStore(
    () => log.link,
    () => now,
    queueLimit,
    queueByteLimit,
    5,
  );
  stores.push(store);
  return { log, now: (n: number) => (now += n), store };
}
/** A log whose first answer of one method waits until released. */
function held(method: string, queueLimit = 4, queueByteLimit?: number) {
  const entered = deferred(),
    release = deferred();
  const f = setup(queueLimit, queueByteLimit);
  f.log.intercept = (called) => {
    if (called !== method) return undefined;
    f.log.intercept = undefined;
    entered.resolve();
    const body = f.log.calls.at(-1)!.body;
    return release.promise.then(() => f.log.take(method, body));
  };
  return { ...f, entered, release };
}
it("retains a correlated safe diagnostic on the original read lifecycle", async () => {
  const { store } = setup();
  const metadata: OperationMetadata = {
    source: "ChatGPT",
    kind: "computer_workspace_read",
    target: {},
    requestId: "07f13182-1414-4e08-b579-f468c6fa2e64",
  };
  const finish = store.begin(metadata);
  metadata.readDiagnostic = { stage: "policy", reason: "policy_denied" };
  metadata.diagnosticBinding = "a".repeat(64);
  finish("refused", "WORKSPACE_PATH_REFUSED", 1);
  expect(await store.flush(5000)).toBe(true);
  const snapshot = await store.snapshot(5000);
  expect(snapshot.entries).toHaveLength(1);
  expect(snapshot.entries[0]).toMatchObject({
    requestId: metadata.requestId,
    outcome: "refused",
    code: "WORKSPACE_PATH_REFUSED",
    readDiagnostic: { stage: "policy", reason: "policy_denied" },
  });
});
it("asks the log to look up a diagnostic only once its own records are stored", async () => {
  const { store, log } = setup();
  const requestId = "07f13182-1414-4e08-b579-f468c6fa2e64";
  const read = {
    workspaceId: "workspace",
    relativePath: "note.md",
  } as ComputerReadRequest;
  let answer: unknown = {
    status: "found",
    stage: "target",
    reason: "link_not_supported",
  };
  log.intercept = (method) =>
    method === "operation.log.lookup"
      ? Promise.resolve(answered(answer))
      : undefined;
  store.record(metadata, "done", null, 1);
  expect(await store.lookupReadDiagnostic(requestId, read)).toEqual({
    status: "found",
    requestId,
    diagnostic: { stage: "target", reason: "link_not_supported" },
  });
  expect(log.calls.map(({ method }) => method)).toEqual([
    "operation.log.append",
    "operation.log.flush",
    "operation.log.lookup",
  ]);
  expect(log.calls.at(-1)!.body).toMatchObject({
    requestId,
    read,
    diagnostics: { writeFailures: 0 },
  });
  for (const status of ["unavailable", "incomplete", "not_retained"]) {
    answer = { status };
    expect(await store.lookupReadDiagnostic(requestId, read)).toEqual({
      status,
    });
  }
  answer = { status: "found", stage: "target", reason: "/private/path" };
  expect(await store.lookupReadDiagnostic(requestId, read)).toEqual({
    status: "unavailable",
  });
  // What this process could not store proves nothing about the log.
  log.intercept = (method) =>
    method === "operation.log.flush"
      ? Promise.reject(new BridgeError("unknown", "response_timeout"))
      : undefined;
  expect(await store.lookupReadDiagnostic(requestId, read)).toEqual({
    status: "incomplete",
  });
  log.intercept = undefined;
  await store.shutdown(5000);
  expect(await store.lookupReadDiagnostic(requestId, read)).toEqual({
    status: "unavailable",
  });
});
it("keeps the class and code of a lookup the core would not serve", async () => {
  const { store, log } = setup();
  for (const [status, code] of [
    ["refused", "COMPUTER_SUMMARY_PHASE_ACTIVE"],
    ["unknown", "COMPUTER_MCP_STOPPING"],
  ] as const) {
    log.intercept = (method) =>
      method === "operation.log.lookup"
        ? Promise.resolve({ status, code } as unknown as Outcome)
        : undefined;
    await expect(
      store.lookupReadDiagnostic("request", read),
    ).rejects.toMatchObject({ state: status, code });
  }
});

it("persists unmapped-code counts across restart and exposes only safe unknown records", async () => {
  const { store, log } = setup();
  const metadata = {
    source: "You",
    kind: "general.update",
    target: {},
  } as const;
  await observeOperation(store, metadata, async () => ({
    ok: false,
    error: "PRIVATE_FUTURE_CODE",
  }));
  store.record(metadata, "done", "PRIVATE_FUTURE_CODE", 1);
  expect(await store.shutdown(5000)).toBe(true);
  const restarted = setup(undefined, undefined, log).store;
  const snapshot = await restarted.snapshot(5000);
  expect(snapshot.unmappedCodes).toBe(2);
  expect(snapshot.entries).toMatchObject([
    { outcome: "unknown", code: "OPERATION_CODE_UNMAPPED" },
    { outcome: "unknown", code: "provider_error" },
  ]);
  expect(supportWith(snapshot)).toMatchObject({
    operations: { unmappedCodes: 2 },
  });
  expect(JSON.stringify(snapshot)).not.toContain("PRIVATE_");
});
const table = [
  ["chatgpt.open-sign-in", "Setup"],
  ["chatgpt.observe-sign-in", "Setup"],
  ["chatgpt.verify", "Setup"],
  ["setup.progress", "Setup"],
  ["computer.verify-workspace", "Setup"],
  ["computer.check-folder", "Setup"],
  ["connector.save-and-connect", "Setup"],
  ["connector.check-health", "Setup"],
  ["connector.verify-app", "Setup"],
  ["connector.start", "Setup"],
  ["connector.stop", "Setup"],
  ["connector.repair", "Setup"],
  ["connector.discover-client", "Setup"],
  ["connector.select-discovered-client", "Setup"],
  ["computer.add-workspace", "You"],
  ["computer.remove-workspace", "You"],
  ["computer.update-access", "You"],
  ["computer.list-workspace", "You"],
  ["computer.search-workspace", "You"],
  ["computer.apply-workspace-edit", "You"],
  ["computer.run-git-status", "You"],
  ["support.export", "You"],
  ["host.run-route-b-check", "Codex"],
  ["model.apply", "Codex"],
  ["chatgpt.submit-readonly-task", "You"],
] as const;
it.each(table)(
  "records %s once with the correct source and immutable outcome",
  async (kind, source) => {
    const { store } = setup();
    // Use-case boundary fixture, not native execution or provider evidence.
    const metadata = configurationOperation({
      kind,
    } as ProductConfigurationCommand);
    const action = vi.fn(async () => ({
      ok: false,
      error: { code: "OPERATION_REFUSED" },
    }));
    await observeOperation(store, metadata, action);
    expect(action).toHaveBeenCalledOnce();
    await store.flush(5000);
    expect((await store.snapshot(5000)).entries).toMatchObject([
      { kind, source, outcome: "refused", code: "OPERATION_REFUSED" },
    ]);
  },
);
it("observes refused setup completion without replacing its result or promise", async () => {
  const { store } = setup();
  const result = { ok: false, error: "SETUP_INCOMPLETE" };
  const original = Promise.resolve(result);
  const action = vi.fn(() => original);
  expect(
    observeOperation(
      store,
      configurationOperation({
        kind: "setup.progress",
        currentStep: "connect",
        dismissed: true,
      }),
      action,
    ),
  ).toBe(original);
  expect(await original).toBe(result);
  expect(action).toHaveBeenCalledOnce();
  await store.flush(5000);
  expect((await store.snapshot(5000)).entries).toMatchObject([
    {
      source: "Setup",
      kind: "setup.progress",
      outcome: "refused",
      code: "SETUP_INCOMPLETE",
    },
  ]);
});
it.each([
  [{ status: "ok" }, "done"],
  [{ ok: false, error: { code: "WORKSPACE_READ_FAILED" } }, "failed"],
  [{ status: "refused", code: "NO_ACCESS" }, "unknown"],
  [{ status: "unknown" }, "unknown"],
  [{ status: "ok", data: { phase: "running" } }, "pending"],
  [{ status: "submitted" }, "pending"],
  [{ ok: false, error: { code: "ACTION_OUTCOME_UNKNOWN" } }, "unknown"],
] as const)("preserves classified outcome %#", (value, outcome) =>
  expect(operationResult(value).outcome).toBe(outcome),
);
it("persists requested process identity separately from a distinct cancel subject", async () => {
  const { store, log } = setup();
  const ref = {
    owner: "computer.process" as const,
    operationId: "start-id",
    buildId: "build",
    runtimeId: "runtime",
    binding: "requested" as const,
  };
  const start = store.beginExecution(
    {
      source: "ChatGPT",
      kind: "computer_shell_start",
      target: { command: "secret command" },
    },
    { operationRef: ref, subjectRef: null },
  );
  start("unknown", "UNCONFIRMED", 23);
  const cancel = store.beginExecution(
    { source: "ChatGPT", kind: "computer_shell_cancel", target: {} },
    { operationRef: { ...ref, operationId: "cancel-id" }, subjectRef: ref },
  );
  cancel("done", null, 10);
  await store.flush(5000);
  const snapshot = await store.snapshot(5000);
  expect(snapshot.entries).toHaveLength(2);
  expect(snapshot.entries).toEqual(
    expect.arrayContaining([
      expect.objectContaining({
        schema: "farol.operation/2",
        outcome: "unknown",
        operationRef: ref,
        subjectRef: null,
      }),
      expect.objectContaining({
        schema: "farol.operation/2",
        outcome: "done",
        operationRef: { ...ref, operationId: "cancel-id" },
        subjectRef: ref,
      }),
    ]),
  );
  expect(JSON.stringify(log.sent())).not.toContain("secret command");
});
it("marks the start binding accepted only after a confirmed start response", async () => {
  const { store } = setup();
  const ref = {
    owner: "computer.process" as const,
    operationId: "start-id",
    buildId: "build",
    runtimeId: "runtime",
    binding: "requested" as const,
  };
  const finish = store.beginExecution(
    { source: "ChatGPT", kind: "computer_shell_start", target: {} },
    { operationRef: ref, subjectRef: null },
  );
  await store.flush(5000);
  expect((await store.snapshot(5000)).entries).toEqual([
    expect.objectContaining({ outcome: "pending", operationRef: ref }),
  ]);
  finish("done", null, 5);
  await store.flush(5000);
  expect((await store.snapshot(5000)).entries).toEqual([
    expect.objectContaining({
      outcome: "done",
      operationRef: { ...ref, binding: "accepted" },
    }),
  ]);
});
it("never overwrites unknown/pending observations and preserves the original exception", async () => {
  const { store } = setup();
  const error = Error("PRIVATE-CANARY");
  await expect(
    observeOperation(
      store,
      { source: "You", kind: "computer_shell_start", target: {} },
      async () => {
        throw error;
      },
    ),
  ).rejects.toBe(error);
  store.record(
    { source: "You", kind: "computer_shell_read", target: {} },
    "pending",
    null,
    5,
  );
  store.record(
    { source: "You", kind: "computer_shell_read", target: {} },
    "done",
    null,
    8,
  );
  await store.flush(5000);
  expect(
    (await store.snapshot(5000)).entries.map((e) => e.outcome).sort(),
  ).toEqual(["done", "pending", "unknown"]);
  await store.flush(5000);
  expect(JSON.stringify(await store.snapshot(5000))).not.toContain(
    "PRIVATE-CANARY",
  );
});
it("uses names-only workspace labels and excludes paths, arguments and payloads", async () => {
  const { store } = setup();
  store.setWorkspaceLabels([{ workspaceId: "w", label: "Docs" }]);
  store.record(
    {
      source: "ChatGPT",
      kind: "computer_workspace_read",
      target: { workspace: "w", relativePath: "README.md" },
    },
    "done",
    null,
    1,
  );
  await store.flush(5000);
  expect((await store.snapshot(5000)).entries[0]?.target).toEqual({
    workspace: "Docs",
    workspaceIdentity: identity("w"),
    relativePath: "README.md",
  });
  expect(Object.keys((await store.snapshot(5000)).entries[0]!).sort()).toEqual([
    "at",
    "code",
    "durationMs",
    "id",
    "kind",
    "outcome",
    "source",
    "target",
  ]);
});
it("retains an unknown start's handle across restart without accepting content", async () => {
  const { store, log } = setup();
  const target = { handle: "unrecognized", start: "unknown" } as const;
  store.record(
    { source: "ChatGPT", kind: "computer_shell_read", target },
    "refused",
    "OPERATION_REFUSED",
    1,
  );
  store.record(
    {
      source: "ChatGPT",
      kind: "computer_shell_read",
      target: { ...target, content: "PRIVATE-CANARY" },
    } as Parameters<OperationsStore["record"]>[0],
    "done",
    null,
    1,
  );
  await store.flush(5000);
  const restarted = setup(undefined, undefined, log).store;
  const snapshot = await restarted.snapshot(5000);
  expect(snapshot.entries).toHaveLength(1);
  expect(snapshot.entries[0]?.target).toEqual(target);
  expect(JSON.stringify(snapshot)).not.toContain("PRIVATE-CANARY");
});
it.each([
  "response.completed",
  "response.failed",
  "response.incomplete",
  "no-terminal",
])("records Responses %s once after stream consumption", async (event) => {
  const { store } = setup();
  const frames: FarolModelSseEvent[] = [
    { event, data: { text: "PRIVATE-CANARY" } },
  ];
  const handler = recordedModelTurn(store, async () => ({
    ok: true,
    stream: (async function* () {
      yield* frames;
    })(),
  }));
  const result = await handler({ body: "PRIVATE-PROMPT", headers: {} });
  if (!result.ok || !("stream" in result)) throw Error("connection.start");
  for await (const _frame of result.stream) {
    /* Consume the original stream once. */
  }
  await store.flush(5000);
  expect((await store.snapshot(5000)).entries).toMatchObject([
    {
      source: "Codex",
      kind: "model.responses.turn",
      outcome:
        event === "response.completed"
          ? "done"
          : event === "response.failed"
            ? "failed"
            : "unknown",
    },
  ]);
  await store.flush(5000);
  expect(JSON.stringify(await store.snapshot(5000))).not.toMatch(/PRIVATE/);
});

it("retains an unmatched start across process replacement and appends its observation without editing it", async () => {
  const { store, log } = setup();
  const finish = store.begin({
    source: "You",
    kind: "computer_workspace_write",
    target: { relativePath: "x" },
  });
  await store.flush(5000);
  const reader = setup(undefined, undefined, log).store;
  const before = await reader.snapshot();
  expect(before.entries).toMatchObject([
    { outcome: "pending", lifecycle: { phase: "started" } },
  ]);
  const original = JSON.stringify(log.entries[0]);
  finish("unknown", "WRITE_UNCONFIRMED", 20);
  await store.flush(5000);
  // The observation is appended; the start stays as it was recorded.
  expect(log.entries).toHaveLength(2);
  expect(JSON.stringify(log.entries[0])).toBe(original);
  expect((await store.snapshot(5000)).entries).toMatchObject([
    { outcome: "unknown", lifecycle: { phase: "observed" } },
  ]);
  finish("done", null, 30);
  expect((await store.snapshot(5000)).entries[0]?.outcome).toBe("unknown");
});

it.each([
  "check",
  "download",
  "apply",
  "apply-on-quit",
  "recover",
  "rollback",
  "recovery-check",
])("records updater %s at its actual port once", async (kind) => {
  const { recordedUpdaterPorts } =
    await import("../../apps/desktop/operations/updater");
  const { store } = setup();
  const effect = vi.fn(async () => ({
    ok: false,
    code: "UPDATE_RECOVERY_REQUIRED",
  }));
  const ports = recordedUpdaterPorts(store, {
    discover: effect,
    download: effect,
    restart: effect,
    applyOnQuit: effect,
    restore: effect,
    recover: effect,
  } as unknown as import("../../src/modules/release/app/installed").InstalledUpdaterPorts);
  const update = {} as Parameters<typeof ports.restart>[0];
  if (kind === "check") await ports.discover();
  else if (kind === "download") await ports.download();
  else if (kind === "apply") await ports.restart(update);
  else if (kind === "apply-on-quit")
    await ports.applyOnQuit!(
      update,
      {} as Parameters<NonNullable<typeof ports.applyOnQuit>>[1],
    );
  else if (kind === "recovery-check") await ports.recover();
  else await ports.restore(kind as "recover" | "rollback");
  expect(effect).toHaveBeenCalledOnce();
  await store.flush(5000);
  expect((await store.snapshot(5000)).entries).toMatchObject([
    {
      source: "Updater",
      kind: `update.${kind}`,
      outcome: "refused",
      code: "UPDATE_RECOVERY_REQUIRED",
    },
  ]);
});

it("keeps an explicit refusal classification even when its code ends in FAILED", () => {
  expect(
    operationResult({ status: "refused", code: "OPERATION_FAILED" }),
  ).toEqual({ outcome: "refused", code: "OPERATION_FAILED" });
});
it.each([
  "TURN_OUTCOME_UNKNOWN",
  "FAROL_MODEL_ROUTE_UNREACHABLE",
  "server_error",
])(
  "retains the terminal metadata code %s without mistaking unknown for failed",
  async (code) => {
    const { store } = setup();
    const handler = recordedModelTurn(store, async () => ({
      ok: true,
      events: [
        {
          event: "response.failed",
          data: { response: { error: { code, message: "PRIVATE-CANARY" } } },
        },
      ],
    }));
    await handler({ body: "PRIVATE-PROMPT", headers: {} });
    await store.flush(5000);
    expect((await store.snapshot(5000)).entries).toMatchObject([
      { code, outcome: code === "server_error" ? "failed" : "unknown" },
    ]);
    await store.flush(5000);
    expect(JSON.stringify(await store.snapshot(5000))).not.toMatch(/PRIVATE/);
  },
);

it("extracts target-only metadata from a sealed workspace receipt", () => {
  const result = {
    ok: true,
    snapshot: {
      status: "ready",
      settings: {
        computer: { workspaces: [{ workspaceId: "w", label: "Docs" }] },
      },
    },
    evidence: {
      kind: "computer.workspace-mutation",
      workspaceId: "w",
      relativePath: "README.md",
      text: "PRIVATE-CANARY",
      stdout: "PRIVATE-CANARY",
    },
  } as unknown as import("../../src/pkg/product-settings/contract").ProductConfigurationResult;
  expect(configurationResultTarget(result)).toEqual({
    workspace: "w",
    relativePath: "README.md",
  });
  expect(
    configurationOperation({ kind: "computer.run-git-head", workspaceId: "w" })
      .target,
  ).toEqual({ workspace: "w", command: "git", relativePath: "." });
});

const metadata = {
  source: "You",
  kind: "connection.health",
  target: {},
} as const;
function exportPath() {
  const directory = fs.mkdtempSync(path.join(os.tmpdir(), "farol-operations-"));
  roots.push(directory);
  return path.join(directory, "support.json");
}
function deferred() {
  let resolve!: () => void;
  const promise = new Promise<void>((done) => {
    resolve = done;
  });
  return { promise, resolve };
}
function queuedLine(
  outcome: "done" | "unknown" | "pending",
  durationMs = 1,
  target: OperationMetadata["target"] = {},
) {
  return Buffer.from(
    JSON.stringify({
      entry: OperationEntrySchema.parse({
        ...metadata,
        target,
        id: "11111111-1111-4111-8111-111111111111",
        at: 1792670400000,
        outcome,
        code: null,
        durationMs,
      }),
    }) + "\n",
  );
}

it("preserves pending records when a larger completion cannot fit", async () => {
  const lifecycle = "11111111-1111-4111-8111-111111111111";
  const entry = (id: string, phase: "started" | "observed") =>
    OperationEntrySchema.parse({
      ...metadata,
      id,
      at: 1792670400000,
      outcome: phase === "started" ? "pending" : "done",
      code: phase === "started" ? null : "PHYSICAL_TERMINAL_CONFIRMED",
      durationMs: 0,
      lifecycle: { id: lifecycle, phase },
    });
  const first = entry("22222222-2222-4222-8222-222222222222", "started");
  const second = {
    ...first,
    id: "33333333-3333-4333-8333-333333333333",
    lifecycle: {
      id: "44444444-4444-4444-8444-444444444444",
      phase: "started" as const,
    },
  };
  const completion = entry("55555555-5555-4555-8555-555555555555", "observed");
  const bytes = (value: unknown) =>
    Buffer.byteLength(JSON.stringify({ entry: value }) + "\n");
  const { store } = setup(8, bytes(first) + bytes(second));
  const { enqueue } = store as unknown as {
    enqueue: (value: ReturnType<typeof queuedEntry>) => void;
  };
  for (const value of [first, second, completion])
    enqueue.call(store, queuedEntry(value));
  expect(await store.flush(5000)).toBe(true);
  const snapshot = await store.snapshot(5000);
  expect(snapshot.entries.map((value) => value.id)).toEqual([
    first.id,
    second.id,
  ]);
  expect(snapshot.droppedEntries).toBe(1);
});
it("bounds queued and in-flight bytes under slow writer pressure while preserving uncertain rows", async () => {
  const budget =
    queuedLine("done").length +
    queuedLine("unknown").length +
    queuedLine("pending").length +
    2 * queuedLine("done", 10).length;
  const { store, entered, release } = held("operation.log.append", 128, budget);
  store.record(metadata, "done", null, 1);
  await entered.promise;
  try {
    store.record(metadata, "unknown", null, 1);
    store.record(metadata, "pending", null, 1);
    for (let duration = 10; duration < 20; duration++)
      store.record(metadata, "done", null, duration);
    expect(await store.flush(10)).toBe(false);
  } finally {
    release.resolve();
  }
  expect(await store.flush(5000)).toBe(true);
  expect(await store.snapshot(5000)).toMatchObject({
    entries: [
      { outcome: "done", durationMs: 1 },
      { outcome: "unknown" },
      { outcome: "pending" },
      { outcome: "done", durationMs: 18 },
      { outcome: "done", durationMs: 19 },
    ],
    droppedEntries: 8,
    unrecordedUncertainEntries: 0,
  });
});

it("reserves the whole batch in flight until it is answered", async () => {
  const { store, entered, release } = held(
    "operation.log.append",
    128,
    2 * queuedLine("done").length,
  );
  store.record(metadata, "done", null, 1);
  store.record(metadata, "done", null, 1);
  await entered.promise;
  try {
    // Even settled rows in the batch in flight cannot be evicted or replayed.
    store.record(metadata, "done", null, 1);
    store.record(metadata, "unknown", null, 1);
    store.record(metadata, "pending", null, 1);
    expect(await store.flush(10)).toBe(false);
  } finally {
    release.resolve();
  }
  expect(await store.flush(5000)).toBe(true);
  expect(await store.snapshot(5000)).toMatchObject({
    entries: [{ outcome: "done" }, { outcome: "done" }],
    droppedEntries: 3,
    unrecordedUncertainEntries: 2,
  });
  // Rejected rows reserve nothing; the answered batch releases its full budget.
  store.record(metadata, "done", null, 1);
  store.record(metadata, "done", null, 1);
  expect(await store.flush(5000)).toBe(true);
  const after = await store.snapshot(5000);
  expect(after.entries).toHaveLength(4);
  expect(after.droppedEntries).toBe(3);
});
it("counts the rows in flight against the row limit until they are answered", async () => {
  const { store, entered, release } = held("operation.log.append", 4);
  store.record(metadata, "done", null, 1);
  store.record(metadata, "done", null, 2);
  await entered.promise;
  try {
    // Two are in flight and cannot be evicted: two more places are left.
    for (let duration = 3; duration < 6; duration++)
      store.record(metadata, "unknown", null, duration);
  } finally {
    release.resolve();
  }
  expect(await store.flush(5000)).toBe(true);
  expect(await store.snapshot(5000)).toMatchObject({
    entries: [1, 2, 3, 4].map((durationMs) => ({ durationMs })),
    droppedEntries: 1,
  });
});
it("gives back the rows of a batch that was not sent once", async () => {
  const entered = deferred(),
    release = deferred();
  const { store, log } = setup(4);
  log.intercept = () => {
    log.intercept = undefined;
    entered.resolve();
    return release.promise.then(() => {
      throw new RequestNotSentError("backpressure");
    });
  };
  store.record(metadata, "pending", null, 1);
  store.record(metadata, "pending", null, 2);
  await entered.promise;
  release.resolve();
  await new Promise((resolve) => setImmediate(resolve));
  for (let duration = 3; duration < 6; duration++)
    store.record(metadata, "pending", null, duration);
  expect(await store.flush(5000)).toBe(true);
  expect(await store.snapshot(5000)).toMatchObject({
    entries: [1, 2, 3, 4].map((durationMs) => ({ durationMs })),
    droppedEntries: 1,
  });
});
/** A store with no core until one is given, and a way to rename and record. */
function coreless(workspaceId = "reused") {
  const log = fakeOperationsLog();
  let core = false;
  const store = new OperationsStore(() => (core ? log.link : undefined));
  stores.push(store);
  return {
    log,
    store,
    rename: (label: string) =>
      store.setWorkspaceLabels([{ workspaceId, label }]),
    record: (durationMs: number) =>
      store.record(
        { ...metadata, target: { workspace: workspaceId } },
        "done",
        null,
        durationMs,
      ),
    told: async () => {
      core = true;
      expect(await store.flush(5000)).toBe(true);
      // The stored names: a read shows each identity its current one.
      const stored = log.entries.map(({ target }) => target.workspace);
      return { stored, ...(await store.snapshot(5000)) };
    },
  };
}
it("never names an entry after a change it did not follow", async () => {
  const { rename, record, told, log } = coreless();
  for (let n = 0; n < 70; n++) {
    rename(`name ${n}`);
    record(n);
  }
  const snapshot = await told();
  expect(snapshot.stored).toHaveLength(70);
  snapshot.stored.forEach((name, n) =>
    expect([`name ${n}`, "[unknown workspace]"]).toContain(name),
  );
  // Sixty-four names are kept: six entries lost theirs, and say so.
  const unresolved = snapshot.stored.filter(
    (name) => name === "[unknown workspace]",
  );
  expect(unresolved).toHaveLength(6);
  expect(snapshot.rejectedMetadata).toBe(6);
  expect(
    log.calls.filter(({ method }) => method === "operation.log.labels"),
  ).toHaveLength(64);
});
it("never grows a row whose name it gives up", async () => {
  // As short as an identifier gets: what replaces it may not be longer.
  const { rename, record, told, log } = coreless("w");
  for (let n = 0; n < 70; n++) {
    rename(`name ${n}`);
    record(n);
  }
  const snapshot = await told();
  const sent = log.sent().map(({ workspaceId }) => workspaceId as string);
  expect(sent.filter((id) => id !== "w")).toEqual(Array<string>(6).fill(""));
  expect(
    snapshot.stored.filter((name) => name === "[unknown workspace]"),
  ).toHaveLength(6);
});
it("drops a name change no kept entry depends on before any other", async () => {
  const { rename, record, told } = coreless();
  for (let n = 0; n < 3; n++) {
    rename(`name ${n}`);
    record(n);
  }
  // Names that nothing was recorded between are one change, and equal
  // neighbours merge.
  for (let n = 3; n < 80; n++) {
    rename(`name ${n}`);
    rename("same");
    record(n);
  }
  const snapshot = await told();
  expect(snapshot.stored).toEqual([
    "name 0",
    "name 1",
    "name 2",
    ...Array<string>(77).fill("same"),
  ]);
  expect(snapshot.rejectedMetadata).toBe(0);
});
it("drops the change nothing depends on, not the oldest", async () => {
  const { rename, record, told, store } = coreless();
  rename("first");
  record(0);
  // Each later change is followed by a row that names no workspace, so nothing
  // depends on it.
  for (let n = 1; n < 70; n++) {
    rename(`name ${n}`);
    store.record(metadata, "done", null, n);
  }
  const snapshot = await told();
  expect(snapshot.stored[0]).toBe("first");
  expect(snapshot.rejectedMetadata).toBe(0);
});
it("counts encoded UTF-8 bytes and rejects oversized rows without evicting existing rows or raw fallback", async () => {
  const target = { relativePath: "界".repeat(100) };
  const encoded = queuedLine("done", 1, target);
  expect(encoded.length).toBeGreaterThan(encoded.toString("utf8").length);
  const { store, log } = setup(128, encoded.length - 1);
  store.record(metadata, "done", null, 1);
  for (const outcome of ["done", "unknown", "pending"] as const)
    store.record(
      {
        ...metadata,
        target: { relativePath: `${target.relativePath}PRIVATE-RAW` },
      },
      outcome,
      null,
      1,
    );
  expect(await store.flush(5000)).toBe(true);
  expect(await store.snapshot(5000)).toMatchObject({
    entries: [{ target: {}, outcome: "done" }],
    droppedEntries: 3,
    unrecordedUncertainEntries: 2,
  });
  expect(JSON.stringify(log.sent())).not.toContain("PRIVATE-RAW");
  expect(log.sent()).toHaveLength(1);
  store.record(metadata, "done", null, 1);
  expect(await store.flush(5000)).toBe(true);
  expect((await store.snapshot(5000)).entries).toHaveLength(2);
});
it("evicts multiple settled rows to admit a UTF-8 entry at the exact byte limit", async () => {
  const target = { relativePath: "界".repeat(100) };
  const budget = queuedLine("unknown", 1, target).length;
  const settledCount = Math.floor(budget / queuedLine("done").length);
  expect(settledCount).toBeGreaterThan(1);
  const { store, log } = setup(128, budget);
  for (let i = 0; i < settledCount; i++)
    store.record(metadata, "done", null, 1);
  store.record({ ...metadata, target }, "unknown", null, 1);
  expect(await store.flush(5000)).toBe(true);
  expect(log.sent()).toMatchObject([{ entry: { outcome: "unknown", target } }]);
  expect(await store.snapshot(5000)).toMatchObject({
    droppedEntries: settledCount,
    unrecordedUncertainEntries: 0,
  });
  // Evictions and the answered batch both release exactly their own bytes.
  store.record({ ...metadata, target }, "unknown", null, 1);
  expect(await store.flush(5000)).toBe(true);
  expect((await store.snapshot(5000)).entries).toHaveLength(2);
});
it("reports protected byte exhaustion across restart without evicting pending or unknown rows", async () => {
  const { store, log } = setup(
    128,
    queuedLine("pending").length + queuedLine("unknown").length,
  );
  store.record(metadata, "pending", null, 1);
  store.record(metadata, "unknown", null, 1);
  store.record(metadata, "unknown", null, 1);
  store.record(metadata, "done", null, 1);
  expect(await store.flush(5000)).toBe(true);
  const reader = setup(undefined, undefined, log).store;
  expect(await reader.snapshot(5000)).toMatchObject({
    entries: [{ outcome: "pending" }, { outcome: "unknown" }],
    droppedEntries: 2,
    unrecordedUncertainEntries: 1,
  });
});
it.each([
  "the answer is lost after the write",
  "the log says unknown",
  "the log refuses the call",
])(
  "releases byte reservations when %s and never sends the batch again",
  async (failure) => {
    const { store, log } = setup(128, queuedLine("unknown").length);
    let attempts = 0;
    log.intercept = (method, body) => {
      if (method !== "operation.log.append" || !body.entries.length) return;
      attempts++;
      log.intercept = undefined;
      if (failure === "the log says unknown")
        return Promise.resolve(answered({ entries: ["unknown"], saved: true }));
      if (failure === "the log refuses the call")
        return Promise.resolve({
          status: "refused",
          code: "OPERATION_LOG_UNAVAILABLE",
        } as unknown as Outcome);
      log.take(method, body);
      return Promise.reject(new BridgeError("unknown", "response_timeout"));
    };
    store.record(metadata, "unknown", null, 1);
    expect(await store.flush(5000)).toBe(false);
    const counts = {
      writeFailures: 1,
      droppedEntries: 1,
      unrecordedUncertainEntries: 1,
    };
    expect(await store.snapshot(5000)).toMatchObject(counts);
    await store.flush(5000);
    store.record(metadata, "done", null, 1);
    await store.flush(5000);
    expect(attempts).toBe(1);
    expect(log.sent().map(({ entry }: any) => entry.outcome)).toEqual([
      "unknown",
      "done",
    ]);
    const after = await store.snapshot(5000);
    expect(
      after.entries.filter((entry) => entry.outcome === "done"),
    ).toHaveLength(1);
    expect(after).toMatchObject(counts);
  },
);
it("returns begin/completion immediately while the log is stalled and bounds shutdown", async () => {
  const { store, log, entered, release } = held("operation.log.append");
  const finish = store.begin(metadata);
  finish("done", null, 1);
  await entered.promise;
  try {
    const start = performance.now();
    const complete = store.begin({ ...metadata, kind: "connection.stop" });
    complete("unknown", "UNCONFIRMED", 2);
    expect(performance.now() - start).toBeLessThan(100);
    const shutdownAt = performance.now();
    expect(await store.shutdown(20)).toBe(false);
    expect(performance.now() - shutdownAt).toBeLessThan(500);
  } finally {
    release.resolve();
  }
  await vi.waitFor(() => expect(log.sent()).toHaveLength(4));
  const rows = log.sent().map(({ entry }: any) => entry);
  expect(rows.map((e) => e.lifecycle.phase)).toEqual([
    "started",
    "observed",
    "started",
    "observed",
  ]);
  expect(rows[0].lifecycle.id).toBe(rows[1].lifecycle.id);
  expect(rows[2].lifecycle.id).toBe(rows[3].lifecycle.id);
  // One batch per answer, not one call per begin or completion.
  expect(
    log.calls.filter(({ method }) => method === "operation.log.append"),
  ).toHaveLength(2);
});
it("sends nothing from inside begin/completion, including workspace-label updates", async () => {
  const { store, log, release } = held("operation.log.labels");
  try {
    const start = performance.now();
    store.setWorkspaceLabels([{ workspaceId: "w", label: "Docs" }]);
    const complete = store.begin(metadata);
    complete("done", null, 1);
    expect(performance.now() - start).toBeLessThan(100);
    expect(log.calls).toEqual([]);
    expect(await store.flush(10)).toBe(false);
  } finally {
    release.resolve();
  }
  expect(await store.flush(5000)).toBe(true);
});
it("evicts the oldest settled rows, preserves unknown/pending and reports overflow once across restart", async () => {
  const { store, log } = setup(4);
  for (const [kind, outcome] of [
    [operationKinds[0], "done"],
    [operationKinds[1], "unknown"],
    [operationKinds[2], "pending"],
    [operationKinds[3], "done"],
    [operationKinds[4], "refused"],
  ] as const)
    store.record({ ...metadata, kind }, outcome, null, 1);
  expect(await store.flush(5000)).toBe(true);
  expect((await store.snapshot(5000)).entries.map((e) => e.kind)).toEqual([
    operationKinds[1],
    operationKinds[2],
    operationKinds[3],
    operationKinds[4],
  ]);
  const restarted = setup(undefined, undefined, log).store;
  expect(await restarted.snapshot(5000)).toMatchObject({
    droppedEntries: 1,
    unrecordedUncertainEntries: 0,
  });
  expect(await restarted.snapshot(5000)).toMatchObject({ droppedEntries: 1 });
});
it("reports protected-queue exhaustion explicitly without evicting queued uncertain outcomes", async () => {
  const { store } = setup(2);
  store.record({ ...metadata, kind: "connection.start" }, "pending", null, 1);
  store.record({ ...metadata, kind: "connection.stop" }, "unknown", null, 1);
  store.begin({ ...metadata, kind: "connection.start" })(
    "unknown",
    "UNCONFIRMED",
    1,
  );
  expect(await store.flush(5000)).toBe(true);
  expect(await store.snapshot(5000)).toMatchObject({
    entries: [
      { kind: "connection.start", outcome: "pending" },
      { kind: "connection.stop", outcome: "unknown" },
    ],
    droppedEntries: 2,
    unrecordedUncertainEntries: 2,
  });
});
it("records a completion with full known metadata when its settled begin was evicted", async () => {
  const { store, log } = setup(1);
  const finish = store.begin({ ...metadata, target: { relativePath: "x" } });
  finish("done", "PHYSICAL_TERMINAL_CONFIRMED", 17);
  finish("failed", "LATE", 18);
  expect(await store.flush(5000)).toBe(true);
  expect(await store.snapshot(5000)).toMatchObject({
    entries: [
      {
        target: {},
        outcome: "done",
        code: "PHYSICAL_TERMINAL_CONFIRMED",
        durationMs: 17,
        lifecycle: { phase: "observed" },
      },
    ],
    droppedEntries: 1,
  });
  expect(log.sent()).toHaveLength(1);
});
it("isolates write failure from operation values/exceptions and publishes cross-writer diagnostics without replay", async () => {
  const { store, log } = setup();
  let attempts = 0;
  log.intercept = (method, body) => {
    if (method !== "operation.log.append" || !body.entries.length) return;
    attempts++;
    return Promise.reject(new Error("PRIVATE-CANARY"));
  };
  const value = { status: "ok" };
  expect(await observeOperation(store, metadata, async () => value)).toBe(
    value,
  );
  const error = Error("original");
  await expect(
    observeOperation(store, metadata, async () => {
      throw error;
    }),
  ).rejects.toBe(error);
  expect(await store.flush(5000)).toBe(false);
  expect(attempts).toBe(1);
  const reader = setup(undefined, undefined, log).store;
  expect(await reader.snapshot(5000)).toMatchObject({
    entries: [],
    writeFailures: 1,
    droppedEntries: 4,
    unrecordedUncertainEntries: 2,
  });
  expect(JSON.stringify(await reader.snapshot(5000))).not.toContain(
    "PRIVATE-CANARY",
  );
  expect(attempts).toBe(1);
});
it("bounds stalled snapshot reads without delaying operation recording", async () => {
  const { store, release } = held("operation.log.snapshot", 1024);
  try {
    const started = performance.now();
    expect(await store.snapshot(10)).toMatchObject({
      corruptLines: 0,
      writeFailures: 0,
      readPending: true,
    });
    const finish = store.begin(metadata);
    finish("done", null, 1);
    expect(performance.now() - started).toBeLessThan(500);
  } finally {
    release.resolve();
  }
  await store.shutdown(5000);
});
function controlledPromise<T>() {
  let resolve!: (value: T) => void;
  let reject!: (error: Error) => void;
  const promise = new Promise<T>((yes, no) => {
    resolve = yes;
    reject = no;
  });
  return { promise, resolve, reject };
}
it.each(["begin", "finish"] as const)(
  "preserves original promise identity, order and rejection when %s recording throws",
  async (failure) => {
    const events: string[] = [];
    const original = controlledPromise<never>();
    const recorder = {
      begin() {
        events.push("begin");
        if (failure === "begin") throw Error("RECORDER_UNAVAILABLE");
        return () => {
          throw Error("RECORDER_UNAVAILABLE");
        };
      },
      record() {
        throw Error("UNEXPECTED_FALLBACK");
      },
    };
    const result = observeOperation(
      recorder,
      { source: "You", kind: "connection.start", target: {} },
      () => {
        events.push("action");
        return original.promise;
      },
    );
    expect(result).toBe(original.promise);
    expect(events).toEqual(["begin", "action"]);
    const error = Error("ORIGINAL_UNKNOWN");
    original.reject(error);
    await expect(result).rejects.toBe(error);
  },
);
it("observes completion without adding a settlement turn or waiting for recording IO", async () => {
  const original = controlledPromise<{ status: string }>();
  const disk = controlledPromise<void>();
  const record = vi.fn(() => {
    void disk.promise;
  });
  const result = observeOperation(
    { record },
    { source: "You", kind: "connection.start", target: {} },
    () => original.promise,
  );
  expect(result).toBe(original.promise);
  original.resolve({ status: "unknown" });
  await expect(result).resolves.toEqual({ status: "unknown" });
  expect(record).toHaveBeenCalledWith(
    expect.anything(),
    "unknown",
    null,
    expect.any(Number),
  );
  disk.resolve();
});

it.each(["begin", "finish", "record", "labels"] as const)(
  "counts invalid %s input at the store boundary without throwing",
  async (method) => {
    const { store, log } = setup();
    const invalid = { ...metadata, kind: "invalid kind" };
    if (method === "begin") {
      const finish = store.begin(invalid);
      finish("done", null, 1); // Failed starts are inert, with no second failure.
      finish("unknown", null, 2);
    } else if (method === "finish") store.begin(metadata)("done", null, NaN);
    else if (method === "record") store.record(invalid, "unknown", null, 1);
    else store.setWorkspaceLabels(undefined as never);
    // Invalid metadata is a schema rejection; invalid labels fail inside the
    // observer and keep counting as a write failure.
    const rejection = method === "labels" ? 0 : 1;
    expect((await store.snapshot(5000)).writeFailures).toBe(1 - rejection);
    expect(await store.flush(5000)).toBe(true);
    const snapshot = await store.snapshot(5000);
    expect(snapshot).toMatchObject({
      writeFailures: 1 - rejection,
      rejectedMetadata: rejection,
      droppedEntries: method === "labels" ? 0 : 1,
      unrecordedUncertainEntries:
        method === "begin" || method === "record" ? 1 : 0,
    });
    const restarted = setup(undefined, undefined, log).store;
    const again = await restarted.snapshot(5000);
    expect(again.writeFailures).toBe(1 - rejection);
    expect(again.rejectedMetadata).toBe(rejection);
  },
);
it.each(["begin", "finish", "record", "labels"] as const)(
  "absorbs queue scheduling failures in %s and keeps diagnostics available",
  async (method) => {
    const { store } = setup();
    const finish = method === "finish" ? store.begin(metadata) : undefined;
    // Complete the valid start first so each failing method must schedule.
    await store.flush(5000);
    const schedule = vi
      .spyOn(globalThis, "setImmediate")
      .mockImplementation(() => {
        throw Error("QUEUE_UNAVAILABLE");
      });
    try {
      if (method === "begin") store.begin(metadata)("done", null, 1);
      else if (method === "finish") finish!("unknown", null, 1);
      else if (method === "record") store.record(metadata, "done", null, 1);
      else store.setWorkspaceLabels([{ workspaceId: "w", label: "Docs" }]);
    } finally {
      schedule.mockRestore();
    }
    expect((await store.snapshot(5000)).writeFailures).toBe(1);
    expect(await store.flush(5000)).toBe(true);
    expect((await store.snapshot(5000)).writeFailures).toBe(1);
  },
);
it("marks unrepresentable labels before serialization without delaying an operation", async () => {
  const { store, log } = setup();
  store.setWorkspaceLabels([{ workspaceId: "w", label: 1n as never }]);
  const result = { status: "ok" };
  expect(await observeOperation(store, metadata, async () => result)).toBe(
    result,
  );
  expect(await store.flush(5000)).toBe(true);
  expect((await store.snapshot(5000)).writeFailures).toBe(0);
  expect(
    log.calls.find(({ method }) => method === "operation.log.labels")!.body,
  ).toEqual({ workspaces: [{ id: "w", label: "[unrepresentable]" }] });
});

// Synthetic adversarial inputs exercise the recorder and real support projection,
// not a live provider, filesystem operation, or installed application.
const hostileText = [
  "PRIVATE_PROMPT",
  "/Users/private/PRIVATE_PATH",
  "PRIVATE_LONG_" + "x".repeat(5000),
  "PRIVATE_秘密_\u202e",
  'PRIVATE_INJECTION\n"};$(echo secret)<script>',
];
function ownerConfiguration(
  workspaces: OperationWorkspaceLabels,
): ProductConfigurationSnapshot {
  const readiness = {
    visited: false,
    skipped: false,
    configured: false,
    reachable: "unknown",
    verified: null,
    needsAction: null,
    unavailable: null,
    outcomeUnknown: false,
  };
  const settings = ProductSettingsSchema.parse({
    schema: 1,
    revision: 1,
    general: {
      openAtLaunch: "home",
      sidebarDefault: "full",
      activityDetail: "summary",
    },
    computer: {
      computerId: "11111111-1111-4111-8111-111111111111",
      generation: 1,
      name: "This Mac",
      workspaces: [],
    },
    setup: {
      chatgpt: readiness,
      computer: readiness,
      connect: readiness,
      hosts: readiness,
      verify: readiness,
    },
  });
  // Include historical labels wider than today's settings input permits.
  settings.computer.workspaces = workspaces.map(({ workspaceId, label }) => ({
    workspaceId,
    label,
    root: "/fixture",
    access: "read" as const,
    excludedPaths: [],
  }));
  return { status: "ready", settings };
}
function supportWith(
  operations: Awaited<ReturnType<OperationsStore["snapshot"]>>,
  configuration: ProductConfigurationSnapshot = {
    status: "error",
    error: "SETTINGS_READ_FAILED",
  },
) {
  return createSupportExport({
    operations,
    generatedAt: "2026-10-22T12:00:00.000Z",
    build: {
      schema: 1,
      product: "Farol",
      version: "0.2.7",
      bundleId: "io.github.legrch.farol",
      updateChannel: "local-preview-only",
      builtAt: "2026-10-22T12:00:00.000Z",
      sourceCommit: "a".repeat(40),
      sourceTreeDigest: "b".repeat(64),
      sourceDirty: false,
      buildId: "c".repeat(64),
    },
    configuration,
    runtime: { state: "starting", errorCode: null, identity: null },
    capabilities: {
      nativeFilesystem: false,
      nativeAgent: false,
      liveProvider: false,
    },
    embedded: { node: "24.20.0", electron: null, chrome: null },
    tasks: {
      total: 0,
      running: 0,
      waiting: 0,
      failed: 0,
      countsFrom: "current",
    },
  });
}
it.each(hostileText)(
  "closes every external text field and support export for hostile value %#",
  async (text) => {
    const { store, log } = setup();
    // Every write route, including a retained begin handle, uses the same code map.
    store.record(metadata, "failed", text, 1);
    store.begin(metadata)("refused", text, 2);
    store.record({ ...metadata, kind: text }, "done", null, 1);
    store.record({ ...metadata, source: text } as never, "done", null, 1);
    store.record(metadata, text as never, null, 1);
    store.record(
      {
        ...metadata,
        target: { command: text, handle: text, start: "unknown" },
      },
      "unknown",
      null,
      3,
    );
    // Unknown keys cannot smuggle request bodies into any schema level.
    store.record({ ...metadata, [text]: text } as never, "done", null, 1);
    store.record(
      { ...metadata, target: { [text]: text } } as never,
      "done",
      null,
      1,
    );
    await store.flush(5000);
    const snapshot = await store.snapshot(5000);
    expect(snapshot.entries).toMatchObject([
      { code: "provider_error", outcome: "unknown" },
      { code: "provider_error", outcome: "unknown" },
      {
        target: { command: "other", handle: "unrecognized", start: "unknown" },
      },
    ]);
    expect(snapshot.writeFailures).toBe(0);
    expect(snapshot.rejectedMetadata).toBe(5);
    expect(JSON.stringify(supportWith(snapshot))).not.toContain("PRIVATE_");
    expect(JSON.stringify(snapshot.recentRejections)).not.toContain("PRIVATE_");
    expect(JSON.stringify(log.calls)).not.toContain("PRIVATE_");
    // Closed fields reject arbitrary text; legacy command names become "other".
    const valid = snapshot.entries[0]!;
    const variants = [
      { code: text },
      { kind: text },
      { source: text },
      { outcome: text },
      { target: { command: text } },
      { target: { handle: text } },
      { target: { start: text } },
      { id: text },
      { lifecycle: { id: text, phase: "started" } },
      { lifecycle: { id: valid.id, phase: text } },
      { at: text },
      { durationMs: text },
    ];
    log.entries.push(
      ...(variants.map((fields) => ({ ...valid, ...fields })) as never[]),
    );
    const restarted = setup(undefined, undefined, log).store;
    const readback = await restarted.snapshot(5000);
    expect(readback.corruptLines).toBe(variants.length - 1);
    expect(readback.entries).toHaveLength(snapshot.entries.length + 1);
    expect(readback.entries.at(-1)!.target).toEqual({ command: "other" });
    expect(JSON.stringify(supportWith(readback))).not.toContain("PRIVATE_");
  },
);

it.each(recordableOperationCodes)(
  "preserves the exact approved code %s at both recorder methods",
  (code) => {
    const record = vi.fn();
    const finish = vi.fn();
    const recorder = createTotalOperationsRecorder({
      record,
      begin: () => finish,
    });
    recorder.record(metadata, "failed", code, 1);
    recorder.begin(metadata)("failed", code, 2);
    const mapped = mappedOperationOutcome(code);
    const outcome =
      mapped === "unknown" || mapped === "pending" ? mapped : "failed";
    expect(record).toHaveBeenCalledWith(metadata, outcome, code, 1);
    expect(finish).toHaveBeenCalledWith(outcome, code, 2);
  },
);

it("enforces the vocabulary for arbitrary sinks and workspace label calls", () => {
  const record = vi.fn();
  const begin = vi.fn((_metadata: OperationMetadata) => vi.fn());
  const labels = vi.fn();
  const recorder = createTotalOperationsRecorder({
    record,
    begin,
    setWorkspaceLabels: labels,
  });
  recorder.begin({ ...metadata, kind: "PRIVATE_PROMPT" })(
    "failed",
    "PRIVATE_PROMPT",
    1,
  );
  recorder.record(
    { ...metadata, kind: "PRIVATE_PROMPT" },
    "failed",
    "PRIVATE_PROMPT",
    1,
  );
  expect(begin).not.toHaveBeenCalled();
  expect(record).not.toHaveBeenCalled();
  const mutable = { ...metadata, target: { command: "PRIVATE_PROMPT" } };
  recorder.begin(mutable)("failed", "PRIVATE_PROMPT", 1);
  expect(begin).toHaveBeenCalledWith({
    ...metadata,
    target: { command: "other" },
  });
  expect(begin.mock.results[0]!.value).toHaveBeenCalledWith(
    "unknown",
    "provider_error",
    1,
  );
  for (const value of [
    "PRIVATE\nPROMPT",
    "PRIVATE\u202ePROMPT",
    "x".repeat(161),
    "<script>",
  ]) {
    recorder.setWorkspaceLabels([{ workspaceId: "w", label: value }]);
    recorder.setWorkspaceLabels([{ workspaceId: value, label: "Docs" }]);
  }
  expect(labels).toHaveBeenCalledTimes(4);
  expect(labels.mock.calls.map(([value]) => value[0].label)).toEqual([
    "PRIVATEPROMPT",
    "PRIVATEPROMPT",
    "x".repeat(159) + "…",
    "<script>",
  ]);
});

const ownerTargets: [Record<string, unknown>, Record<string, string>][] = [
  [{ workspace: "x".repeat(161) }, { workspace: "x".repeat(159) + "…" }],
  [{ workspace: "Private\u202eName" }, { workspace: "PrivateName" }],
  [{ workspace: "Private\nName" }, { workspace: "PrivateName" }],
  [{ workspace: "Project + [dev] #1" }, { workspace: "Project + [dev] #1" }],
  [{ workspace: "<script>" }, { workspace: "<script>" }],
  [{ workspace: 42 }, { workspace: "[unrepresentable]" }],
  [{ workspace: "\n\u202e" }, { workspace: "[unrepresentable]" }],
  [{ command: 42 }, { command: "other" }],
  [{ command: "build+[dev]" }, { command: "other" }],
  ...[
    ["a+b.txt", "a+b.txt"],
    ["资料/Проект/é.txt", "资料/Проект/é.txt"],
    ["Release notes/a b.md", "Release notes/a b.md"],
    ["nested/[x]~#,=+!$&;'().txt", "nested/[x]~#,=+!$&;'().txt"],
    ["a/".repeat(100) + "z", "a/".repeat(100) + "z"],
    ["x".repeat(4096), "x".repeat(4096)],
    ["x".repeat(4097), "x".repeat(4095) + "…"],
    ["a/" + "x".repeat(16382), "a/" + "x".repeat(4093) + "…"],
    ["x".repeat(16385), "[unrepresentable]"],
    ["x".repeat(4094) + "😀😀", "x".repeat(4094) + "…"],
    ["/private/file", "[unrepresentable]"],
    ["../private", "[unrepresentable]"],
    ["private\\file", "[unrepresentable]"],
    ["private\u202efile", "privatefile"],
    ["a\n\u0000b\u007f.txt", "ab.txt"],
    ["\n\u0000\u202e", "[unrepresentable]"],
    ["\ud800", "[unrepresentable]"],
    ["$(private)", "$(private)"],
    [".", "."],
  ].map(
    ([input, expected]): [Record<string, unknown>, Record<string, string>] => [
      { relativePath: input! },
      { relativePath: expected! },
    ],
  ),
  [{ relativePath: null }, { relativePath: "[unrepresentable]" }],
  [
    { relativePath: { nested: "PRIVATE_PROMPT" } },
    { relativePath: "[unrepresentable]" },
  ],
];
it.each(ownerTargets)(
  "normalizes owner target fields without losing a record %#",
  async (target, expected) => {
    const { store, log } = setup();
    const labels = [
      { workspaceId: "owner", label: (target.workspace ?? "Docs") as string },
    ];
    store.setWorkspaceLabels(labels);
    const input = { ...target, workspace: "owner" };
    const resolved = {
      ...expected,
      workspace: expected.workspace ?? "Docs",
      workspaceIdentity: identity("owner"),
    };
    const validTarget = { ...input, command: "git" };
    const normalized = { ...resolved, command: "git" };
    // Test both one-shot records and settlement after a target changes.
    store.record(
      { ...metadata, target: input } as never,
      "unknown",
      "ACTION_OUTCOME_UNKNOWN",
      1,
    );
    const mutable = { ...metadata, target: {} };
    const finish = store.begin(mutable);
    mutable.target = validTarget;
    finish("failed", "WORKSPACE_READ_FAILED", 2);
    expect(await store.flush(5000)).toBe(true);
    const snapshot = await store.snapshot(5000);
    expect(snapshot).toMatchObject({
      entries: [
        {
          ...metadata,
          target: resolved,
          outcome: "unknown",
          code: "ACTION_OUTCOME_UNKNOWN",
          durationMs: 1,
        },
        {
          ...metadata,
          target: normalized,
          outcome: "failed",
          code: "WORKSPACE_READ_FAILED",
          durationMs: 2,
        },
      ],
      writeFailures: 0,
      droppedEntries: 0,
      unrecordedUncertainEntries: 0,
      corruptLines: 0,
    });
    expect(snapshot.entries).toHaveLength(2);
    // Identity-bound persisted fields go through the same normalization on disk and export.
    const raw = {
      ...snapshot.entries[0]!,
      target: {
        ...target,
        workspace: resolved.workspace,
        workspaceIdentity: identity("owner"),
      },
    };
    log.entries.push(raw as never);
    const restarted = setup(undefined, undefined, log).store;
    const readback = await restarted.snapshot(5000);
    expect(readback.corruptLines).toBe(0);
    expect(readback.entries).toHaveLength(3);
    expect(
      readback.entries
        .filter((entry) => entry.id === raw.id)
        .map((entry) => entry.target),
    ).toEqual([resolved, resolved]);
    const rawSnapshot = { ...snapshot, entries: [raw] } as never;
    const report = supportWith(
      rawSnapshot,
      ownerConfiguration([{ workspaceId: "owner", label: resolved.workspace }]),
    );
    expect(report.operations!.entries).toHaveLength(1);
    expect(report.operations!.entries[0]!.target).toEqual(resolved);
    const exported = exportPath();
    await writeSupportExport(exported, { operations: rawSnapshot }, labels);
    expect(
      JSON.parse(fs.readFileSync(exported, "utf8")).operations.entries[0]
        .target,
    ).toEqual(resolved);
  },
);

const wrappedKinds: OperationMetadata[] = [
  { source: "You", kind: "computer.add-workspace", target: {} },
  { source: "Codex", kind: "task.task.rename", target: {} },
  { source: "Setup", kind: "connection.health", target: {} },
  { source: "You", kind: "connection.start", target: {} },
  { source: "Setup", kind: "hub.start", target: {} },
  { source: "You", kind: "hub.stop", target: {} },
  { source: "Codex", kind: "model.responses.compact", target: {} },
  { source: "Updater", kind: "update.check", target: {} },
];
it.each(wrappedKinds)(
  "observes sync throws, async rejection and success for $kind without changing settlement",
  async (metadata) => {
    const { store } = setup();
    const events: string[] = [];
    const recorder = createTotalOperationsRecorder({
      begin(value) {
        events.push("begin");
        return store.begin(value);
      },
      record: store.record,
    });
    const error = Error("PRIVATE_PROMPT");
    try {
      observeOperation(recorder, metadata, () => {
        events.push("action");
        throw error;
      });
      expect.unreachable("the synchronous throw must escape synchronously");
    } catch (caught) {
      expect(caught).toBe(error);
    }
    expect(events).toEqual(["begin", "action"]);
    const rejected = Promise.reject(error);
    expect(observeOperation(recorder, metadata, () => rejected)).toBe(rejected);
    await expect(rejected).rejects.toBe(error);
    const value = { status: "ok" };
    const fulfilled = Promise.resolve(value);
    expect(observeOperation(recorder, metadata, () => fulfilled)).toBe(
      fulfilled,
    );
    await expect(fulfilled).resolves.toBe(value);
    await store.flush(5000);
    expect((await store.snapshot(5000)).entries).toMatchObject([
      { kind: metadata.kind, outcome: "unknown", code: "OPERATION_SYNC_THROW" },
      {
        kind: metadata.kind,
        outcome: "unknown",
        code: "OPERATION_OUTCOME_UNKNOWN",
      },
      { kind: metadata.kind, outcome: "done", code: null },
    ]);
  },
);
it.each(hostileText)(
  "redacts provider failed-frame code and handler reason %# while forwarding original frames",
  async (code) => {
    const { store } = setup();
    const frame = {
      event: "response.failed",
      data: { response: { error: { code } } },
    };
    const streaming = recordedModelTurn(store, async () => ({
      ok: true,
      stream: (async function* () {
        yield frame;
      })(),
    }));
    const result = await streaming({ body: {}, headers: {} });
    if (!result.ok || !("stream" in result)) throw Error("fixture");
    for await (const forwarded of result.stream) expect(forwarded).toBe(frame);
    const refused = { ok: false, reason: code } as const;
    expect(
      await recordedModelTurn(
        store,
        async () => refused,
      )({ body: {}, headers: {} }),
    ).toBe(refused);
    await store.flush(5000);
    const snapshot = await store.snapshot(5000);
    expect(snapshot.entries).toMatchObject([
      { outcome: "unknown", code: "OPERATION_CODE_UNMAPPED" },
      { outcome: "unknown", code: "OPERATION_CODE_UNMAPPED" },
    ]);
    expect(JSON.stringify(supportWith(snapshot))).not.toContain("PRIVATE_");
  },
);

it.each([...hostileText, null, 42, { nested: "PRIVATE_PROMPT" }])(
  "classifies an upstream HTTP refusal without echo %# or retry",
  async (code) => {
    const fetch = vi.fn(
      async () =>
        new Response(JSON.stringify({ error: { code } }), { status: 400 }),
    );
    vi.stubGlobal("fetch", fetch);
    try {
      const handler = routeBModelTurnHandler(() => ({
        baseUrl: "http://fixture.invalid",
        token: "synthetic",
      }));
      expect(await handler({ body: {}, headers: {} })).toEqual({
        ok: false,
        reason: "provider_error",
      });
      expect(fetch).toHaveBeenCalledOnce();
    } finally {
      vi.unstubAllGlobals();
    }
  },
);

it.each(["sync", "reject", "success"])(
  "observes the real updater wrapper's %s settlement",
  async (settlement) => {
    const { store } = setup();
    const error = Error("PRIVATE_PROMPT");
    const value = { status: "ok" };
    const original =
      settlement === "reject" ? Promise.reject(error) : Promise.resolve(value);
    const discover = vi.fn(() => {
      if (settlement === "sync") throw error;
      return original;
    });
    const ports = recordedUpdaterPorts(store, {
      discover,
    } as unknown as import("../../src/modules/release/app/installed").InstalledUpdaterPorts);
    if (settlement === "sync") {
      try {
        ports.discover();
        expect.unreachable();
      } catch (caught) {
        expect(caught).toBe(error);
      }
    } else {
      expect(ports.discover()).toBe(original);
      if (settlement === "reject") await expect(original).rejects.toBe(error);
      else await expect(original).resolves.toBe(value);
    }
    expect(discover).toHaveBeenCalledOnce();
    await store.flush(5000);
    expect((await store.snapshot(5000)).entries).toMatchObject([
      {
        kind: "update.check",
        outcome:
          settlement === "sync"
            ? "unknown"
            : settlement === "reject"
              ? "unknown"
              : "done",
        code:
          settlement === "sync"
            ? "OPERATION_SYNC_THROW"
            : settlement === "reject"
              ? "OPERATION_OUTCOME_UNKNOWN"
              : null,
      },
    ]);
  },
);

it("validates only names from full owner workspace metadata and enriches a begun target safely", async () => {
  const { store } = setup();
  store.setWorkspaceLabels([
    { workspaceId: "w", label: "Docs", root: "/private/OWNER_ROOT" } as never,
  ]);
  const mutable: OperationMetadata = {
    ...metadata,
    target: { workspace: "w" },
  };
  const finish = store.begin(mutable);
  Object.assign(mutable.target, { relativePath: "README.md" });
  finish("done", null, 1);
  await store.flush(5000);
  const snapshot = await store.snapshot(5000);
  expect(snapshot.entries[0]!.target).toEqual({
    workspace: "Docs",
    workspaceIdentity: identity("w"),
    relativePath: "README.md",
  });
  expect(JSON.stringify(supportWith(snapshot))).not.toContain("OWNER_ROOT");
});

it("records an opaque synchronous exception even when inspecting it would throw", async () => {
  const { store } = setup();
  const error = new Proxy(
    {},
    {
      get() {
        throw Error("PRIVATE_GETTER");
      },
    },
  );
  let caught: unknown;
  try {
    observeOperation(store, metadata, () => {
      throw error;
    });
  } catch (value) {
    caught = value;
  }
  expect(caught === error).toBe(true);
  await store.flush(5000);
  expect((await store.snapshot(5000)).entries).toMatchObject([
    { outcome: "unknown", code: "OPERATION_SYNC_THROW" },
  ]);
});

it("preserves compaction's promise and synchronous exception through its actual wrapper", async () => {
  const { store } = setup();
  const value = { ok: false, reason: "OPERATION_REFUSED" } as const;
  const original = Promise.resolve(value);
  const request = { body: {}, headers: {} };
  expect(recordedCompaction(store, () => original)(request)).toBe(original);
  await original;
  const error = Error("PRIVATE_PROMPT");
  try {
    recordedCompaction(store, () => {
      throw error;
    })(request);
    expect.unreachable();
  } catch (caught) {
    expect(caught).toBe(error);
  }
  await store.flush(5000);
  expect((await store.snapshot(5000)).entries).toMatchObject([
    {
      kind: "model.responses.compact",
      outcome: "refused",
      code: "OPERATION_REFUSED",
    },
    {
      kind: "model.responses.compact",
      outcome: "unknown",
      code: "OPERATION_SYNC_THROW",
    },
  ]);
});

const privateWorkspace = "My private sentence about a personal appointment";
const privatePath = "private appointment notes.txt";
const ownerLabels = [{ workspaceId: "w", label: "Owner Docs" }];

it.each([
  privateWorkspace,
  "Owner Docs",
  "w\n",
  "w\u202e",
  "w" + "x".repeat(160),
])(
  "sends the workspace ID exactly as given, apart from the entry: case %#",
  async (workspace) => {
    const { store, log } = setup();
    store.setWorkspaceLabels(ownerLabels);
    const target = {
      workspace,
      relativePath: privatePath,
      command: privateWorkspace,
    };
    store.record({ ...metadata, target }, "refused", "OPERATION_REFUSED", 1);
    store.begin({ ...metadata, target })(
      "unknown",
      "ACTION_OUTCOME_UNKNOWN",
      2,
    );
    await store.flush(5000);
    expect(log.sent()).toHaveLength(3);
    for (const item of log.sent()) {
      expect(item.workspaceId).toBe(workspace);
      expect(item.entry.target).toEqual({
        relativePath: privatePath,
        command: "other",
      });
    }
    const snapshot = await store.snapshot(5000);
    expect(JSON.stringify(snapshot)).not.toContain(privatePath);
    expect(
      JSON.stringify(supportWith(snapshot, ownerConfiguration(ownerLabels))),
    ).not.toContain(privatePath);
  },
);

it("tells a name change between the entries recorded before and after it", async () => {
  const { store, log } = setup();
  const target = { workspace: "w", relativePath: "README.md" };
  const finish = store.begin({ ...metadata, target });
  store.setWorkspaceLabels(ownerLabels);
  finish("done", null, 2);
  store.record({ ...metadata, target }, "done", null, 3);
  store.setWorkspaceLabels([]);
  await store.flush(5000);
  const known = {
    workspace: "Owner Docs",
    relativePath: "README.md",
    workspaceIdentity: identity("w"),
  };
  expect(log.entries.map((entry) => entry.target)).toEqual([
    { workspace: unknownWorkspace },
    known,
    known,
  ]);
  expect(
    (await store.snapshot(5000)).entries.map((entry) => entry.target),
  ).toEqual([{ workspace: unknownWorkspace }, { workspace: unknownWorkspace }]);
});
it("sanitizes raw targets at both export boundaries", async () => {
  const { store } = setup();
  store.setWorkspaceLabels(ownerLabels);
  store.record(metadata, "done", null, 1);
  await store.flush(5000);
  const snapshot = await store.snapshot(5000);
  const rawEntries = [privateWorkspace, "Owner Docs\n", "w"].map(
    (workspace) => ({
      ...snapshot.entries[0]!,
      target: { workspace, relativePath: privatePath, command: "git" as const },
    }),
  );
  const rawSnapshot = { ...snapshot, entries: rawEntries };
  const report = supportWith(rawSnapshot, ownerConfiguration(ownerLabels));
  const exported = exportPath();
  await writeSupportExport(exported, { operations: rawSnapshot }, ownerLabels);
  for (const value of [
    JSON.stringify(report),
    fs.readFileSync(exported, "utf8"),
  ]) {
    expect(value).not.toContain(privateWorkspace);
    expect(value).not.toContain(privatePath);
    expect(value).toContain(unknownWorkspace);
  }
  const known = {
    ...snapshot,
    entries: [
      {
        ...snapshot.entries[0]!,
        target: {
          workspace: "Owner Docs",
          relativePath: "README.md",
          workspaceIdentity: identity("w"),
        },
      },
    ],
  };
  expect(
    supportWith(known, ownerConfiguration(ownerLabels)).operations!.entries[0]!
      .target,
  ).toEqual(known.entries[0]!.target);
  // No configuration means no trusted workspace or path, even in a prebuilt report.
  await writeSupportExport(exported, { operations: known });
  expect(
    JSON.parse(fs.readFileSync(exported, "utf8")).operations.entries[0].target,
  ).toEqual({ workspace: unknownWorkspace });
});
it("reads the owner's names from the log for a process that does not tell them", async () => {
  const { store, log } = setup();
  store.setWorkspaceLabels(ownerLabels);
  await store.flush(5000);
  const mcp = setup(undefined, undefined, log).store;
  await mcp.loadWorkspaceLabels();
  expect(mcp.workspaceLabel("w")).toBe("Owner Docs");
  const missing = setup().store;
  await missing.loadWorkspaceLabels();
  expect(missing.workspaceLabel("w")).toBeUndefined();
});
it("hands sinks the workspace ID as given and refreshes it with enriched finish metadata", () => {
  const record = vi.fn();
  const begin = vi.fn((_metadata: OperationMetadata) => vi.fn());
  const recorder = createTotalOperationsRecorder({ record, begin });
  const mutable = {
    ...metadata,
    target: { workspace: "w\n", relativePath: "README.md" },
  };
  const finish = recorder.begin(mutable);
  const started = structuredClone(begin.mock.calls[0]![0]);
  recorder.record(mutable, "done", null, 1);
  mutable.target = { workspace: "w", relativePath: "README.md" };
  finish("done", null, 2);
  // The log owner resolves an exact ID, so normalization must not reach it.
  expect(started.target.workspace).toBe("w\n");
  expect(record.mock.calls[0]![0].target.workspace).toBe("w\n");
  expect(begin.mock.calls[0]![0].target).toEqual({
    workspace: "w",
    relativePath: "README.md",
  });
});

const configurationTargetCases = [
  ...ProductConfigurationCommandSchema.options.map((schema) => ({
    route: "command",
    kind: schema.shape.kind.value,
    fields: Object.keys(schema.shape),
  })),
  ...ProductConfigurationEvidenceSchema.options.map((schema) => ({
    route: "receipt",
    kind: schema.shape.kind.value,
    fields: Object.keys(schema.shape),
  })),
];
it.each(
  configurationTargetCases.flatMap((test) =>
    ["w", privateWorkspace].map((workspaceId) => ({ ...test, workspaceId })),
  ),
)(
  "resolves every configuration $route projection: $kind, $workspaceId",
  async ({ route, kind, fields, workspaceId }) => {
    const { store } = setup();
    store.setWorkspaceLabels(ownerLabels);
    // Projection fixtures only: no configuration command or provider is executed.
    const input = {
      kind,
      ...(fields.includes("workspaceId") ? { workspaceId } : {}),
      ...(fields.includes("relativePath") ? { relativePath: privatePath } : {}),
    };
    const target =
      route === "command"
        ? configurationOperation(input as ProductConfigurationCommand).target
        : configurationResultTarget({
            ok: true,
            snapshot: ownerConfiguration(ownerLabels),
            evidence: input,
          } as never);
    store.record({ ...metadata, target }, "done", null, 1);
    await store.flush(5000);
    const recorded = (await store.snapshot(5000)).entries[0]!.target;
    if (fields.includes("workspaceId"))
      expect(recorded.workspace).toBe(
        workspaceId === "w" ? "Owner Docs" : unknownWorkspace,
      );
    else expect(recorded.workspace).toBeUndefined();
    if (workspaceId !== "w" || !fields.includes("workspaceId"))
      expect(recorded.relativePath).toBeUndefined();
    expect(JSON.stringify(recorded)).not.toContain(privateWorkspace);
  },
);

it.each([
  ["replacement", "Owner Docs", { workspace: unknownWorkspace }],
  [
    "w",
    "Renamed",
    {
      workspace: "Renamed",
      workspaceIdentity: identity("w"),
      relativePath: "README.md",
    },
  ],
] as const)(
  "revalidates cached targets while a read stalls, for ID %s and label %s",
  async (workspaceId, label, expected) => {
    const { store, log } = setup();
    store.setWorkspaceLabels(ownerLabels);
    store.record(
      { ...metadata, target: { workspace: "w", relativePath: "README.md" } },
      "done",
      null,
      1,
    );
    await store.flush(5000);
    expect((await store.snapshot(5000)).entries[0]!.target.workspace).toBe(
      "Owner Docs",
    );
    store.setWorkspaceLabels([{ workspaceId, label }]);
    await store.flush(5000);
    const release = deferred();
    log.intercept = (method, body) =>
      method === "operation.log.snapshot"
        ? release.promise.then(() => log.take(method, body))
        : undefined;
    try {
      const started = performance.now();
      const fallback = await store.snapshot(10);
      expect(performance.now() - started).toBeLessThan(500);
      expect(fallback.corruptLines).toBe(0);
      expect(fallback.readPending).toBe(true);
      expect(fallback.entries[0]!.target).toEqual(expected);
    } finally {
      release.resolve();
    }
    await store.snapshot(5000);
  },
);

it("bounds label loading when the log stalls", async () => {
  const { store, release } = held("operation.log.labels");
  try {
    const started = performance.now();
    await store.loadWorkspaceLabels(10);
    expect(performance.now() - started).toBeLessThan(500);
    expect(store.workspaceLabel("w")).toBeUndefined();
  } finally {
    release.resolve();
  }
});
it("does not let an older MCP label refresh replace a newer owner update", async () => {
  const { store } = setup();
  let finish!: (labels: OperationWorkspaceLabels) => void;
  const oldRead = new Promise<OperationWorkspaceLabels>((resolve) => {
    finish = resolve;
  });
  const reader = store as unknown as {
    readLabels(): Promise<OperationWorkspaceLabels>;
  };
  const read = vi.spyOn(reader, "readLabels").mockReturnValueOnce(oldRead);
  const refreshing = store.loadWorkspaceLabels(5000, true);
  store.setWorkspaceLabels([{ workspaceId: "new", label: "New Docs" }]);
  finish([{ workspaceId: "old", label: "Old Docs" }]);
  await refreshing;
  read.mockRestore();
  store.record(
    { ...metadata, target: { workspace: "new", relativePath: "note.md" } },
    "done",
    null,
    1,
  );
  expect(await store.flush(5000)).toBe(true);
  expect((await store.snapshot(5000)).entries[0]!.target).toEqual({
    workspace: "New Docs",
    workspaceIdentity: identity("new"),
    relativePath: "note.md",
  });
});

it("preserves the settings producer's unknown effect after failed write readback", () => {
  const value = {
    ok: false,
    error: "SETTINGS_WRITE_FAILED",
    snapshot: { status: "error", error: "SETTINGS_CORRUPT" },
  };
  const configured = classifyConfigurationResponse({
    settled: "fulfilled",
    value,
  });
  expect(configured.kind).toBe("refused");
  expect(configurationEffectOutcome(configured)).toBe("unknown");
  expect(operationResult(value)).toEqual({
    outcome: "unknown",
    code: value.error,
  });
});

// Real bridge validation with injected wire replies; no native process is run.
const processContext = { profileId: "profile", backendGeneration: "backend" };
const processOpened: ComputerConnectorOpened = {
  endpoint: {
    binding: {
      ...processContext,
      buildId: "build",
      runtimeId: "runtime",
      connectorGeneration: "1",
    },
    socketPath: "/fixture/socket",
    token: "a".repeat(64),
  },
  execution: {
    ownerId: "owner",
    sessionId: "session",
    taskId: "task",
    taskEpoch: "1",
    participantId: "participant",
    turnId: "turn",
    generation: "1",
  },
  admissionOperationId: "admission",
};
const processInput = {
  operationId: "original",
  handle: "handle",
  stdoutOffset: "0",
  stderrOffset: "0",
};
async function validatedProcessRead(
  patch: Partial<ComputerConnectorProcessResult> = {},
) {
  const data: ComputerConnectorProcessResult = {
    ...processInput,
    execution: processOpened.execution,
    callId: "read-call",
    state: "terminal",
    rootState: "exited",
    rootWaited: true,
    exitCode: 0,
    exitSignal: 0,
    groupCleanup: "confirmed",
    descendantCleanup: "confirmed",
    outputDrained: true,
    stdoutBase64: "",
    stderrBase64: "",
    stdoutNext: "0",
    stderrNext: "0",
    stdoutBytes: "0",
    stderrBytes: "0",
    outputLimitReached: false,
    cancelRequested: false,
    timedOut: false,
    authorityLost: false,
    ...patch,
  };
  if (patch.exitSignal) delete (data as { exitCode?: number }).exitCode;
  const bridge = new ConnectorProcessBridge(
    {
      request: vi.fn(
        async () =>
          ({
            status: "ok",
            requestId: "read-call",
            context: processContext,
            data,
          }) as unknown as Outcome,
      ),
    },
    processOpened,
    processContext,
  );
  return bridge.read(processInput, {
    requestId: "read-call",
    context: processContext,
  });
}

it.each(["zero", "nonzero", "signal"])(
  "records a validated %s terminal process read as a completed observation",
  async (exit) => {
    const value = await validatedProcessRead(
      exit === "signal"
        ? { exitSignal: 15 }
        : { exitCode: exit === "nonzero" ? 7 : 0 },
    );
    expect(value.status).toBe("ok");
    expect(value.data?.state).toBe("terminal");
    expect(value.data?.exitCode).toBe(
      exit === "signal" ? undefined : exit === "nonzero" ? 7 : 0,
    );
    expect(value.data?.exitSignal).toBe(exit === "signal" ? 15 : 0);
    const record = vi.fn();
    const original = Promise.resolve(value);
    expect(
      observeOperation(
        { record },
        { ...metadata, kind: "computer_shell_read" },
        () => original,
      ),
    ).toBe(original);
    expect(await original).toBe(value);
    expect(record.mock.calls[0]!.slice(1, 3)).toEqual(["done", null]);
    expect(operationResult(value).outcome).toBe("done");
  },
);

it("never reads process output bodies or messages to classify a terminal observation", async () => {
  const value = await validatedProcessRead();
  const unreadable = {
    get() {
      throw Error("must not inspect output");
    },
  };
  const data = { ...value.data };
  Object.defineProperties(data, {
    stdoutBase64: unreadable,
    stderrBase64: unreadable,
    message: unreadable,
  });
  expect(operationResult({ ...value, data }).outcome).toBe("done");
});

it("keeps generic terminal and incomplete or contradictory process proof unknown", async () => {
  const value = await validatedProcessRead();
  expect(
    operationResult({ status: "ok", data: { state: "terminal" } }).outcome,
  ).toBe("unknown");
  for (const field of [
    "rootState",
    "rootWaited",
    "groupCleanup",
    "descendantCleanup",
    "outputDrained",
    "exitCode",
    "exitSignal",
  ]) {
    const data = { ...value.data } as Record<string, unknown>;
    delete data[field];
    expect(operationResult({ ...value, data }).outcome, field).toBe("unknown");
  }
  for (const patch of [
    { rootState: "running" },
    { rootWaited: false },
    { groupCleanup: "pending" },
    { groupCleanup: "unverified" },
    { descendantCleanup: "pending" },
    { descendantCleanup: "unverified" },
    { outputDrained: false },
    { supervisorState: "running" },
    { supervisorState: "unknown" },
    { exitCode: -1 },
    { exitCode: 256 },
    { exitCode: 0.5 },
    { exitSignal: 15 },
  ])
    expect(
      operationResult({ ...value, data: { ...value.data, ...patch } }).outcome,
    ).toBe("unknown");
});

it("keeps unknown, pending and sticky producer uncertainty above confirmed terminal facts", async () => {
  const value = await validatedProcessRead();
  for (const code of [
    "PROCESS_OBSERVATION_UNKNOWN",
    "OPERATION_CODE_UNMAPPED",
    "PRIVATE_UNLISTED_CODE",
  ])
    expect(operationResult({ ...value, code }).outcome).toBe("unknown");
  for (const code of ["PROCESS_COMPLETION_PENDING", "pending"]) {
    expect(operationResult({ ...value, code }).outcome).toBe("pending");
    expect(
      operationResult({ ...value, data: { ...value.data, code } }).outcome,
    ).toBe("pending");
  }
  expect(operationResult({ ...value, status: "pending" }).outcome).toBe(
    "pending",
  );
  expect(operationResult({ ...value, status: "unknown" }).outcome).toBe(
    "unknown",
  );
  expect(
    operationResult({ ...value, evidence: { state: "unknown" } }).outcome,
  ).toBe("unknown");
  expect(
    operationResult({ ...value, evidence: { state: "pending" } }).outcome,
  ).toBe("pending");
  expect(
    operationResult(await validatedProcessRead({ supervisorState: "exited" }))
      .outcome,
  ).toBe("done");
  const sticky = await validatedProcessRead({ state: "unknown" });
  expect(sticky).toMatchObject({
    status: "unknown",
    code: "PROCESS_OBSERVATION_UNKNOWN",
    data: { rootWaited: true, outputDrained: true },
  });
  expect(operationResult(sticky).outcome).toBe("unknown");
});

it("reports only exact current-writer live lifecycles without persisting liveness", async () => {
  const { store, log } = setup();
  const finish = store.begin({
    source: "You",
    kind: "computer.choose-workspace",
    target: {},
  });
  await store.flush(5000);
  const live = await store.snapshot(5000);
  const id = live.entries[0]!.lifecycle!.id;
  expect(live.activeLifecycleIds).toEqual([id]);
  const reader = setup(undefined, undefined, log).store;
  expect((await reader.snapshot(5000)).activeLifecycleIds).toEqual([]);
  expect((await reader.snapshot(5000)).entries[0]!.outcome).toBe("pending");
  finish("unknown", "OPERATION_OUTCOME_UNKNOWN", 1);
  await store.flush(5000);
  expect((await store.snapshot(5000)).activeLifecycleIds).toEqual([]);
  expect((await store.snapshot(5000)).entries[0]!.outcome).toBe("unknown");
  expect(JSON.stringify(log.sent())).not.toContain("activeLifecycleIds");
});

it("records a busy browser request as refused while explicit uncertainty still dominates", () => {
  expect(
    operationResult({ ok: false, error: { code: "CHATGPT_TASK_IN_PROGRESS" } }),
  ).toEqual({ outcome: "refused", code: "CHATGPT_TASK_IN_PROGRESS" });
  expect(
    operationResult({
      state: "outcome_unknown",
      code: "CHATGPT_TASK_IN_PROGRESS",
    }).outcome,
  ).toBe("unknown");
  expect(
    operationResult({ state: "pending", code: "CHATGPT_TASK_IN_PROGRESS" })
      .outcome,
  ).toBe("pending");
});

// An observed root exit is not proof of descendant cleanup or command success.
it.each([0, 128])(
  "records an exited root with code %i as a successful read without promoting cleanup",
  async (exitCode) => {
    const value = await validatedProcessRead({
      state: "exited",
      supervisorState: "exited",
      exitCode,
      groupCleanup: "unverified",
      descendantCleanup: "unverified",
    });
    expect(value.status).toBe("ok");
    expect(operationResult(value)).toEqual({ outcome: "done", code: null });
    expect(value.data).toMatchObject({
      state: "exited",
      exitCode,
      groupCleanup: "unverified",
      descendantCleanup: "unverified",
    });
    for (const patch of [
      { rootWaited: false },
      { supervisorState: "running" },
      { outputDrained: false },
      { groupCleanup: "pending" },
      { descendantCleanup: "pending" },
    ])
      expect(
        operationResult({ ...value, data: { ...value.data, ...patch } })
          .outcome,
      ).toBe("unknown");
    expect(
      operationResult({ ...value, code: "PROCESS_OUTCOME_UNKNOWN" }).outcome,
    ).toBe("unknown");
  },
);

it("reports a slow snapshot as updating without inventing a failed write or trusting cached lifecycles", async () => {
  const { store, log } = setup();
  let release = () => {};
  store.record(metadata, "unknown", "PROCESS_OUTCOME_UNKNOWN", 1);
  const finish = store.begin({
    source: "You",
    kind: "connection.start",
    target: {},
  });
  await store.flush(5000);
  const before = await store.snapshot(5000);
  expect(before.activeLifecycleIds).toHaveLength(1);
  const pending = new Promise<void>((done) => {
    release = done;
  });
  log.intercept = (method, body) =>
    method === "operation.log.snapshot"
      ? pending.then(() => log.take(method, body))
      : undefined;
  const during = await store.snapshot(1);
  expect(during).toMatchObject({
    readPending: true,
    writeFailures: 0,
    activeLifecycleIds: [],
  });
  expect(during.entries.some((entry) => entry.outcome === "unknown")).toBe(
    true,
  );
  log.intercept = undefined;
  release();
  const after = await store.snapshot(5000);
  expect(after.readPending).toBeUndefined();
  expect(after.activeLifecycleIds).toHaveLength(1);
  finish("unknown", "OPERATION_OUTCOME_UNKNOWN", 1);
});

it.each([
  "runtime_integrity",
  "executable_integrity",
  "future_reason",
  "/outside token=PRIVATE-CANARY",
])(
  "retains native refusal %s from validated wire in the durable V2 journal",
  async (reason) => {
    const { store, log } = setup();
    const bridge = new ConnectorProcessBridge(
      {
        request: async () =>
          ({
            status: "refused",
            requestId: "start-call",
            context: processContext,
            operationId: "original",
            code: "PROCESS_NATIVE_REFUSED",
            nativeRefusalReason: reason,
          }) as Outcome,
      },
      processOpened,
      processContext,
    );
    const reply = await bridge.start(
      {
        workspaceId: "workspace",
        relativeCwd: ".",
        command: "git status -- PRIVATE-CANARY",
        write: false,
      },
      "original",
      { requestId: "start-call", context: processContext },
    );
    const ref = {
      owner: "computer.process" as const,
      operationId: "original",
      buildId: "build",
      runtimeId: "runtime",
      binding: "requested" as const,
    };
    const recorder = createTotalOperationsRecorder(store);
    const finish = recorder.beginExecution(
      {
        source: "ChatGPT",
        kind: "computer_shell_start",
        target: { command: "git" },
      },
      { operationRef: ref, subjectRef: null },
    );
    const result = operationResult(reply);
    finish(result.outcome, result.code, 1234, reply.nativeRefusalReason);
    await store.flush(5000);
    const snapshot = await store.snapshot(5000);
    expect(snapshot.entries).toEqual([
      expect.objectContaining({
        schema: "farol.operation/2",
        outcome: "refused",
        code: "PROCESS_NATIVE_REFUSED",
        nativeRefusalReason: [
          "runtime_integrity",
          "executable_integrity",
        ].includes(reason)
          ? reason
          : "unclassified",
        operationRef: ref,
        timing: expect.objectContaining({ startedAt: null, endedAt: null }),
        executionFacts: null,
      }),
    ]);
    const bytes = JSON.stringify(log.sent());
    expect(bytes).not.toContain("PRIVATE-CANARY");
    expect(reply).toMatchObject({ status: "refused", retry: "never" });
  },
);

it("sends its counts only when one changed since it was saved", async () => {
  const { store, log } = setup(1);
  const counts = () =>
    log.calls
      .filter(({ method }) => /operation\.log\.(append|flush)/u.test(method))
      .map(({ method, body }) => [
        method.slice("operation.log.".length),
        body.diagnostics?.droppedEntries,
      ]);
  store.record(metadata, "done", null, 1);
  expect(await store.flush(5000)).toBe(true);
  expect(counts()).toEqual([
    ["append", undefined],
    ["flush", undefined],
  ]);
  log.calls.length = 0;
  store.record(metadata, "unknown", null, 2);
  store.record(metadata, "unknown", null, 3);
  expect(await store.flush(5000)).toBe(true);
  store.record(metadata, "done", null, 4);
  expect(await store.shutdown(5000)).toBe(true);
  expect(counts()).toEqual([
    ["append", 1],
    ["flush", undefined],
    ["append", undefined],
    ["flush", undefined],
  ]);
});

it("sends its counts with every lookup, saved ones too", async () => {
  const { store, log } = setup(1);
  const read = {
    workspaceId: "ws",
    relativePath: "note.md",
  } as ComputerReadRequest;
  log.intercept = (method) =>
    method === "operation.log.lookup"
      ? Promise.resolve(answered({ status: "not_retained" }))
      : undefined;
  store.record(metadata, "unknown", null, 1);
  store.record(metadata, "unknown", null, 2);
  expect(await store.flush(5000)).toBe(true);
  await store.lookupReadDiagnostic(
    "07f13182-1414-4e08-b579-f468c6fa2e64",
    read,
  );
  const lookups = log.calls.filter(
    ({ method }) => method === "operation.log.lookup",
  );
  expect(lookups.map(({ body }) => body.diagnostics?.droppedEntries)).toEqual([
    1,
  ]);
});

it("sends counts the log did not save again", async () => {
  const { store, log } = setup(1);
  log.intercept = (method) =>
    method === "operation.log.append"
      ? Promise.resolve(answered({ entries: ["kept"], saved: false }))
      : undefined;
  store.record(metadata, "unknown", null, 1);
  store.record(metadata, "unknown", null, 2);
  await store.flush(5000);
  expect(
    log.calls.find(({ method }) => method === "operation.log.flush")!.body
      .diagnostics,
  ).toMatchObject({ droppedEntries: 1, writeFailures: 1 });
});

it("sends no flush while a batch that another waiter began is in flight", async () => {
  const entered = deferred(),
    release = deferred();
  const { store, log } = setup();
  let attempts = 0;
  log.intercept = (method, body) => {
    if (method !== "operation.log.append" || !body.entries.length)
      return undefined;
    if (++attempts === 1)
      return Promise.reject(new RequestNotSentError("backpressure"));
    entered.resolve();
    return release.promise.then(() => {
      throw new BridgeError("unknown", "transport_closed");
    });
  };
  store.record(metadata, "done", null, 1);
  const waiters = [store.flush(5000), store.flush(5000)];
  await entered.promise;
  await pause(100);
  const flushed = log.calls.filter(
    ({ method }) => method === "operation.log.flush",
  );
  release.resolve();
  expect(flushed).toHaveLength(0);
  expect(await Promise.all(waiters)).toEqual([false, false]);
  expect(attempts).toBe(2);
});

it("keeps a name change until the log accepts it, with what follows it behind", async () => {
  const { store, log } = setup();
  store.setWorkspaceLabels([{ workspaceId: "ws", label: "Docs" }]);
  expect(await store.flush(5000)).toBe(true);
  // The removal's first answer is unknown, its next one not taken.
  const answers = [
    { status: "unknown", code: "OPERATION_LOG_STALLED" },
    { status: "unavailable", code: "handler_backpressure" },
  ];
  log.intercept = (method) => {
    if (method !== "operation.log.labels") return undefined;
    const answer = answers.shift();
    return answer && Promise.resolve(answer as never);
  };
  store.setWorkspaceLabels([]);
  store.record(
    { ...metadata, target: { workspace: "ws", relativePath: "private.md" } },
    "done",
    null,
    1,
  );
  expect(await store.flush(5000)).toBe(true);
  expect(log.calls.slice(-5).map(({ method }) => method)).toEqual([
    "operation.log.labels",
    "operation.log.labels",
    "operation.log.labels",
    "operation.log.append",
    "operation.log.flush",
  ]);
  expect(log.entries.at(-1)!.target).toEqual({
    workspace: "[unknown workspace]",
  });
});

it("answers a failed read with the last good rows and no running operation", async () => {
  const { store, log } = setup();
  store.begin(metadata);
  expect(await store.flush(5000)).toBe(true);
  const good = await store.snapshot(5000);
  expect(good.activeLifecycleIds).toHaveLength(1);
  for (const fail of [
    () =>
      Promise.resolve({
        status: "unavailable",
        code: "handler_backpressure",
      } as never),
    () => Promise.reject(new BridgeError("unknown", "transport_closed")),
  ]) {
    log.intercept = (method) =>
      method === "operation.log.snapshot" ? fail() : undefined;
    const failed = await store.snapshot(5000);
    expect(failed).toMatchObject({
      entries: good.entries,
      readIncomplete: true,
      activeLifecycleIds: [],
    });
    expect(failed.readPending).toBeUndefined();
    // The next answer, an unchanged one included, is complete again.
    log.intercept = undefined;
    const after = await store.snapshot(5000);
    expect(after.readIncomplete).toBeUndefined();
    expect(after.entries).toEqual(good.entries);
    expect(after.activeLifecycleIds).toHaveLength(1);
  }
});

it("keeps a full queue while the core is gone, counts the loss and sends it in order after", async () => {
  const log = fakeOperationsLog();
  let attached = false;
  const store = new OperationsStore(
    () => (attached ? log.link : null),
    () => 1792670400000,
    2,
    undefined,
    5,
  );
  stores.push(store);
  store.record(metadata, "pending", null, 1);
  store.record(metadata, "unknown", null, 2);
  store.record(metadata, "done", null, 3);
  expect(await store.flush(20)).toBe(false);
  expect(log.calls).toEqual([]);
  // Nothing is being read: what waits here is missing from the answer.
  const without = await store.snapshot(10);
  expect(without).toMatchObject({
    readIncomplete: true,
    droppedEntries: 3,
    unrecordedUncertainEntries: 2,
  });
  expect(without.readPending).toBeUndefined();
  attached = true;
  expect(await store.flush(5000)).toBe(true);
  expect(log.sent().map(({ entry }) => entry.outcome)).toEqual([
    "pending",
    "unknown",
  ]);
  expect(await store.snapshot(5000)).toMatchObject({ droppedEntries: 1 });
});

it("finishes the batch in flight before the closing flush of Quit", async () => {
  const { store, log, entered, release } = held("operation.log.append");
  store.record(metadata, "done", null, 1);
  await entered.promise;
  store.record(metadata, "unknown", null, 2);
  const closed = store.shutdown(5000);
  expect(store.shutdown(5000)).toBe(closed);
  release.resolve();
  expect(await closed).toBe(true);
  expect(log.calls.map(({ method }) => method)).toEqual([
    "operation.log.append",
    "operation.log.append",
    "operation.log.flush",
  ]);
  expect(log.calls.at(-1)!.body).toMatchObject({ closing: true });
  // Nothing is admitted once the log is closing.
  store.record(metadata, "done", null, 3);
  expect(await store.flush(20)).toBe(true);
  expect(log.sent()).toHaveLength(2);
});

const read = {
  workspaceId: "workspace",
  relativePath: "note.md",
} as ComputerReadRequest;
const methods = (log: FakeLog) => log.calls.map(({ method }) => method);
const pause = (ms: number) => new Promise((done) => setTimeout(done, ms));

it("joins the one batch in flight before it flushes or looks up, with nothing behind it", async () => {
  const { store, log, entered, release } = held("operation.log.append");
  store.record(metadata, "done", null, 1);
  await entered.promise;
  const flushed = store.flush(5000);
  const looked = store.lookupReadDiagnostic("request", read);
  await pause(50);
  expect(methods(log)).toEqual(["operation.log.append"]);
  release.resolve();
  expect(await flushed).toBe(true);
  await looked;
  expect(methods(log).indexOf("operation.log.lookup")).toBeGreaterThan(0);
  expect(methods(log).at(-1)).not.toBe("operation.log.append");
});

it("does not confirm a flush that joined a batch whose answer was lost", async () => {
  const release = deferred();
  const { store, log } = setup();
  log.intercept = (method) => {
    if (method !== "operation.log.append") return undefined;
    log.intercept = undefined;
    return release.promise.then(() => {
      throw new BridgeError("unknown", "response_timeout");
    });
  };
  store.record(metadata, "done", null, 1);
  await pause(10);
  const flushed = store.flush(5000);
  release.resolve();
  expect(await flushed).toBe(false);
  // What follows the lost batch carries the counts only.
  expect(log.calls.filter(({ body }) => body.entries?.length)).toHaveLength(1);
});

const untakenAnswers = {
  "no room in this process": () => Promise.reject(new RequestNotSentError()),
  "no room for the call in time": () =>
    Promise.reject(new RequestNotSentError("request_deadline_expired")),
  "no handler free": () =>
    Promise.resolve({
      status: "unavailable",
      code: "handler_backpressure",
    } as unknown as Outcome),
};

it.each(Object.entries(untakenAnswers))(
  "tries an append and a flush that were not taken again inside shutdown: %s",
  async (_, answer) => {
    const { store, log } = setup();
    const refused = new Set<string>();
    log.intercept = (method) => {
      if (refused.has(method)) return undefined;
      refused.add(method);
      return answer();
    };
    store.record(metadata, "unknown", null, 1);
    expect(await store.shutdown(1000)).toBe(true);
    expect(methods(log)).toEqual([
      "operation.log.append",
      "operation.log.append",
      "operation.log.flush",
      "operation.log.flush",
    ]);
    expect(log.entries).toHaveLength(1);
  },
);

it("tries a lookup that was not taken again", async () => {
  const { store, log } = setup();
  let refusals = 0;
  log.intercept = (method) => {
    if (method !== "operation.log.lookup") return undefined;
    return refusals++
      ? Promise.resolve(answered({ status: "not_retained" }))
      : untakenAnswers["no room in this process"]();
  };
  expect(await store.lookupReadDiagnostic("request", read)).toEqual({
    status: "not_retained",
  });
  expect(refusals).toBe(2);
});

it("gives up a flush that is never taken at its deadline, and at once without a link", async () => {
  const { store, log } = setup();
  log.intercept = () => untakenAnswers["no handler free"]();
  store.record(metadata, "done", null, 1);
  const started = performance.now();
  expect(await store.flush(100)).toBe(false);
  expect(performance.now() - started).toBeGreaterThanOrEqual(70);
  expect(log.calls.length).toBeGreaterThan(1);
  const attempts = log.calls.length;
  await pause(60);
  // Nothing keeps asking after the deadline beyond the queue's own retry.
  expect(log.calls.length - attempts).toBeLessThan(20);
  const absent = new OperationsStore(() => null);
  absent.record(metadata, "done", null, 1);
  const asked = performance.now();
  expect(await absent.flush(5000)).toBe(false);
  expect(performance.now() - asked).toBeLessThan(1000);
  await absent.shutdown(10);
});

it("keeps every append frame under 32 KiB", async () => {
  const { store, log, release } = held("operation.log.append", 1024);
  const target = { relativePath: "界".repeat(400) };
  for (let i = 0; i < 100; i++)
    store.record({ ...metadata, target }, "done", null, i);
  release.resolve();
  expect(await store.flush(5000)).toBe(true);
  const appends = log.calls.filter(
    ({ method }) => method === "operation.log.append",
  );
  expect(appends.length).toBeGreaterThan(1);
  for (const { body } of appends)
    expect(Buffer.byteLength(JSON.stringify(body))).toBeLessThan(32 * 1024);
  expect(log.sent()).toHaveLength(100);
});
