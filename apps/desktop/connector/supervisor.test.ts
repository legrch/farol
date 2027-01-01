import { expect, it } from "vitest";
import { connectorSupervisor } from "./supervisor";

it("joins health, status and the watch without starting the timers", () => {
  const supervisor = connectorSupervisor({
    configuration: () => null,
    secureMcpConnectorRuntime: () => null,
    desktopGoCore: () => null,
    window: () => null,
    quitInProgress: () => false,
    connectorTaskAdmission: () => false,
    workspaceMutationAdmission: () => false,
    operationsStore: () => {
      throw new Error("Unexpected health check");
    },
    buildId: "build",
    isolatedE2EHome: undefined,
    powerMonitor: () => {
      throw new Error("Unexpected power listener");
    },
  });
  expect(supervisor.captureConnectorHealth()).toBeNull();
  expect(supervisor.captureConnectionStatus()).toBeNull();
  expect(supervisor.connectorTransportWatch.current).toBeNull();
  expect(supervisor.connectorTransportTimer.current).toBeNull();
  expect(supervisor.connectorStatusTimer.current).toBeNull();
});
