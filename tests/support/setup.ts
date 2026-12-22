import type {
  ConnectorSetupIdentity,
  ConnectorSetupReceipt,
} from "../../src/pkg/product-settings/connector-setup-receipt";

export const identity: ConnectorSetupIdentity = {
  operationId: "465a9d2b-2080-4324-8d68-190efb462e01",
  buildId: "a".repeat(64),
};
export const ok = () => ({ state: "completed", code: null });
export const originalAttempt = () => ({
  method: "computer.connector.open",
  requestId: "original-request",
  operationId: "original-operation",
  outcome: "unknown",
});
export function expected(
  extra: Partial<ConnectorSetupReceipt> = {},
): ConnectorSetupReceipt {
  return {
    kind: "connector.save-and-connect",
    ...identity,
    state: "completed",
    stoppedAt: "complete",
    credentials: "saved",
    connection: "connected",
    code: null,
    externalVerification: "not-proven",
    ...extra,
  };
}
