import type { ConnectorSupervisorPorts } from "../../apps/desktop/connector/supervisor";

// Ports for apps/desktop/connector/supervisor.ts read from one mutable fixture
// object under the names main.ts gives its own state and functions. A test
// changes a field and the next predicate sees it, the way main.ts lends its
// module state. A missing function fails at the call that needs it.
export function connectorHost(
  fixture: Record<string, unknown>,
): ConnectorSupervisorPorts {
  const read =
    <T>(name: string) =>
    () =>
      fixture[name] as T;
  const call =
    (name: string) =>
    (...args: unknown[]) =>
      (fixture[name] as (...values: unknown[]) => unknown)(...args);
  const host = {
    configuration: read("configuration"),
    secureMcpConnectorRuntime: read("secureMcpConnectorRuntime"),
    desktopGoCore: read("desktopGoCore"),
    window: read("window"),
    quitInProgress: read("quitInProgress"),
    installedUpdateAdmission: read("installedUpdateAdmission"),
    connectorTaskAdmission: read("connectorTaskAdmission"),
    connectorTaskAdmissionPurpose: read("connectorTaskAdmissionPurpose"),
    powerMonitor: read("powerMonitor"),
    get buildId() {
      return (fixture.buildIdentity as { buildId: string }).buildId;
    },
    get isolatedE2EHome() {
      return fixture.isolatedE2EHome as string | undefined;
    },
    operationsStore: call("operationsStore"),
  };
  return host as unknown as ConnectorSupervisorPorts;
}
