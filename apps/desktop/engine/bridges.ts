import { randomUUID } from "node:crypto";
import { ChatHistoryBridge } from "./bridge/chat/history.ts";
import { OperationLedgerBridge } from "./bridge/chat/operation.ts";
import { PreparedTaskBridge } from "./bridge/chat/prepared.ts";
import { ReadonlyTaskBridge } from "./bridge/chat/readonly.ts";
import { RetainedConversationBridge } from "./bridge/chat/retained.ts";
import type { Client } from "./bridge/client.ts";
import { ConnectionBridge } from "./bridge/computer/connection.ts";
import { ConnectorHostBridge } from "./bridge/computer/connector.ts";
import { DesktopFactsBridge } from "./bridge/computer/facts.ts";
import { LifetimeBridge } from "./bridge/computer/lifetime.ts";
import { SettingsDocuments } from "./bridge/computer/settings.ts";
import { TunnelBridge } from "./bridge/computer/tunnel.ts";
import { AgentBridge } from "./bridge/task/agents.ts";
import { ClaudeBridge } from "./bridge/computer/claude.ts";
import { CommandBridge } from "./bridge/computer/commands.ts";
import { ModelBridge } from "./bridge/task/model.ts";
import { CodexDiscoveryBridge } from "./bridge/task/discovery.ts";
import { TaskModelPolicyBridge } from "./bridge/task/policy.ts";
import { TaskRegistryBridge } from "./bridge/chat/registry.ts";
import { RecoveryArchiveReader } from "../host/recovery/archive.ts";
import { GoComputerAuthority } from "./authority.ts";

// Each verified pipe owns exactly one set of bridges. The connector reads the
// live session lazily, after the connection has been assembled.
export abstract class CoreBridges {
  protected readonly sessionId = randomUUID();
  protected readonly authority: GoComputerAuthority;
  protected readonly connector: ConnectorHostBridge | undefined;
  // The read-only ChatGPT task, which Go alone reads, holds and sends.
  protected readonly readonlyTasks: ReadonlyTaskBridge;
  protected readonly historyBridge: ChatHistoryBridge;
  protected readonly retiredArchiveReader: RecoveryArchiveReader;
  protected readonly taskModelPolicy: TaskModelPolicyBridge;
  readonly agents: AgentBridge;
  readonly claude: ClaudeBridge;
  readonly commands: CommandBridge;
  readonly model: ModelBridge;
  // Go's search for the local Codex executables.
  readonly codexDiscovery: CodexDiscoveryBridge;
  // Go's settings document: the changes asked of it and the states it shows.
  readonly documents: SettingsDocuments;
  // The live tasks' owner; nothing is touched until it is asked to open.
  readonly liveTasks: TaskRegistryBridge;
  // Go's owner of the one tunnel client, which lives and ends with this core.
  readonly tunnel: TunnelBridge;
  // Go's owner of the connector's starts, stops, resume and supervision.
  readonly connection: ConnectionBridge;
  // Go's owner of the Computer launch root: Stop, drain and receipt.
  readonly lifetime: LifetimeBridge;
  // What only the desktop knows, pushed to Go and held there with this core.
  readonly facts: DesktopFactsBridge;
  // The ledger of one-shot ChatGPT operations; it is recovered once, at start.
  readonly operations: OperationLedgerBridge;
  // The prepared ChatGPT task, which Go alone holds and judges.
  readonly preparedTasks: PreparedTaskBridge;
  // The saved ChatGPT conversation, which Go alone reads and writes.
  readonly retainedConversation: RetainedConversationBridge;

  protected constructor(client: Client, buildId?: string) {
    this.authority = new GoComputerAuthority(client, client.verifiedContext);
    this.documents = new SettingsDocuments(
      client,
      (state) => this.authority.serve(state.served, state.publication),
      buildId,
    );
    this.connector =
      buildId === undefined
        ? undefined
        : new ConnectorHostBridge(
            client,
            client.verifiedContext,
            buildId,
            () => this.connection.session,
          );
    this.readonlyTasks = new ReadonlyTaskBridge(client);
    this.historyBridge = new ChatHistoryBridge(client);
    this.retiredArchiveReader = new RecoveryArchiveReader(
      client,
      client.verifiedContext,
    );
    this.taskModelPolicy = new TaskModelPolicyBridge(client);
    this.agents = new AgentBridge(client);
    this.claude = new ClaudeBridge(client);
    this.commands = new CommandBridge(client);
    this.model = new ModelBridge(client);
    this.codexDiscovery = new CodexDiscoveryBridge(client);
    this.liveTasks = new TaskRegistryBridge(client);
    this.tunnel = new TunnelBridge(client);
    this.connection = new ConnectionBridge(client, this.documents);
    this.lifetime = new LifetimeBridge(client);
    this.facts = new DesktopFactsBridge(client);
    this.operations = new OperationLedgerBridge(client);
    this.preparedTasks = new PreparedTaskBridge(client);
    this.retainedConversation = new RetainedConversationBridge(client);
  }
}
