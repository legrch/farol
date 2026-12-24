import { OperationsStore } from "../operations/store";
import { randomUUID } from "node:crypto";
import { serveStdio } from "@modelcontextprotocol/server/stdio";
import {
  ConnectorMutationBridge,
  connectorSupportsMutations,
} from "../bridge/change";
import {
  ConnectorProcessBridge,
  connectorSupportsProcesses,
} from "../bridge/process";
import { SocketConnectorClient } from "../bridge/connector";
import { loadConnectorLaunch } from "../bridge/connector-launch";
import { ComputerBridge } from "../bridge/computer";
import { ConnectorVerificationBridge } from "../bridge/verification";
import { createGoComputerMcpServer } from "../bridge/mcp";
import {
  selectedCodexReadBridge,
  type SelectedCodexReadBridge,
} from "../bridge/selected";
import { handoffBridge, type HandoffBridge } from "../bridge/handoff";
import { boundedStdio } from "./lines";
import { ConnectorMember } from "./member";

// An answer written and not yet taken by a slow reader is lost at the exit:
// wait until stdout has let go of all of it, for `ms` at most.
function flushed(ms = 1_000): Promise<void> {
  return new Promise((resolve) => {
    const done = () => {
      clearTimeout(timer);
      resolve();
    };
    const timer = setTimeout(done, ms);
    process.stdout.once("error", done);
    process.stdout.write("", done);
  });
}

// Stdio, socket and existing adapter drain mechanics only. This path never
// constructs a workspace helper, authority repository, shell or provider host.
export async function runGoComputerMcp(file: string): Promise<void> {
  const { launch, sha256 } = loadConnectorLaunch(file);
  const client = new SocketConnectorClient(launch.opened.endpoint);
  let mutations: ConnectorMutationBridge | undefined;
  let processes: ConnectorProcessBridge | undefined;
  let codexRead: SelectedCodexReadBridge | undefined;
  let handoff: HandoffBridge | undefined;
  let connectionStatusAvailable = false;
  let diagnosticLookupAvailable = false;
  let removalAvailable = false;
  let member: ConnectorMember | undefined;
  try {
    const identity = await client.connect();
    // Nothing else is served to this connection until it has joined.
    member = await ConnectorMember.join(client, sha256);
    codexRead = selectedCodexReadBridge(client, launch.opened, identity);
    handoff = handoffBridge(client, identity);
    // connect() has validated the actual endpoint handshake. An old backend
    // without this method must not advertise a status tool that cannot work.
    connectionStatusAvailable = identity.capabilities.includes(
      "computer.connector.verification",
    );
    diagnosticLookupAvailable = identity.capabilities.includes(
      "operation.log.lookup",
    );
    removalAvailable = identity.capabilities.includes(
      "computer.workspace.remove",
    );
    if (connectorSupportsMutations(identity)) {
      mutations = new ConnectorMutationBridge(
        client,
        launch.opened,
        client.verifiedContext,
      );
    }
    if (connectorSupportsProcesses(identity)) {
      processes = new ConnectorProcessBridge(
        client,
        launch.opened,
        client.verifiedContext,
      );
    }
  } catch (error) {
    // No module request has been made: a member leaves nothing unresolved.
    await member?.leave({ effectsUnresolved: false }).catch(() => undefined);
    await client.close();
    throw error;
  }
  const bridge = new ComputerBridge(client);
  const verification = new ConnectorVerificationBridge(
    client,
    launch.opened,
    launch.challengeSha256,
  );
  // The same core owns the log; this process reads and writes none of it.
  // A read's start waits this long for its end: one append for each, where
  // there were two.
  const operations = new OperationsStore(
    () => client,
    undefined,
    undefined,
    undefined,
    undefined,
    50,
  );
  await operations.loadWorkspaceLabels();
  let effectOutcomeUnknown = false;
  const handle = serveStdio(
    () =>
      createGoComputerMcpServer(
        bridge,
        launch.opened.execution,
        client.verifiedContext,
        {
          operations,
          refreshWorkspaceLabels: () =>
            operations.loadWorkspaceLabels(100, true),
          workspaceLabel: (workspaceId) =>
            operations.workspaceLabel(workspaceId),
          executionOrigin: {
            buildId: launch.opened.endpoint.binding.buildId,
            runtimeId: launch.opened.endpoint.binding.runtimeId,
            backendGeneration: launch.opened.endpoint.binding.backendGeneration,
          },
          lifecycle: member,
          verification,
          ...(diagnosticLookupAvailable
            ? {
                diagnosticLookup: (
                  requestId: string,
                  workspaceId: string,
                  relativePath: string,
                ) =>
                  operations.lookupReadDiagnostic(requestId, {
                    ...launch.opened.execution,
                    callId: randomUUID(),
                    workspaceId,
                    relativePath,
                  }),
              }
            : {}),
          onEffectUnknown: () => {
            effectOutcomeUnknown = true;
          },
          ...(connectionStatusAvailable
            ? { connectionStatus: verification }
            : {}),
          ...(mutations ? { mutations } : {}),
          ...(mutations && removalAvailable ? { removal: mutations } : {}),
          ...(processes ? { processes } : {}),
          ...(codexRead ? { codexRead } : {}),
          ...(handoff ? { handoff } : {}),
        },
      ),
    {
      // A request too large to read or to answer ends the process: the client
      // sees that.
      transport: boundedStdio(() => requestClose()),
      legacy: "serve",
      onerror: () => {
        process.stderr.write("Farol Go Computer MCP transport failed.\n");
      },
    },
  );
  let closing: Promise<void> | undefined;
  let unsubscribeTerminal: (() => void) | undefined;
  let transportFailed = false;
  const close = (): Promise<void> => {
    if (closing) return closing;
    // Publish the one drain before invoking cleanup ports that may reenter close.
    closing = Promise.resolve().then(async () => {
      const drain = Promise.allSettled([member.waitForHandlers()]);
      // Every call under way is answered before the transport closes, which
      // drops what is not written; an answer goes out a few turns after its
      // handler returns.
      await member.answerHandlers();
      await new Promise((resolve) => setImmediate(resolve));
      const results = [
        ...(await Promise.allSettled([handle.close()])),
        ...(await drain),
      ];
      await operations.shutdown();
      const drained = results.every((result) => result.status === "fulfilled");
      // Leaving is separate from the outcome of earlier effects: unresolved
      // history is kept while this drained process gives up its membership.
      const effectsUnresolved =
        client.hasUnresolvedEffect !== false ||
        effectOutcomeUnknown ||
        (client.terminal?.submittedEffectCount ?? 0) !== 0;
      // A process that cannot leave, its connection gone or its drain
      // unconfirmed, is one that crashed: Go keeps its marker.
      const connected = !client.terminal;
      const left =
        drained &&
        connected &&
        (await member.leave({ effectsUnresolved }).then(
          () => true,
          () => false,
        ));
      await client.close();
      if (client.terminal && client.terminal.reason !== "closed")
        transportFailed = true;
      if (!drained || (connected && !left))
        throw new Error("COMPUTER_MCP_GO_DRAIN_UNCONFIRMED");
      // Only a member that left says that it drained.
      if (!left) return;
      // This settles this adapter, not native Go handlers. The desktop then
      // closes its exact Go owner before confirming the overall connector drain.
      process.stderr.write(
        "FAROL_MCP_GO_DRAIN:" +
          JSON.stringify({ schema: 1, drained: true, effectsUnresolved }) +
          "\n",
      );
    });
    member.closeHandlers();
    unsubscribeTerminal?.();
    unsubscribeTerminal = undefined;
    void closing.then(
      // A settled adapter drain cannot turn unexpected connector EOF into
      // clean lifecycle shutdown or prove native Go work was cancelled.
      async () => {
        await flushed();
        process.exit(transportFailed ? 1 : 0);
      },
      async () => {
        process.stderr.write("Farol Go Computer MCP shutdown unverified.\n");
        await flushed();
        process.exit(1);
      },
    );
    return closing;
  };
  const requestClose = () => {
    void close().catch(() => undefined);
  };
  process.once("SIGINT", requestClose);
  process.once("SIGTERM", requestClose);
  process.stdin.once("end", requestClose);
  // Subscribe only after the handshake, handle and close path are ready. A
  // terminal between setup and subscription is delivered synchronously once.
  const unsubscribe = client.onTerminal((terminal) => {
    if (terminal.reason !== "closed") transportFailed = true;
    requestClose();
  });
  if (closing) unsubscribe();
  else unsubscribeTerminal = unsubscribe;
  // A Stop, or a core that no longer answers, closes the process.
  void member.watch(requestClose);
}
