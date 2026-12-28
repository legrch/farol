// What every family of tools registers itself with.
import type { McpServer } from "@modelcontextprotocol/server";
import type { ComputerConnectorExecution } from "../../bridge/wire.ts";
import type { RunTool } from "../call/gate.ts";
import type { GoComputerMcpOptions } from "../call/options.ts";
import type { ComputerBridge, ComputerCall } from "../engine/computer.ts";

export type ToolContext = Readonly<{
  server: McpServer;
  run: RunTool;
  options: GoComputerMcpOptions;
  bridge: ComputerBridge;
  /** Who asks, under the ID of this call. */
  identity: (
    call: ComputerCall,
  ) => ComputerConnectorExecution & { callId: string };
  stopping: () => Promise<boolean>;
}>;
