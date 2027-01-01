import { afterEach, describe, expect, it, vi } from "vitest";
import { channels } from "../../ipc/channels";
import type { ConnectorSupervisorPorts } from "./ports";
import { connectorHealth } from "./health";
import { connectorStatus } from "./view";

// A fixture that stands in for main-process state: a ready
// Settings snapshot, a running helper and an admitted Go binding of one build.
// Every port reads the fixture when it is called, so a test changes one field
// and the next predicate sees it. No process, tunnel, timer or provider runs.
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
  const observed = { state: "recent_transport" };
  const connector = {
    isRunning: () => true,
    hasUnresolvedEffect: () => false,
    getTunnelObservation: () => null,
    observeHealth: vi.fn(async () => ({
      runtimeGeneration: "tunnel",
      expectedInstanceId: "instance",
      snapshot: { polls: "1" },
    })),
  };
  const connection = {
    seen: undefined as { starting?: boolean; running?: boolean } | undefined,
  };
  const core = {
    backendAvailable: true,
    connection,
    currentComputerConnectorBinding: (): typeof binding | undefined => binding,
    computerConnectorOwnerStoppedBinding: (): typeof binding | undefined =>
      undefined,
    observeComputerConnectorHealth: vi.fn(async () => observed),
    observeComputerConnectorOwnerStoppedHealth: vi.fn(async () => ({
      binding,
      expectedInstanceId: "runtime",
      state: "stopped",
      reason: "owner_stopped",
      localReady: false,
      observedAtMillis: String(Date.now()),
      validUntilMillis: String(Date.now() + 45_000),
    })),
  };
  const sent: unknown[][] = [];
  const assessment = { connectorUncertain: false, holds: { ordinary: false } };
  const state = {
    configuration: {
      snapshot: () => ({ status: "ready", settings, assessment }),
    } as object | null,
    window: {
      destroyed: false,
      isDestroyed() {
        return this.destroyed;
      },
      webContents: { send: (...values: unknown[]) => sent.push(values) },
    },
    quitInProgress: false,
    connectorTaskAdmission: false,
    workspaceMutation: false,
  };
  const ports = {
    configuration: () => state.configuration,
    secureMcpConnectorRuntime: () => connector,
    desktopGoCore: () => core,
    window: () => state.window,
    quitInProgress: () => state.quitInProgress,
    connectorTaskAdmission: () => state.connectorTaskAdmission,
    workspaceMutationAdmission: () => state.workspaceMutation,
    operationsStore: () => ({ record() {} }),
    buildId: "build",
  } as unknown as ConnectorSupervisorPorts;
  const status = connectorStatus(ports, connectorHealth(ports));
  return {
    status,
    assessment,
    state,
    settings,
    connector,
    core,
    connection,
    sent,
    binding,
  };
}

afterEach(() => {
  vi.restoreAllMocks();
});

describe("connection admission", () => {
  it("counts a connector admission", () => {
    const f = fixture();
    expect(f.status.connectionAdmissionInProgress()).toBe(false);
    f.state.connectorTaskAdmission = true;
    expect(f.status.connectionAdmissionInProgress()).toBe(true);
    expect(f.status.captureConnectionStatus()).toBeNull();
    f.state.connectorTaskAdmission = false;
    expect(f.status.captureConnectionStatus()?.kind).toBe("running");
  });

  it("counts a start Go shows, of a core that still answers", () => {
    const f = fixture();
    f.connection.seen = { starting: true };
    expect(f.status.connectionAdmissionInProgress()).toBe(true);
    f.core.backendAvailable = false;
    expect(f.status.connectionAdmissionInProgress()).toBe(false);
  });
});

// What Go shows once the owner's Stop closed the last session: no current
// binding, the stopped one, no helper and no recorded runtime.
function stoppedByOwner() {
  const f = fixture();
  f.core.currentComputerConnectorBinding = () => undefined;
  f.core.computerConnectorOwnerStoppedBinding = () => f.binding;
  f.connector.isRunning = () => false;
  (f.settings.connectors.secureMcp as { runtime: unknown }).runtime = null;
  return f;
}

describe("the owner's Stop", () => {
  it("is shown in the words of Go's stopped observation", async () => {
    const f = stoppedByOwner();
    await f.status.connectorConnection.sample();
    expect(
      f.core.observeComputerConnectorOwnerStoppedHealth,
    ).toHaveBeenCalledWith(f.binding);
    expect(f.core.observeComputerConnectorHealth).not.toHaveBeenCalled();
    expect(f.status.currentConnectionStatus()).toMatchObject({
      state: "stopped",
      label: "Stopped by owner",
      attention: false,
      detail:
        "Connector stopped by owner. Polling history is not included in this stopped observation.",
      delivery:
        "Response upload history is not included in this stopped observation. External attachment has not been confirmed.",
    });
  });

  it("is withdrawn with the session Go shows", async () => {
    const f = stoppedByOwner();
    await f.status.connectorConnection.sample();
    expect(f.status.currentConnectionStatus().state).toBe("stopped");
    f.core.computerConnectorOwnerStoppedBinding = () => undefined;
    expect(f.status.currentConnectionStatus().state).toBe("unobserved");
  });

  it.each<[string, (f: ReturnType<typeof fixture>) => void]>([
    ["a workspace change", (f) => (f.state.workspaceMutation = true)],
    ["a connector command", (f) => (f.state.connectorTaskAdmission = true)],
    ["a quit", (f) => (f.state.quitInProgress = true)],
    ["a new key", (f) => (f.settings.connectors.secureMcp.generation = 10)],
    [
      "an unsettled Computer change",
      (f) => (f.assessment.holds.ordinary = true),
    ],
    ["a running helper", (f) => (f.connector.isRunning = () => true)],
    [
      "an unresolved effect",
      (f) => (f.connector.hasUnresolvedEffect = () => true),
    ],
    ["settings that are gone", (f) => (f.state.configuration = null)],
  ])("is not shown over %s", (_name, moved) => {
    const f = stoppedByOwner();
    expect(f.status.captureConnectionStatus()?.kind).toBe("owner-stopped");
    moved(f);
    expect(f.status.captureConnectionStatus()).toBeNull();
  });
});

describe("connection status", () => {
  it("observes health through the helper and the original Go owner", async () => {
    const f = fixture();
    await f.status.connectorConnection.sample();
    expect(f.connector.observeHealth).toHaveBeenCalledTimes(1);
    expect(f.core.observeComputerConnectorHealth).toHaveBeenCalledWith(
      "instance",
      { polls: "1" },
    );
  });

  it("does not ask Go about a helper sample of another runtime generation", async () => {
    const f = fixture();
    f.connector.observeHealth.mockResolvedValue({
      runtimeGeneration: "successor",
      expectedInstanceId: "instance",
      snapshot: { polls: "1" },
    });
    await f.status.connectorConnection.sample();
    expect(f.core.observeComputerConnectorHealth).not.toHaveBeenCalled();
  });

  it("publishes one revisioned view per change to a live window", () => {
    const f = fixture();
    const first = f.status.currentConnectionStatus();
    expect(first.revision).toBe(1);
    expect(f.sent).toEqual([[channels.connectionStatus, first]]);
    expect(f.status.currentConnectionStatus()).toBe(first);
    expect(f.sent).toHaveLength(1);
  });

  it("retains the view without sending to a destroyed window", () => {
    const f = fixture();
    f.state.window.destroyed = true;
    expect(f.status.currentConnectionStatus().revision).toBe(1);
    expect(f.sent).toHaveLength(0);
  });
});
