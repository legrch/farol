import { describe, expect, it, vi } from "vitest";
import { connectorCells } from "../host/state";
import { assembleConnector, type ConnectorAssemblyPorts } from "./assembly";
import { createConnectorCheck } from "./check";
import { createConnectorCommands } from "./command";
import { createConnectorPing } from "./ping";
import { createConnectorVerify } from "./verify";
import { openAdmission } from "../../../tests/support/desktop-admission";

vi.mock("electron", () => ({ app: {}, BrowserWindow: class {}, screen: {} }));
// The real factories, observed: how often each host is built, and from what.
vi.mock("./check", async (original) => {
  const real = await original<typeof import("./check")>();
  return { ...real, createConnectorCheck: vi.fn(real.createConnectorCheck) };
});
vi.mock("./ping", async (original) => {
  const real = await original<typeof import("./ping")>();
  return { ...real, createConnectorPing: vi.fn(real.createConnectorPing) };
});
vi.mock("./command", async (original) => {
  const real = await original<typeof import("./command")>();
  return {
    ...real,
    createConnectorCommands: vi.fn(real.createConnectorCommands),
  };
});
vi.mock("./verify", async (original) => {
  const real = await original<typeof import("./verify")>();
  return { ...real, createConnectorVerify: vi.fn(real.createConnectorVerify) };
});

function fixture() {
  const state = connectorCells();
  const desktopAdmission = openAdmission({
    engineDown: () => false,
  });
  const core: { connection?: object; backendAvailable?: boolean } = {};
  const ports: ConnectorAssemblyPorts = {
    state,
    configuration: () => null,
    desktopGoCore: () => (core.connection ? (core as never) : null),
    window: () => null,
    chatGptRoute: () => null,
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
  };
  return {
    state,
    desktopAdmission,
    core,
    connector: assembleConnector(ports),
  };
}

describe("connector assembly", () => {
  it("builds supervision only and reads no later owner", () => {
    const made = fixture();
    expect(made.connector.connectorTransportWatch.current).toBeNull();
    for (const build of [
      createConnectorCommands,
      createConnectorCheck,
      createConnectorPing,
      createConnectorVerify,
    ])
      expect(build).not.toHaveBeenCalled();
  });

  it("builds the commands, the check and Ping once, on first use", () => {
    vi.mocked(createConnectorCommands).mockClear();
    vi.mocked(createConnectorCheck).mockClear();
    vi.mocked(createConnectorPing).mockClear();
    const made = fixture();
    expect(made.connector.commands()).toBe(made.connector.commands());
    expect(made.connector.check()).toBe(made.connector.check());
    expect(made.connector.ping()).toBe(made.connector.ping());
    expect(createConnectorCommands).toHaveBeenCalledTimes(1);
    expect(createConnectorCheck).toHaveBeenCalledTimes(1);
    expect(createConnectorPing).toHaveBeenCalledTimes(1);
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

  it("answers an app verification through the one verification", async () => {
    vi.mocked(createConnectorVerify).mockClear();
    const made = fixture();
    const first = await made.connector.verifySecureMcpApp();
    await made.connector.verifySecureMcpApp();
    expect(first).toMatchObject({ ok: false });
    expect(createConnectorVerify).toHaveBeenCalledTimes(1);
  });
});
