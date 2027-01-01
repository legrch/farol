import { describe, expect, it, vi } from "vitest";
import { ConnectorSetupReplies } from "../computer/connector/setup";
import { ReadAccountCommands } from "../chat/account/commands";
import { createConfigurationObserved } from "./observed";
import type { ConfigurationObservedPorts } from "./observed";
import { ProductConfigurationResultSchema } from "../ipc/configuration/contract";

function successResult() {
  return ProductConfigurationResultSchema.parse({
    ok: true,
    snapshot: { status: "error", error: "SETTINGS_READ_FAILED" },
  });
}

function failureResult(error: string) {
  return ProductConfigurationResultSchema.parse({
    ok: false,
    error,
    snapshot: { status: "error", error: "SETTINGS_READ_FAILED" },
  });
}

describe("configuration observed", () => {
  function makePorts(overrides: Partial<ConfigurationObservedPorts> = {}) {
    const ports: ConfigurationObservedPorts = {
      configureNewProductRequest: vi.fn(async () => successResult()),
      configurationFailure: vi.fn((error) => failureResult(error)),
      cancelStartupConnectorResume: vi.fn(),
      connectorSetupReplies: new ConnectorSetupReplies(),
      configureSaveAndConnect: vi.fn(async () => successResult()),
      connectorSetupRefusal: vi.fn(async () =>
        failureResult("CONNECTOR_START_FAILED"),
      ),
      directChatStart: () => null,
      goReadonlyConversation: () => null,
      readonlyAccountCommands: new ReadAccountCommands(),
      lostChat: { answer: () => null },
      ...overrides,
    } as unknown as ConfigurationObservedPorts;
    return ports;
  }

  it("delegates unknown input to the new-product request", async () => {
    const configureNewProductRequest = vi.fn(async () => successResult());
    const ports = makePorts({ configureNewProductRequest });
    const observed = createConfigurationObserved(ports);
    await observed.configureProductObserved({ kind: "unknown" });
    expect(configureNewProductRequest).toHaveBeenCalled();
  });

  it("cancels the launch resume before a connector.stop is dispatched", async () => {
    const order: string[] = [];
    const cancelStartupConnectorResume = vi.fn(() => order.push("cancel"));
    const configureNewProductRequest = vi.fn(async () => {
      order.push("dispatch");
      return successResult();
    });
    const ports = makePorts({
      cancelStartupConnectorResume,
      configureNewProductRequest,
    });
    const observed = createConfigurationObserved(ports);
    await observed.configureProductObserved({
      kind: "connector.stop",
    });
    expect(order).toEqual(["cancel", "dispatch"]);
  });

  it("refuses a changed connector setup fingerprint", async () => {
    const configureNewProductRequest = vi.fn(async () => successResult());
    const ports = makePorts({
      configureNewProductRequest,
      connectorSetupRefusal: vi.fn(async () =>
        failureResult("CONNECTOR_SETUP_BINDING_CHANGED"),
      ),
    });
    const observed = createConfigurationObserved(ports);
    const first = await observed.configureProductObserved({
      kind: "connector.save-and-connect",
      revision: 1,
      computerId: "00000000-0000-4000-8000-000000000001",
      operationId: "66666666-6666-4666-8666-666666666666",
      buildId: "a".repeat(64),
      tunnelId: "tunnel",
      runtimeKey: "b".repeat(20),
    });
    const second = await observed.configureProductObserved({
      kind: "connector.save-and-connect",
      revision: 1,
      computerId: "00000000-0000-4000-8000-000000000001",
      operationId: "66666666-6666-4666-8666-666666666666",
      buildId: "a".repeat(64),
      tunnelId: "tunnel-changed",
      runtimeKey: "b".repeat(20),
    });
    expect(first.ok).toBe(true);
    expect(second).toMatchObject({
      ok: false,
      error: "CONNECTOR_SETUP_BINDING_CHANGED",
    });
  });
});
