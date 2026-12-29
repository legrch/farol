import { describe, expect, it, vi } from "vitest";
import {
  answeredResult,
  buildId,
  confirmation,
  op,
  otherOp,
  snapshot,
  workspaceId,
} from "../../../../tests/renderer/adopt-fixture";
import type { ConnectorSetupReceipt } from "../../ipc/configuration/receipt";
import type { ProductConfigurationCommand } from "../../ipc/configuration/contract";
import { ConfigurationRequestOrder } from "./order";
import type { Intent } from "../contract/intent";
import type { Answered, Begin } from "../kit/steps";
import { configurationIntent, createConfigure } from "./configure";
import { createKinds, type KindPorts } from "./kinds";

const applied: Intent = { id: "i", state: "applied", code: null };
const presentBrowser = vi.fn(async () => applied);
const kinds = createKinds({
  presentBrowser,
  snapshot: () => snapshot(),
  patch: () => {},
  signin: { capture: () => null },
} as unknown as KindPorts);

const guide = {
  kind: "computer.guide-folder",
  workspaceId,
  operationId: op,
  buildId,
  generation: 1,
  connectorGeneration: 1,
  folderIds: [workspaceId] as string[],
  credential: "missing",
} as const;

function owner(runCommand = false) {
  const send = vi.fn(
    async (_key: string, _payload: unknown, run: () => Promise<Intent>) =>
      runCommand ? run() : applied,
  );
  const configure = createConfigure({
    api: { configure: vi.fn() },
    snapshot: () => snapshot(),
    patch: vi.fn(),
    order: new ConfigurationRequestOrder(),
    dispatch: { send, release: vi.fn(), stopOver: vi.fn() },
    adoptConfiguration: vi.fn(),
    kinds,
  });
  return { send, configure };
}

/** The intent of a reply to one command, as the table lets its kind add to it. */
function intentOf(
  command: ProductConfigurationCommand,
  outcome: Answered,
): Intent {
  const begin = kinds[command.kind] as
    Begin<ProductConfigurationCommand> | undefined;
  return configurationIntent(
    "i",
    outcome,
    begin?.(command, "i", snapshot()).carries,
  );
}

describe("what is admitted", () => {
  it("keeps a continuation distinct from a standalone guide check when the reply is lost", async () => {
    const { configure } = owner(true);
    expect(await configure(guide, "check")).toMatchObject({
      guideCheckOnly: true,
    });
    for (const continues of ["addition", "removal"] as const) {
      expect(await configure({ ...guide, continues }, continues)).toMatchObject(
        {
          state: "unknown",
          guideCheckOnly: false,
          guideOperationId: op,
        },
      );
    }
  });

  it.each([
    ["an unknown kind", { kind: "nope" }],
    ["an extra field", { kind: "chatgpt.verify", extra: 1 }],
    ["a missing field", { kind: "chatgpt.inspect-chat-account" }],
    [
      "a wrong field type",
      { kind: "chatgpt.inspect-chat-account", operationId: 1 },
    ],
  ])("refuses %s as SETTINGS_INPUT_INVALID", async (_label, value) => {
    const { send, configure } = owner();
    expect(
      await configure(value as unknown as ProductConfigurationCommand, "i"),
    ).toEqual({ id: "i", state: "refused", code: "SETTINGS_INPUT_INVALID" });
    expect(send).not.toHaveBeenCalled();
  });

  it("refuses an observe-sign-in that the window owns", async () => {
    const { send, configure } = owner();
    expect(
      await configure(
        { kind: "chatgpt.observe-sign-in", observationId: op, buildId },
        "i",
      ),
    ).toEqual({
      id: "i",
      state: "refused",
      code: "SIGN_IN_OBSERVATION_WINDOW_OWNED",
    });
    expect(send).not.toHaveBeenCalled();
  });

  it("routes present-browser to the presentation path", async () => {
    const { send, configure } = owner();
    await configure({ kind: "chatgpt.present-browser" }, "i");
    expect(presentBrowser).toHaveBeenCalledTimes(1);
    expect(send).not.toHaveBeenCalled();
  });

  it.each([
    { kind: "chatgpt.open-sign-in" },
    { kind: "chatgpt.open-browser" },
    { kind: "chatgpt.verify" },
    { kind: "connector.verify-app" },
    { kind: "connector.check-health" },
    { kind: "chatgpt.cancel-readonly-task", operationId: op },
    guide,
  ] as const)("dispatches $kind with a parsed copy", async (command) => {
    const { send, configure } = owner();
    await configure(command, "i");
    const payload = send.mock.calls[0]?.[1];
    expect(payload).toEqual(command);
    expect(payload).not.toBe(command);
  });

  it("binds the parsed values, not the caller's later mutation", () => {
    const { send, configure } = owner();
    const value = {
      kind: "chatgpt.cancel-readonly-task" as const,
      operationId: op,
    };
    void configure(value, "i");
    value.operationId = otherOp;
    expect(send.mock.calls[0]?.[1]).toEqual({
      kind: "chatgpt.cancel-readonly-task",
      operationId: op,
    });
  });
});

describe("configurationIntent", () => {
  const attempt = {
    method: "computer.connector.open",
    requestId: confirmation,
    operationId: op,
    outcome: "unknown",
  } as const;
  const receipt: ConnectorSetupReceipt = {
    kind: "connector.save-and-connect",
    operationId: op,
    buildId,
    state: "completed",
    stoppedAt: "complete",
    credentials: "saved",
    connection: "connected",
    code: null,
    externalVerification: "not-proven",
  };

  it("keeps the operation receipt on a failed guide", () => {
    const guideReceipt = {
      operationId: op,
      state: "failed",
      step: "verify",
      leftStopped: true,
      reconnected: false,
      workspaceId,
    };
    expect(
      intentOf(
        guide,
        answeredResult(
          { guide: guideReceipt, error: "WORKSPACE_NOT_FOUND" },
          false,
        ),
      ),
    ).toMatchObject({
      state: "refused",
      guide: guideReceipt,
    });
  });

  it("settles a plain success as applied with no code", () =>
    expect(intentOf({ kind: "chatgpt.verify" }, answeredResult({}))).toEqual({
      id: "i",
      state: "applied",
      code: null,
    }));

  it("carries a Ping's step notes, only from its own check evidence", () => {
    const steps = {
      temporary: "temporary",
      model: "instant",
      personalization: "unavailable",
    } as const;
    const evidence = {
      kind: "connector.connection-check",
      operationId: op,
      receiptSha256: "a".repeat(64),
      retained: false,
      steps,
    };
    expect(
      intentOf(
        { kind: "connector.test-connection", operationId: op, taskId: "t" },
        answeredResult({ evidence }),
      ),
    ).toEqual({
      id: "i",
      state: "applied",
      code: null,
      connectionCheck: { steps },
    });
    expect(
      intentOf(
        { kind: "connector.test-connection", operationId: op, taskId: "t" },
        answeredResult({ evidence: { ...evidence, steps: undefined } }),
      ),
    ).toEqual({ id: "i", state: "applied", code: null });
  });

  it("carries the refusal error code", () =>
    expect(
      intentOf({ kind: "chatgpt.verify" }, answeredResult({}, false)),
    ).toEqual({ id: "i", state: "refused", code: "SETTINGS_INPUT_INVALID" }));

  it("carries a deep test's own code and its unknown effect", () =>
    expect(
      intentOf(
        { kind: "chatgpt.run-deep-test", operationId: op, taskId: "t" },
        answeredResult({
          evidence: {
            kind: "chatgpt.deep-test-result",
            operationId: op,
            state: "outcome_unknown",
            code: "CHATGPT_SEND_UNKNOWN",
          },
        }),
      ),
    ).toMatchObject({
      id: "i",
      code: "CHATGPT_SEND_UNKNOWN",
      deepTestRetained: true,
    }));

  it("carries which earlier task's result was read", () =>
    expect(
      intentOf(
        { kind: "chatgpt.recover-task-result" },
        answeredResult({
          evidence: {
            kind: "chatgpt.task-recovery",
            operationId: op,
            taskKind: "readonly",
            state: "outcome_unknown",
            code: null,
            deltaCount: 0,
            observedCharacters: 0,
            attachmentCount: 0,
            totalBytes: 0,
            stagingCleanup: null,
            conversationContinuity: "not_observed",
            redelivered: true,
            deliveryAckRequired: true,
          },
        }),
      ),
    ).toMatchObject({ retainedTask: op }));

  it("carries the connector setup receipt", () =>
    expect(
      intentOf(
        { kind: "chatgpt.verify" },
        answeredResult({ connectorSetup: receipt }),
      ),
    ).toMatchObject({ state: "applied", connectorSetup: receipt }));

  it("keeps an unknown connector setup unknown even when the reply is a refusal", () =>
    expect(
      intentOf(
        { kind: "chatgpt.verify" },
        answeredResult(
          {
            connectorSetup: {
              ...receipt,
              state: "unknown",
              stoppedAt: "connection",
              connection: "unknown",
              code: "SETTINGS_INPUT_INVALID",
              connectorAttempt: attempt,
            },
          },
          false,
        ),
      ).state,
    ).toBe("unknown"));

  it("carries the connector attempt only from a refusal", () => {
    const refused = answeredResult({ connectorAttempt: attempt }, false);
    expect(intentOf({ kind: "chatgpt.verify" }, refused)).toMatchObject({
      connectorAttempt: attempt,
    });
    expect(
      intentOf({ kind: "chatgpt.verify" }, answeredResult({})),
    ).not.toHaveProperty("connectorAttempt");
  });

  const readiness = {
    kind: "chatgpt.readiness",
    state: "authenticated",
    code: null,
  };
  it("carries readiness only for a verification", () => {
    const outcome = answeredResult({ evidence: readiness });
    expect(intentOf({ kind: "chatgpt.verify" }, outcome)).toMatchObject({
      chatGptReadiness: readiness,
    });
    expect(
      intentOf({ kind: "chatgpt.open-browser" }, outcome),
    ).not.toHaveProperty("chatGptReadiness");
  });
});

it("keeps a dismissed dialog silent and a lost write free of retry advice", () => {
  const command = { kind: "support.export" } as const;
  const dismissed = answeredResult(
    { error: "SUPPORT_EXPORT_CANCELLED" },
    false,
  );
  expect(dismissed.effect).toBe("skipped");
  expect(intentOf(command, dismissed)).toEqual({
    id: "i",
    state: "refused",
    code: "SUPPORT_EXPORT_CANCELLED",
    cancelled: true,
  });
  const uncertain = answeredResult(
    {
      error: "SETTINGS_WRITE_FAILED",
      retryAtMillis: "100",
    },
    false,
  );
  expect(intentOf({ kind: "chatgpt.verify" }, uncertain)).toEqual({
    id: "i",
    state: "unknown",
    code: "SETTINGS_WRITE_FAILED",
  });
});
