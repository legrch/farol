// Registers a family of the connector's tools on a stand-in server, with a gate
// that only records what it was asked and runs the operation once. No SDK, engine
// or log: those are the server's and the gate's tests.
import type { McpServer } from "@modelcontextprotocol/server";
import type { RunTool } from "../../apps/desktop/mcp/call/gate.ts";
import type { GoComputerMcpOptions } from "../../apps/desktop/mcp/call/options.ts";
import type { ComputerBridge } from "../../apps/desktop/mcp/engine/computer.ts";
import type { ToolContext } from "../../apps/desktop/mcp/tools/context.ts";

export const benchCall = {
  requestId: "request",
  context: { profileId: "profile", backendGeneration: "backend" },
};

type Handler = (input: object, ctx: object) => Promise<unknown>;

export function toolBench(
  options: GoComputerMcpOptions,
  bridge: Partial<ComputerBridge> = {},
) {
  const tools = new Map<
    string,
    { config: { description: string }; handler: Handler }
  >();
  const runs: unknown[][] = [];
  const run: RunTool = async (metadata, _signal, operation, ...rest) => {
    runs.push([metadata, ...rest]);
    return {
      content: [],
      structuredContent: { ...(await operation(benchCall, false)) },
    };
  };
  const context: ToolContext = {
    server: {
      registerTool: (
        name: string,
        config: { description: string },
        handler: Handler,
      ) => void tools.set(name, { config, handler }),
    } as unknown as McpServer,
    run,
    options,
    bridge: bridge as ComputerBridge,
    identity: (call) => ({
      ownerId: "owner",
      sessionId: "session",
      taskId: "task",
      taskEpoch: "1",
      participantId: "participant",
      turnId: "turn",
      generation: "1",
      callId: call.requestId,
    }),
    stopping: async () => false,
  };
  return {
    context,
    names: () => [...tools.keys()],
    described: (name: string) => tools.get(name)!.config.description,
    runs,
    async call(name: string, input: object) {
      const result = await tools.get(name)!.handler(input, {
        mcpReq: { signal: new AbortController().signal },
      });
      return (result as { structuredContent: Record<string, unknown> })
        .structuredContent;
    },
  };
}
