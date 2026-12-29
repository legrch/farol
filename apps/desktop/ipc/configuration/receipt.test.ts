import assert from "node:assert/strict";
import { describe, it } from "vitest";
import {
  connectorSetupCodes,
  connectorSetupStepResult,
  readConnectorSetupReceipt,
} from "./receipt";
import { expected, ok, originalAttempt } from "../../../../tests/support/setup";

// Pure receipt parsing tests. No Electron, credential store, native start,
// profile or actual connector is invoked. Integration and live proof are separate.
describe("closed step and receipt parsing", () => {
  const uncertainCodes = new Set([
    "SETTINGS_WRITE_FAILED",
    "CONNECTOR_STOP_UNCONFIRMED",
    "CONNECTOR_EARLIER_CLIENT_ENDING",
    "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN",
    "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
    "CONNECTOR_APP_VERIFICATION_OUTCOME_UNKNOWN",
    "CONNECTOR_SETUP_STEP_UNCONFIRMED",
  ]);
  for (const code of connectorSetupCodes) {
    it(`classifies ${code} without weakening uncertainty`, () => {
      assert.deepEqual(connectorSetupStepResult({ state: "refused", code }), {
        state: uncertainCodes.has(code) ? "unknown" : "refused",
        code,
      });
      assert.deepEqual(connectorSetupStepResult({ state: "unknown", code }), {
        state: "unknown",
        code,
      });
    });
  }
  it("does not execute accessors while parsing", () => {
    let invoked = false;
    const hostile = {
      get state() {
        invoked = true;
        throw new Error("secret");
      },
      code: null,
    };
    assert.equal(connectorSetupStepResult(hostile).state, "unknown");
    assert.equal(invoked, false);
    assert.equal(
      readConnectorSetupReceipt({
        ...expected(),
        get credentials() {
          invoked = true;
          return "saved";
        },
      }),
      null,
    );
    assert.equal(invoked, false);
  });
  it("refuses symbols, non-enumerable fields and null/extra attempt fields", () => {
    const symbol = { ...ok(), [Symbol("secret")]: "hidden" };
    assert.equal(connectorSetupStepResult(symbol).state, "unknown");
    const hidden = Object.defineProperty(ok(), "secret", { value: "private" });
    assert.equal(connectorSetupStepResult(hidden).state, "unknown");
    assert.equal(
      readConnectorSetupReceipt({ ...expected(), connectorAttempt: undefined }),
      null,
    );
  });
  it("never coerces a receipt fact object into text", () => {
    let coerced = false;
    const value = {
      ...expected(),
      credentials: {
        toString() {
          coerced = true;
          return "saved";
        },
      },
    };
    assert.equal(readConnectorSetupReceipt(value), null);
    assert.equal(coerced, false);
  });
  it("accepts plain null-prototype records and clones them", () => {
    const value = Object.assign(Object.create(null), expected());
    const parsed = readConnectorSetupReceipt(value);
    assert.deepEqual(parsed, expected());
    value.connection = "unknown";
    assert.equal(parsed?.connection, "connected");
  });
  it("rejects every missing required receipt field", () => {
    for (const key of Object.keys(expected())) {
      const value = { ...expected() } as Record<string, unknown>;
      delete value[key];
      assert.equal(readConnectorSetupReceipt(value), null, key);
    }
  });
  it("rejects receipt secrets, invalid identity and fake external proof", () => {
    for (const extra of [
      { runtimeKey: "secret" },
      { source: { key: "secret" } },
      { operationId: "" },
      { operationId: "not-an-id" },
      { buildId: "not-a-digest" },
      { externalVerification: "verified" },
      { kind: "connector.runtime" },
    ])
      assert.equal(
        readConnectorSetupReceipt({ ...expected(), ...extra }),
        null,
      );
  });
  it("accepts two unknown steps only for a lost setup reply", () => {
    const lost = {
      ...expected(),
      state: "unknown",
      stoppedAt: "credentials",
      credentials: "unknown",
      connection: "unknown",
      code: "CONNECTOR_SETUP_STEP_UNCONFIRMED",
    };
    assert.deepEqual(readConnectorSetupReceipt(lost), lost);
    for (const extra of [
      { stoppedAt: "connection" },
      { credentials: "saved" },
      { code: "CONNECTOR_CREDENTIAL_OUTCOME_UNKNOWN" },
      { connectorAttempt: originalAttempt() },
    ])
      assert.equal(readConnectorSetupReceipt({ ...lost, ...extra }), null);
  });
  it("validates all stage/state/fact combinations rather than fixing them up", () => {
    let accepted = 0;
    const facts = ["not-started", "saved", "refused", "unknown"];
    const connections = ["not-started", "connected", "refused", "unknown"];
    for (const stoppedAt of [
      "credential-admission",
      "credentials",
      "connection-admission",
      "connection",
      "complete",
    ]) {
      for (const state of ["completed", "refused", "unknown"]) {
        for (const credentials of facts)
          for (const connection of connections) {
            const value = {
              ...expected(),
              stoppedAt,
              state,
              credentials,
              connection,
              code: state === "completed" ? null : "CONNECTOR_START_FAILED",
            };
            const success =
              state === "completed" &&
              stoppedAt === "complete" &&
              credentials === "saved" &&
              connection === "connected";
            const terminal =
              state !== "completed" &&
              ((stoppedAt === "credential-admission" &&
                credentials === "not-started" &&
                connection === "not-started") ||
                (stoppedAt === "credentials" &&
                  credentials === state &&
                  connection === "not-started") ||
                (stoppedAt === "connection-admission" &&
                  credentials === "saved" &&
                  connection === "not-started") ||
                (stoppedAt === "connection" &&
                  credentials === "saved" &&
                  connection === state));
            const parsed = readConnectorSetupReceipt(value);
            assert.equal(
              parsed !== null,
              success || terminal,
              JSON.stringify(value),
            );
            if (parsed) accepted++;
          }
      }
    }
    assert.equal(accepted, 9);
  });
  it("cannot relabel a known UNKNOWN code or original Go UNKNOWN as refused", () => {
    const value = expected({
      state: "refused",
      stoppedAt: "connection",
      connection: "refused",
      code: "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN",
    });
    assert.equal(readConnectorSetupReceipt(value), null);
    assert.equal(
      readConnectorSetupReceipt({
        ...value,
        code: "CONNECTOR_START_FAILED",
        connectorAttempt: originalAttempt(),
      }),
      null,
    );
  });
});
