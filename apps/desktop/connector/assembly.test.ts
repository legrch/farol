import { describe, expect, it, vi } from "vitest";
import { connectorCells } from "../host/state";
import { assembleConnector, type ConnectorAssemblyPorts } from "./assembly";
import { createConnectorCheck } from "./check";
import { createConnectorCommands } from "./command";
import { createConnectorStop } from "./stop";
import { createConnectorVerify } from "./verify";
import { openAdmission } from "../../../tests/support/desktop-admission";

vi.mock("electron", () => ({ app: {}, BrowserWindow: class {}, screen: {} }));
// The real factories, observed: how often each host is built, and from what.
vi.mock("./check", async (original) => {
  const real = await original<typeof import("./check")>();
  return { ...real, createConnectorCheck: vi.fn(real.createConnectorCheck) };
});
vi.mock("./command", async (original) => {
  const real = await original<typeof import("./command")>();
  return {
    ...real,
    createConnectorCommands: vi.fn(real.createConnectorCommands),
  };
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
  const desktopAdmission = openAdmission({
    chatGptReadonlyTask: () => false,
    directChatStart: () => false,
    chatGptAttachmentTask: () => false,
    workspaceEdit: () => false,
    codexAgent: () => false,
    hostCheck: () => false,
    connectorStart: () => state.startInFlight.get() !== null,
  });
  const core: { connection?: object; backendAvailable?: boolean } = {};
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
  const liveTaskRoutes = vi.fn(() => new Map());
  const ports: ConnectorAssemblyPorts<typeof lifecycle> = {
    state,
    configuration: () => null,
    desktopGoCore: () => (core.connection ? (core as never) : null),
    window: () => null,
    selectedTaskId: () => "",
    chatGptRoute: () => null,
    liveTaskRoutes,
    powerMonitor: () => ({ on: vi.fn(), removeListener: vi.fn() }),
    desktopAdmission,
    buildIdentity: { buildId: "build" },
    runtimeEnvironment: "preview",
    isolatedE2EHome: undefined,
    operationsStore: () =>
      ({ begin: async () => null, finish: async () => {} }) as never,
    configurationFailure: (error) => ({ ok: false, error }) as never,
    embeddedBrowserEnabled: () => false,
    chatGptTaskAdmissionReady: () => false,
    showMessageBox: vi.fn(),
    createLifecycle,
  };
  return {
    state,
    desktopAdmission,
    core,
    lifecycle,
    createLifecycle,
    liveTaskRoutes,
    connector: assembleConnector(ports),
  };
}

describe("connector assembly", () => {
  it("builds supervision only and reads no later owner", () => {
    const made = fixture();
    expect(made.connector.connectorTransportWatch.current).toBeNull();
    for (const build of [
      createConnectorCommands,
      createConnectorStop,
      createConnectorCheck,
      createConnectorVerify,
    ])
      expect(build).not.toHaveBeenCalled();
    expect(made.liveTaskRoutes).not.toHaveBeenCalled();
    expect(made.createLifecycle).not.toHaveBeenCalled();
  });

  it("builds the commands, check and stop once, on first use", () => {
    vi.mocked(createConnectorCommands).mockClear();
    vi.mocked(createConnectorCheck).mockClear();
    vi.mocked(createConnectorStop).mockClear();
    const made = fixture();
    expect(made.connector.commands()).toBe(made.connector.commands());
    expect(made.connector.check()).toBe(made.connector.check());
    expect(made.connector.computerMcpLifecycle()).toBe(made.lifecycle);
    expect(made.connector.computerMcpLifecycle()).toBe(made.lifecycle);
    expect(createConnectorCommands).toHaveBeenCalledTimes(1);
    expect(createConnectorCheck).toHaveBeenCalledTimes(1);
    expect(createConnectorStop).toHaveBeenCalledTimes(1);
    expect(made.createLifecycle).toHaveBeenCalledExactlyOnceWith();
  });

  it("publishes the start in flight in the lent cell", async () => {
    const made = fixture();
    let release!: () => void;
    made.core.connection = {
      start: () =>
        new Promise((resolve) => {
          release = () => resolve({ status: "refused" });
        }),
    };
    const started = made.connector.commands().start(false);
    await vi.waitFor(() =>
      expect(made.state.startInFlight.get()).not.toBeNull(),
    );
    release();
    await started;
    expect(made.state.startInFlight.get()).toBeNull();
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
