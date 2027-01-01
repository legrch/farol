import type { ConnectorSupervisorPorts } from "./ports";
import { connectorHealth } from "./health";
import { connectorStatus } from "./view";
import { connectorWatch } from "./watch";

// What the window shows of the one Secure MCP connector: the health
// capture that correlates an observation with its original owner, the passive
// status projection and what drives both. Go supervises and recovers the
// transport; the main process keeps every owner and lends them through the
// ports; nothing here holds authority of its own.

/** The whole supervisor over one set of main-process ports. */
export function connectorSupervisor(host: ConnectorSupervisorPorts) {
  const health = connectorHealth(host);
  const status = connectorStatus(host, health);
  const watch = connectorWatch(host, status);
  return { ...health, ...status, ...watch };
}
