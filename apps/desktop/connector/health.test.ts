import { describe, expect, it } from "vitest";
import type { ConnectorSupervisorPorts } from "./ports";
import { connectorHealth } from "./health";
import { connectorStatus } from "./view";

function fixture() {
  const binding = Object.freeze({
    buildId: "build",
    profileId: "profile",
    backendGeneration: "backend",
    runtimeId: "runtime",
    connectorGeneration: "9",
  });
  const runtime = {
    state: "ready",
    buildId: "build",
    runtimeGeneration: "tunnel",
    computerGeneration: 7,
    connectorGeneration: 9,
  };
  const settings = {
    revision: 10,
    computer: { generation: 7 },
    connectors: {
      secureMcp: { generation: 9, credential: "stored", runtime },
    },
  };
  const connector = {
    isRunning: () => true,
    hasUnresolvedEffect: () => false,
    getTunnelObservation: () => null,
  };
  const core = {
    backendAvailable: true,
    connection: {},
    currentComputerConnectorBinding: (): typeof binding | undefined => binding,
    computerConnectorOwnerStoppedBinding: (): typeof binding | undefined =>
      undefined,
  };
  const assessment = { connectorUncertain: false, holds: { ordinary: false } };
  const state = {
    configuration: {
      snapshot: () => ({ status: "ready", settings, assessment }),
    } as object | null,
    quitInProgress: false,
    connectorTaskAdmission: false,
    workspaceMutation: false,
  };
  const ports = {
    configuration: () => state.configuration,
    secureMcpConnectorRuntime: () => connector,
    desktopGoCore: () => core,
    window: () => null,
    quitInProgress: () => state.quitInProgress,
    connectorTaskAdmission: () => state.connectorTaskAdmission,
    workspaceMutationAdmission: () => state.workspaceMutation,
    operationsStore: () => ({ record() {} }),
    buildId: "build",
  } as unknown as ConnectorSupervisorPorts;
  const health = connectorHealth(ports);
  return {
    health,
    status: connectorStatus(ports, health),
    assessment,
    runtime,
    state,
  };
}

describe("captures", () => {
  it("captures the running connector for health", () => {
    const f = fixture();
    const health = f.health.captureConnectorHealth();
    expect(health).toMatchObject({
      runtimeGeneration: "tunnel",
      computerGeneration: 7,
      connectorGeneration: 9,
    });
    expect(f.health.connectorHealthCurrent(health!)).toBe(true);
  });

  it("withholds a running sample while Go marks the connector uncertain", () => {
    const f = fixture();
    f.assessment.connectorUncertain = true;
    expect(f.health.captureConnectorHealth()).toBeNull();
  });

  it("withdraws it when the build, generation or owner moved", () => {
    const f = fixture();
    const health = f.health.captureConnectorHealth()!;
    f.runtime.runtimeGeneration = "successor";
    expect(f.health.connectorHealthCurrent(health)).toBe(false);
    f.runtime.buildId = "other-build";
    expect(f.health.captureConnectorHealth()).toBeNull();
    f.runtime.buildId = "build";
    f.state.quitInProgress = true;
    expect(f.health.captureConnectorHealth()).toBeNull();
    f.state.quitInProgress = false;
    f.state.configuration = null;
    expect(f.status.captureConnectionStatus()).toBeNull();
  });
});
