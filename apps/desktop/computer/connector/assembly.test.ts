import { describe, expect, it, vi } from "vitest";
import { connectorCells } from "../../host/state";
import { assembleConnector, type ConnectorAssemblyPorts } from "./assembly";
import { createConnectorCommands } from "./command/command";
import { createConnectorPing } from "./ping";
import { openAdmission } from "../../../../tests/support/desktop-admission";

vi.mock("electron", () => ({ app: {}, BrowserWindow: class {}, screen: {} }));
// The real factories, observed: how often each host is built, and from what.
vi.mock("./ping", async (original) => {
  const real = await original<typeof import("./ping")>();
  return { ...real, createConnectorPing: vi.fn(real.createConnectorPing) };
});
vi.mock("./command/command", async (original) => {
  const real = await original<typeof import("./command/command")>();
  return {
    ...real,
    createConnectorCommands: vi.fn(real.createConnectorCommands),
  };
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
    isolatedE2EHome: undefined,
    operationsStore: () =>
      ({ begin: async () => null, finish: async () => {} }) as never,
    configurationFailure: (error) => ({ ok: false, error }) as never,
    embeddedBrowserEnabled: () => false,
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
    for (const build of [createConnectorCommands, createConnectorPing])
      expect(build).not.toHaveBeenCalled();
  });

  it("builds the commands and Ping once, on first use", () => {
    vi.mocked(createConnectorCommands).mockClear();
    vi.mocked(createConnectorPing).mockClear();
    const made = fixture();
    expect(made.connector.commands()).toBe(made.connector.commands());
    expect(made.connector.ping()).toBe(made.connector.ping());
    expect(createConnectorCommands).toHaveBeenCalledTimes(1);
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
});
