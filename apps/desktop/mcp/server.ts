// The connector's MCP server: the context its tools share, and the tools in the
// order in which the model sees them.
import { McpServer } from "@modelcontextprotocol/server";
import {
  type Context,
  type ComputerConnectorExecution,
} from "../bridge/wire.ts";
import { trustedSnapshot } from "./answer/snapshot.ts";
import { callGate } from "./call/gate.ts";
import { stoppingOf } from "./call/lifecycle.ts";
import type { GoComputerMcpOptions } from "./call/options.ts";
import type { ComputerBridge } from "./engine/computer.ts";
import { registerCodexTool } from "./tools/codex.ts";
import { registerCommandTools } from "./tools/commands.ts";
import type { ToolContext } from "./tools/context.ts";
import { registerDiagnosticTool } from "./tools/diagnostic.ts";
import { registerEditTools } from "./tools/edits.ts";
import {
  registerDiscoveryTools,
  registerReadTools,
  registerSearchTool,
} from "./tools/reads.ts";
import { registerTaskRequestTools } from "./tools/requests.ts";
import { registerStatusTool } from "./tools/status.ts";
import { registerTaskReadTools } from "./tools/tasks.ts";
import { registerVerificationTools } from "./tools/verification.ts";

export function createGoComputerMcpServer(
  bridge: ComputerBridge,
  binding: ComputerConnectorExecution,
  context: Context,
  options: GoComputerMcpOptions,
): McpServer {
  const execution = trustedSnapshot("ComputerConnectorExecution", binding);
  const selectedContext = trustedSnapshot("Context", context);
  const server = new McpServer({
    name: "farol-computer",
    version: "0.1.0-preview.0",
  });
  const stopping = stoppingOf(options?.lifecycle);
  const run = callGate(options, selectedContext, stopping);
  const tools: ToolContext = {
    server,
    run,
    options,
    bridge,
    identity: (call) => ({ ...execution, callId: call.requestId }),
    stopping,
  };
  registerStatusTool(tools);
  registerVerificationTools(tools);
  registerEditTools(tools);
  registerCommandTools(tools);
  registerCodexTool(tools);
  registerTaskReadTools(tools);
  registerTaskRequestTools(tools);
  registerDiscoveryTools(tools);
  registerReadTools(tools);
  registerDiagnosticTool(tools);
  registerSearchTool(tools);
  return server;
}
