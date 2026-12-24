import { describe, expect, it } from "vitest";
import {
  connectorSetupStepResult,
  readConnectorSetupIdentity,
  readConnectorSetupReceipt,
} from "./connector-setup-receipt";

const identity = {
  operationId: "00000000-0000-4000-8000-000000000001",
  buildId: "a".repeat(64),
};
const receipt = {
  kind: "connector.save-and-connect",
  ...identity,
  state: "completed",
  stoppedAt: "complete",
  credentials: "saved",
  connection: "connected",
  code: null,
  externalVerification: "not-proven",
};
const unconfirmed = {
  state: "unknown",
  code: "CONNECTOR_SETUP_STEP_UNCONFIRMED",
};

describe("connector setup receipt", () => {
  it("never reads an uncertain code as a refusal", () => {
    expect(
      connectorSetupStepResult({
        state: "refused",
        code: "SETTINGS_WRITE_FAILED",
      }).state,
    ).toBe("unknown");
  });

  it("replaces a malformed reply by an unknown outcome", () => {
    let reads = 0;
    for (const value of [
      null,
      { state: "completed", code: null, secret: "x" },
      { state: "refused", code: "OTHER" },
      {
        state: "completed",
        get code() {
          reads++;
          return null;
        },
      },
    ])
      expect(connectorSetupStepResult(value)).toEqual(unconfirmed);
    expect(reads).toBe(0);
  });

  it("takes only an exact request identity", () => {
    expect(readConnectorSetupIdentity(identity)).toEqual(identity);
    expect(readConnectorSetupIdentity({ ...identity, extra: 1 })).toBeNull();
  });

  it("refuses a receipt whose stages contradict its state", () => {
    expect(readConnectorSetupReceipt(receipt)).toEqual(receipt);
    for (const change of [
      { connection: "unknown" },
      { state: "refused", code: "CONNECTOR_START_FAILED" },
      { stoppedAt: "credentials" },
      { token: "x" },
    ])
      expect(readConnectorSetupReceipt({ ...receipt, ...change })).toBeNull();
  });
});
