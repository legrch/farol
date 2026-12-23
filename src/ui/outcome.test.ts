import { describe, expect, it } from "vitest";
import {
  classifyConfigurationResponse,
  configurationEffectOutcome,
  UNCONFIRMED_CONFIGURATION_MESSAGE,
  type ConfigurationTransport,
} from "./outcome";

// A minimal, schema-valid snapshot. Its own contents are not under test here
// — only whether it is carried through applied/refused and withheld on an
// unconfirmed outcome.
const snapshot = {
  status: "error",
  error: "SETTINGS_CORRUPT",
} as const;

describe("classifyConfigurationResponse", () => {
  it("classifies a malformed reply as unconfirmed, never as a refusal", () => {
    const transport: ConfigurationTransport = {
      settled: "fulfilled",
      value: { ok: "not-a-boolean" },
    };

    const outcome = classifyConfigurationResponse(transport);

    expect(outcome).toEqual({
      kind: "unconfirmed",
      reason: "malformed-response",
    });
  });

  it("classifies a rejected transport as unconfirmed with its own reason", () => {
    const transport: ConfigurationTransport = { settled: "rejected" };

    const outcome = classifyConfigurationResponse(transport);

    expect(outcome).toEqual({
      kind: "unconfirmed",
      reason: "transport-rejected",
    });
  });

  it("never states or implies that nothing was applied", () => {
    expect(UNCONFIRMED_CONFIGURATION_MESSAGE).not.toMatch(/nothing/iu);
    expect(UNCONFIRMED_CONFIGURATION_MESSAGE).toMatch(
      /could not be confirmed/iu,
    );
    expect(UNCONFIRMED_CONFIGURATION_MESSAGE).toMatch(
      /already have taken effect/iu,
    );
    expect(UNCONFIRMED_CONFIGURATION_MESSAGE).toMatch(
      /check the current state/iu,
    );
  });

  it("classifies a valid refusal as refused and preserves its exact error code (positive control)", () => {
    const transport: ConfigurationTransport = {
      settled: "fulfilled",
      value: { ok: false, error: "CONNECTOR_STOP_REQUIRED", snapshot },
    };

    const outcome = classifyConfigurationResponse(transport);

    expect(outcome.kind).toBe("refused");
    expect(outcome.kind).not.toBe("unconfirmed");
    if (outcome.kind !== "refused") throw new Error("expected refused");
    expect(outcome.result.ok).toBe(false);
    expect(outcome.result.error).toBe("CONNECTOR_STOP_REQUIRED");
    expect(outcome.result.snapshot).toEqual(snapshot);
  });

  it("classifies a valid success as applied", () => {
    const transport: ConfigurationTransport = {
      settled: "fulfilled",
      value: { ok: true, snapshot },
    };

    const outcome = classifyConfigurationResponse(transport);

    expect(outcome.kind).toBe("applied");
    if (outcome.kind !== "applied") throw new Error("expected applied");
    expect(outcome.result.ok).toBe(true);
    expect(outcome.result.snapshot).toEqual(snapshot);
  });
});

it("distinguishes a settings write with failed readback from a refusal without effects", () => {
  for (const error of [
    "SETTINGS_WRITE_FAILED",
    "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
    "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN",
    "CONNECTOR_STOP_UNCONFIRMED",
    "CONNECTOR_SETUP_STEP_UNCONFIRMED",
    "WORKSPACE_MUTATION_OUTCOME_UNKNOWN",
    "CHATGPT_ACCOUNT_APPROVAL_UNCONFIRMED",
    "SUPPORT_EXPORT_OUTCOME_UNKNOWN",
  ]) {
    const result = classifyConfigurationResponse({
      settled: "fulfilled",
      value: {
        ok: false,
        error,
        snapshot: { status: "error", error: "SETTINGS_READ_FAILED" },
      },
    });
    expect(result.kind).toBe("refused");
    expect(configurationEffectOutcome(result)).toBe("unknown");
  }
  expect(
    configurationEffectOutcome(
      classifyConfigurationResponse({
        settled: "fulfilled",
        value: {
          ok: false,
          error: "SETTINGS_INPUT_INVALID",
          snapshot: { status: "error", error: "SETTINGS_READ_FAILED" },
        },
      }),
    ),
  ).toBe("refused");
});

it("honors nested setup unknown without an outer connector attempt or unknown error", () => {
  const connectorSetup = {
    kind: "connector.save-and-connect",
    operationId: "11111111-1111-4111-8111-111111111111",
    buildId: "a".repeat(64),
    state: "unknown",
    stoppedAt: "connection-admission",
    credentials: "saved",
    connection: "not-started",
    code: "SETTINGS_INPUT_INVALID",
    externalVerification: "not-proven",
  };
  const outcome = classifyConfigurationResponse({
    settled: "fulfilled",
    value: { ok: false, error: connectorSetup.code, snapshot, connectorSetup },
  });
  expect(outcome.kind).toBe("refused");
  expect(configurationEffectOutcome(outcome)).toBe("unknown");
});

it("treats a success that downgrades nested unknown as malformed and unconfirmed", () => {
  const outcome = classifyConfigurationResponse({
    settled: "fulfilled",
    value: {
      ok: true,
      snapshot,
      connectorSetup: {
        kind: "connector.save-and-connect",
        operationId: "11111111-1111-4111-8111-111111111111",
        buildId: "a".repeat(64),
        state: "unknown",
        stoppedAt: "credentials",
        credentials: "unknown",
        connection: "not-started",
        code: "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN",
        externalVerification: "not-proven",
      },
    },
  });
  expect(outcome).toEqual({
    kind: "unconfirmed",
    reason: "malformed-response",
  });
  expect(configurationEffectOutcome(outcome)).toBe("unknown");
});

it("keeps nested uncertainty dominant even for a typed caller that bypasses the wire parser", () => {
  expect(
    configurationEffectOutcome({
      kind: "applied",
      result: {
        ok: true,
        snapshot,
        connectorSetup: {
          kind: "connector.save-and-connect",
          operationId: "11111111-1111-4111-8111-111111111111",
          buildId: "a".repeat(64),
          state: "unknown",
          stoppedAt: "credentials",
          credentials: "unknown",
          connection: "not-started",
          code: "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN",
          externalVerification: "not-proven",
        },
      },
    }),
  ).toBe("unknown");
});

it("keeps the original Go open unknown even when recording its fence is refused", () => {
  const result = classifyConfigurationResponse({
    settled: "fulfilled",
    value: {
      ok: false,
      error: "SETTINGS_INPUT_INVALID",
      snapshot,
      connectorAttempt: {
        method: "computer.connector.open",
        requestId: "44444444-4444-4444-8444-444444444444",
        operationId: "55555555-5555-4555-8555-555555555555",
        outcome: "unknown",
      },
    },
  });
  expect(result.kind).toBe("refused");
  expect(configurationEffectOutcome(result)).toBe("unknown");
});

it.each([
  "CHATGPT_ACCOUNT_UNAVAILABLE",
  "CHATGPT_ACCOUNT_CHANGED",
  "CHATGPT_ACCOUNT_CONFIRMATION_INVALID",
])("keeps known account refusal %s distinct from unknown", (error) => {
  expect(
    configurationEffectOutcome(
      classifyConfigurationResponse({
        settled: "fulfilled",
        value: { ok: false, error, snapshot },
      }),
    ),
  ).toBe("refused");
});
