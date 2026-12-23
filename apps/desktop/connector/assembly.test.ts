import { describe, expect, it, vi } from "vitest";
import { AuthorityTransitionReservation } from "../host/transition";
import { DesktopAdmission } from "../host/admission";
import { connectorCells } from "../host/state";
import { assembleConnector, type ConnectorAssemblyPorts } from "./assembly";
import { createConnectorCheck } from "./check";
import { createConnectorStart } from "./start";
import { createConnectorStop } from "./stop";
import { createConnectorVerify } from "./verify";

vi.mock("electron", () => ({ app: {}, BrowserWindow: class {}, screen: {} }));
// The real factories, observed: how often each host is built, and from what.
vi.mock("./check", async (original) => {
  const real = await original<typeof import("./check")>();
  return { ...real, createConnectorCheck: vi.fn(real.createConnectorCheck) };
});
vi.mock("./start", async (original) => {
  const real = await original<typeof import("./start")>();
  return { ...real, createConnectorStart: vi.fn(real.createConnectorStart) };
});
vi.mock("./stop", async (original) => {
  const real = await original<typeof import("./stop")>();
  return { ...real, createConnectorStop: vi.fn(real.createConnectorStop) };
});
vi.mock("./verify", async (original) => {
  const real = await original<typeof import("./verify")>();
  return { ...real, createConnectorVerify: vi.fn(real.createConnectorVerify) };
});

function fixture() {
  const state = connectorCells();
  const desktopAdmission = new DesktopAdmission({
    chatGptReadonlyTask: () => false,
    directChatStart: () => false,
    chatGptAttachmentTask: () => false,
    workspaceEdit: () => false,
    computer: () => false,
    codexAgent: () => false,
    hostCheck: () => false,
    connectorStart: () => state.startInFlight.get() !== null,
  });
  const lifecycle = {
    untouched: () => false,
    prepare: async () => {},
    hasUnconfirmedStop: async () => false,
    confirmedOriginalStop: async () => null,
    hasInterruptedShellHistory: async () => false,
    drained: <T>(work: () => Promise<T>) => work(),
    clearReceipt: async () => {},
    confirmReceipt: async (parentOperationId: string, effectId: string) => ({
      parentOperationId,
      effectId,
      readback: "verified-absent",
      digest: "d".repeat(64),
    }),
    beginStop: async () => {},
    waitForStop: async () => {},
    confirmStop: async () => {},
  };
  const createLifecycle = vi.fn(() => lifecycle);
  const installedUpdates = vi.fn(() => ({ resources: vi.fn() }) as never);
  const liveTaskRoutes = vi.fn(() => new Map());
  const authorityTransitions = new AuthorityTransitionReservation();
  const ports: ConnectorAssemblyPorts<typeof lifecycle> = {
    state,
    configuration: () => null,
    desktopGoCore: () => null,
    window: () => null,
    selectedTaskId: () => "",
    chatGptRoute: () => null,
    liveTaskRoutes,
    summaryFenceRecovery: () => null,
    installedUpdates,
    powerMonitor: () => ({ on: vi.fn(), removeListener: vi.fn() }),
    desktopAdmission,
    authorityTransitions,
    buildIdentity: { buildId: "build" },
    directory: "/farol/app",
    runtimeEnvironment: "preview",
    isolatedE2EHome: undefined,
    statePaths: () => ({ secureMcpLaunch: "/farol/launch" }),
    operationsStore: () =>
      ({ begin: async () => null, finish: async () => {} }) as never,
    codexAgentOperationActive: () => false,
    configurationFailure: (error) => ({ ok: false, error }) as never,
    transitionRefusal: () =>
      ({ ok: false, error: "AUTHORITY_CHANGE_IN_PROGRESS" }) as never,
    e2eTunnelClientExecutable: () => undefined,
    verifyTunnelClientExecutable: vi.fn(),
    embeddedBrowserEnabled: () => false,
    chatGptTaskAdmissionReady: () => false,
    showMessageBox: vi.fn(),
    createLifecycle,
  };
  return {
    state,
    desktopAdmission,
    authorityTransitions,
    lifecycle,
    createLifecycle,
    installedUpdates,
    liveTaskRoutes,
    connector: assembleConnector(ports),
  };
}

describe("connector assembly", () => {
  it("builds supervision only and reads no later owner", () => {
    const made = fixture();
    expect(made.connector.connectorTransportWatch.current).toBeDefined();
    for (const build of [
      createConnectorStart,
      createConnectorStop,
      createConnectorCheck,
      createConnectorVerify,
    ])
      expect(build).not.toHaveBeenCalled();
    expect(made.installedUpdates).not.toHaveBeenCalled();
    expect(made.liveTaskRoutes).not.toHaveBeenCalled();
    expect(made.createLifecycle).not.toHaveBeenCalled();
  });

  it("builds start, check and stop once, on first use", () => {
    vi.mocked(createConnectorStart).mockClear();
    vi.mocked(createConnectorCheck).mockClear();
    vi.mocked(createConnectorStop).mockClear();
    const made = fixture();
    expect(made.connector.start()).toBe(made.connector.start());
    expect(made.connector.check()).toBe(made.connector.check());
    expect(made.connector.computerMcpLifecycle()).toBe(made.lifecycle);
    expect(made.connector.computerMcpLifecycle()).toBe(made.lifecycle);
    expect(createConnectorStart).toHaveBeenCalledTimes(1);
    expect(createConnectorCheck).toHaveBeenCalledTimes(1);
    expect(createConnectorStop).toHaveBeenCalledTimes(1);
    expect(made.createLifecycle).toHaveBeenCalledExactlyOnceWith();
    expect(made.installedUpdates).toHaveBeenCalledTimes(1);
  });

  it("publishes the start in flight and its cancellation in the lent cells", async () => {
    const made = fixture();
    let release!: () => void;
    const started = made.connector.start().observeConnectorStart(
      () =>
        new Promise((resolve) => {
          release = () => resolve({ ok: true } as never);
        }),
    );
    expect(made.state.startInFlight.get()).toBeInstanceOf(Promise);
    expect(made.state.startCancellation.get()).toBeInstanceOf(AbortController);
    release();
    await started;
    expect(made.state.startInFlight.get()).toBeNull();
    expect(made.state.startCancellation.get()).toBeNull();
  });

  it("reads admission at the call, not at assembly", () => {
    const made = fixture();
    expect(made.connector.connectionAdmissionInProgress()).toBe(false);
    const admission = made.desktopAdmission.reserveAdmitted("connector-task");
    expect(made.connector.connectionAdmissionInProgress()).toBe(true);
    admission.release();
  });

  it("stops through the live connector owner and refuses without one", async () => {
    const made = fixture();
    await expect(made.connector.stopAndConfirmComputerMcp()).rejects.toThrow(
      "CONNECTOR_STOP_UNCONFIRMED",
    );
  });

  it("answers an app verification through the one verification", async () => {
    vi.mocked(createConnectorVerify).mockClear();
    const made = fixture();
    const first = await made.connector.verifySecureMcpApp();
    await made.connector.verifySecureMcpApp();
    expect(first).toMatchObject({ ok: false });
    expect(createConnectorVerify).toHaveBeenCalledTimes(1);
  });
});
