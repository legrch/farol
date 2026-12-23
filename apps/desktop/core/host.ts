import type { OperationsLink } from "../operations/store.ts";
import { randomUUID } from "node:crypto";
import { isDeepStrictEqual } from "node:util";
import { AttestedCore } from "../bridge/attested.ts";
import {
  desktopCoreExpectation,
  readDesktopCoreDeclaration,
} from "../bridge/artifact.ts";
import {
  BridgeError,
  CHILD_END_MS,
  copyNativeCodexReadLaunch,
  type BackendLifecycleObservation,
  type Client,
  type NativeCodexReadSelection,
} from "../bridge/client.ts";
import { ComputerBridge } from "../bridge/computer.ts";
import { SelfTestManager } from "../bridge/manager.ts";
import { SelfTestObserver } from "../bridge/observer.ts";
import type { SelfTestSelection } from "../bridge/diagnostic.ts";
import { ConnectorHostBridge } from "../bridge/connector-host.ts";
import { BrowserPump, type BrowserDriver } from "../bridge/browser.ts";
import { ChatBridge } from "../bridge/chat.ts";
import { ChatHistoryBridge } from "../bridge/history.ts";
import { RecoveryArchiveReader } from "../recovery/archive.ts";
import { ChatComputerBridge } from "../bridge/workspace.ts";
import { ReadIntentBridge } from "../bridge/intent.ts";
import { SettingsDeliveryBridge } from "../bridge/delivery.ts";
import { TaskModelPolicyBridge } from "../bridge/policy.ts";
import { TaskModelCatalogueBridge } from "../bridge/catalogue.ts";
import { TaskRegistryBridge } from "../bridge/registry.ts";
import { UpdateChannel } from "../bridge/channel.ts";
import { OperationLedgerBridge } from "../bridge/operation.ts";
import { PreparedTaskBridge } from "../bridge/prepared.ts";
import { RetainedConversationBridge } from "../bridge/retained.ts";
import { RouteTurnBridge, type RouteTurnCallbacks } from "../bridge/route.ts";
import {
  ContextSessionBridge,
  type ContextSessionCallbacks,
} from "../bridge/session.ts";
import type { TaskSelectionRequest } from "../../../src/pkg/owner-config/contract";
import { SettingsDocuments, SettingsPolicyBridge } from "../bridge/settings.ts";
import { TunnelBridge } from "../bridge/tunnel.ts";
import {
  type Context,
  type CoreRetirementAcknowledged,
  type ChatComputerAdmissionResponse,
  type ChatReadIntentPromote,
  type ChatReadIntentResolve,
  type ChatReadIntentAccountApprove,
  type ChatReadIntentAccountRevoke,
  type SettingsStorePending,
  type ComputerConnectorBinding,
  type ComputerStopAdmitRequest,
  type ComputerStopAdvanceRequest,
  type ComputerCheckClaimRequest,
  type ComputerCheckPrepareRequest,
  type ComputerCheckAdvanceRequest,
} from "../bridge/wire.ts";
import { qualifyProfileLaunch } from "../bridge/profile.ts";
import { openNativeProfileStorage } from "../bridge/storage.ts";
import {
  CORE_QUALIFICATION_BUDGET_MS,
  verifyCoreResources,
} from "../bridge/core-resources.ts";
import { bindShellSupportDeclaration } from "../bridge/support.ts";
import { attestShellRuntime } from "../bridge/shell-runtime.ts";
import type { QualificationObserver } from "../bridge/metrics.ts";
import { encodeShellLaunch } from "../bridge/shell.ts";
import { GoComputerAuthority } from "./authority.ts";
import { ContinuityStatusBridge } from "../bridge/continuity.ts";
import { OriginalStopBridge } from "../bridge/stop.ts";
import { ConnectionCheckBridge } from "../bridge/check.ts";
import { acceptRetirementAck, acceptRetirementPrepared } from "./retirement.ts";
import {
  confirmFreshDrained,
  confirmFreshTerminal,
  interruptedCommandOf,
} from "./drain.ts";
import {
  refuseInvalidFreshLaunch,
  refuseInvalidShellSource,
  refuseMissingShellResources,
  refuseUnconfirmedPreviousDrain,
  shellAppRoot,
} from "./admission.ts";
import type { BuildIdentity } from "../../../src/pkg/build-info/identity";
import type { ProductSettings } from "../../../src/pkg/product-settings/contract";

// Cold startup validates the selected runtime and opens retained journals before
// answering the first handshake. Ordinary RPC deadlines stay unchanged.
export const DESKTOP_CORE_STARTUP_TIMEOUT_MS = 15_000;

export type DesktopBrowserConnection = Readonly<{
  driver: BrowserDriver;
  // Synchronously revoke the exact host assignments before closing the pipe.
  // Revocation does not claim provider cancellation or clean module retirement.
  withdraw: () => void;
}>;

export type DesktopCoreSelection = Readonly<{
  // Trusted opt-in only. Ordinary Electron startup leaves this unselected;
  // saved source metadata is not native/provider qualification.
  codexRead?: NativeCodexReadSelection;
  // Compiled into this host by the exact production builder, not environment,
  // renderer data, a runtime file's own claim or a freshly measured binary hash.
  compiledArtifact: unknown;
  compiledResources?: unknown;
  // Optional, independently qualified builder input. A runtime file, renderer
  // value, or successful measurement cannot supply this release selection.
  compiledShell?:
    | Readonly<{
        support: unknown;
        watchdogSource: Uint8Array;
      }>
    | undefined;
  // Captured before the new host writes its run marker. Only the exact prior
  // host's confirmed drain can clear that marker; Go terminal bytes cannot.
  previousHostDrainConfirmed: boolean;
  startupPurpose?: "fresh";
  withInactiveMcp?<T>(start: () => Promise<T>): Promise<T>;
  build: BuildIdentity;
  artifactRoot: string;
  stateRoot: string;
  home: string;
  settings: () => ProductSettings;
  browser: (context: Readonly<Context>) => DesktopBrowserConnection;
  onLifecycleObservation?: (observation: BackendLifecycleObservation) => void;
  onQualificationObservation?: QualificationObserver;
}>;

// The waits of close() at their longest: the drain or retirement reply, the
// retirement ACK, then the child's end. Quit keeps this much of its drain.
const CORE_DRAIN_REPLY_MS = 16_000;
const CORE_ACK_REPLY_MS = 1_000;
export const CORE_CLOSE_LIMIT_MS =
  CORE_DRAIN_REPLY_MS + CORE_ACK_REPLY_MS + CHILD_END_MS;
const unpublished = (status: "refused" | "unknown") =>
  new BridgeError(status, "computer_publication_failed");

// One normal Electron-owned backend lifetime. This class only composes the real
// Go authorities and typed adapters; it cannot grant permission or restart work.
export class DesktopGoCore {
  private readonly authority: GoComputerAuthority;
  private readonly continuity: ContinuityStatusBridge;
  private readonly originalStop: OriginalStopBridge;
  private readonly connectionCheck: ConnectionCheckBridge;
  private readonly computer: ComputerBridge;
  private readonly connector: ConnectorHostBridge | undefined;
  private readonly readIntent: ReadIntentBridge;
  private readonly historyBridge: ChatHistoryBridge;
  private readonly retiredArchiveReader: RecoveryArchiveReader;
  private readonly settingsDelivery: SettingsDeliveryBridge;
  private readonly taskModelPolicy: TaskModelPolicyBridge;
  private readonly taskModelCatalogue: TaskModelCatalogueBridge;
  private readonly settingsPolicy: SettingsPolicyBridge;
  // Go's settings document: the changes asked of it and the states it shows.
  readonly documents: SettingsDocuments;
  // The live tasks' owner; nothing is touched until it is asked to open.
  readonly liveTasks: TaskRegistryBridge;
  // The installed updater's methods; ended before the pipe is closed.
  readonly updates: UpdateChannel;
  // Go's owner of the one tunnel client, which lives and ends with this core.
  readonly tunnel: TunnelBridge;
  // The ledger of one-shot ChatGPT operations; it is recovered once, at start.
  readonly operations: OperationLedgerBridge;
  // The prepared ChatGPT task, which Go alone holds and judges.
  readonly preparedTasks: PreparedTaskBridge;
  // The saved ChatGPT conversation, which Go alone reads and writes.
  readonly retainedConversation: RetainedConversationBridge;
  private routeTurns: RouteTurnBridge | undefined;
  private contextSession: ContextSessionBridge | undefined;
  private selfTests: SelfTestManager | undefined;
  private selfTestBinding: Readonly<ComputerConnectorBinding> | undefined;
  private readonly sessionId = randomUUID();
  private browser: DesktopBrowserConnection | undefined;
  private pump: BrowserPump | undefined;
  private chatBridge: ChatBridge | undefined;
  private chatComputerBridge: ChatComputerBridge | undefined;
  private closeResult: Promise<void> | undefined;
  private browserConnected = false;
  constructor(
    private readonly client: Client,
    private readonly settings: () => ProductSettings,
    private readonly completeRetirement?: (
      ack: CoreRetirementAcknowledged,
    ) => Promise<void>,
    private readonly hasMutationStorage = false,
    buildId?: string,
    private readonly qualifiedShell = false,
    private readonly freshSession = false,
  ) {
    this.authority = new GoComputerAuthority(client, client.verifiedContext);
    this.documents = new SettingsDocuments(client, (state) =>
      this.authority.serve(state.served, state.publication),
    );
    this.continuity = new ContinuityStatusBridge(client);
    this.originalStop = new OriginalStopBridge(client);
    this.connectionCheck = new ConnectionCheckBridge(client);
    this.computer = new ComputerBridge(client);
    this.connector =
      buildId === undefined
        ? undefined
        : new ConnectorHostBridge(client, client.verifiedContext, buildId);
    this.readIntent = new ReadIntentBridge(client);
    this.historyBridge = new ChatHistoryBridge(client);
    this.retiredArchiveReader = new RecoveryArchiveReader(
      client,
      client.verifiedContext,
      "chat.retired",
    );
    this.settingsDelivery = new SettingsDeliveryBridge(client);
    this.settingsPolicy = new SettingsPolicyBridge(client);
    this.taskModelPolicy = new TaskModelPolicyBridge(client);
    this.taskModelCatalogue = new TaskModelCatalogueBridge(client);
    this.liveTasks = new TaskRegistryBridge(client);
    this.updates = new UpdateChannel(client);
    this.tunnel = new TunnelBridge(client);
    this.operations = new OperationLedgerBridge(client);
    this.preparedTasks = new PreparedTaskBridge(client);
    this.retainedConversation = new RetainedConversationBridge(client);
  }
  // The one bridge of this client to Go's Route B turns: a second consumer
  // would take items of the first. Closing the core ends its polling.
  connectRouteTurns(callbacks: RouteTurnCallbacks): RouteTurnBridge {
    if (this.routeTurns) throw new Error("ROUTE_TURNS_ALREADY_CONNECTED");
    this.routeTurns = new RouteTurnBridge(this.client, callbacks);
    if (this.closeResult) void this.routeTurns.close();
    return this.routeTurns;
  }
  // The one bridge of this client to Go's context owner, as for the turns.
  connectContextSession(
    callbacks: ContextSessionCallbacks,
  ): ContextSessionBridge {
    if (this.contextSession) {
      throw new Error("CONTEXT_SESSION_ALREADY_CONNECTED");
    }
    this.contextSession = new ContextSessionBridge(this.client, callbacks);
    if (this.closeResult) void this.contextSession.close();
    return this.contextSession;
  }
  connectBrowser(connection: DesktopBrowserConnection): void {
    if (this.browser || this.closeResult)
      throw new BridgeError("refused", "host_browser_already_selected");
    this.browser = connection;
    this.pump = new BrowserPump(this.client, connection.driver, (failure) => {
      console.warn(`FAROL_BROWSER_FAILURE ${JSON.stringify(failure)}`);
    });
    this.chatBridge = new ChatBridge(this.client);
    this.chatComputerBridge = new ChatComputerBridge(this.client);
    this.pump.start();
    this.browserConnected = true;
  }
  get independentSession(): boolean {
    return this.freshSession;
  }
  async interruptedCommand(): Promise<boolean> {
    if (!this.freshSession) return false;
    const result = await this.client.request("core.fresh.status", {});
    return interruptedCommandOf(result);
  }
  get limitedSession(): boolean {
    return this.freshSession && !this.hasMutationStorage;
  }
  get chat(): ChatBridge {
    if (!this.chatBridge || this.closeResult || this.pump?.state !== "running")
      throw new BridgeError("unavailable", "host_chat_unavailable");
    return this.chatBridge;
  }
  /** The pipe the operations log is written and read through. */
  get operationsLink(): OperationsLink {
    return this.client;
  }
  get historyContext(): Readonly<Context> | null {
    if (this.closeResult) return null;
    try {
      return this.client.verifiedContext;
    } catch {
      return null;
    }
  }
  get history(): ChatHistoryBridge {
    if (!this.historyContext)
      throw new BridgeError("unavailable", "host_history_unavailable");
    return this.historyBridge;
  }
  get retiredReplies(): RecoveryArchiveReader {
    if (!this.historyContext)
      throw new BridgeError("unavailable", "host_retired_replies_unavailable");
    return this.retiredArchiveReader;
  }
  get chatComputer(): ChatComputerBridge {
    if (
      !this.chatComputerBridge ||
      this.closeResult ||
      this.pump?.state !== "running"
    )
      throw new BridgeError("unavailable", "host_chat_unavailable");
    return this.chatComputerBridge;
  }
  // Cannot clear a pending original WAL; caller must refuse before stop/Settings.
  async observeComputerContinuity() {
    if (this.closeResult)
      throw new BridgeError("unavailable", "host_core_closing");
    return this.continuity.observe();
  }
  // The trusted Desktop owns original effect calls; protected C7 Go custody
  // owns the phases. These methods are never exposed to the renderer.
  observeOriginalStop() {
    if (this.closeResult)
      throw new BridgeError("unavailable", "host_original_stop_unavailable");
    return this.originalStop.status();
  }
  // Original explicit Test connection, not ordinary deep-test, an automatic
  // startup action, or a renderer-selected verification bypass.
  claimConnectionCheck(input: ComputerCheckClaimRequest) {
    if (this.closeResult)
      throw new BridgeError("unavailable", "host_connection_check_unavailable");
    return this.connectionCheck.claim(input);
  }
  prepareConnectionCheck(input: ComputerCheckPrepareRequest) {
    if (this.closeResult)
      throw new BridgeError("unavailable", "host_connection_check_unavailable");
    return this.connectionCheck.prepare(input);
  }
  advanceConnectionCheck(input: ComputerCheckAdvanceRequest) {
    if (this.closeResult)
      throw new BridgeError("unavailable", "host_connection_check_unavailable");
    return this.connectionCheck.advance(input);
  }
  observeConnectionCheck(operationId: string) {
    if (this.closeResult)
      throw new BridgeError("unavailable", "host_connection_check_unavailable");
    return this.connectionCheck.observe(operationId);
  }
  beginOriginalStop(input: ComputerStopAdmitRequest) {
    if (this.closeResult)
      throw new BridgeError("unavailable", "host_original_stop_unavailable");
    return this.originalStop.begin(input);
  }
  advanceOriginalStop(input: ComputerStopAdvanceRequest) {
    if (this.closeResult)
      throw new BridgeError("unavailable", "host_original_stop_unavailable");
    return this.originalStop.advance(input);
  }
  refuseOriginalStop(id: string) {
    if (this.closeResult)
      throw new BridgeError("unavailable", "host_original_stop_unavailable");
    return this.originalStop.refuse(id);
  }
  // Go serves the approval of the document it holds, under its own turn.
  async publishCurrent(): Promise<void> {
    const reply = await this.documents.publish();
    if (reply.status !== "done") throw unpublished(reply.status);
  }
  // A settings fault only Go finds is shown by the settings and publishes
  // nothing; it does not end the app. An unknown answer and a failed request do.
  async publishStarted(): Promise<void> {
    const { status } = await this.documents.publish();
    if (status === "done") return;
    if (status === "refused" && this.documents.fault !== undefined) return;
    throw unpublished(status);
  }
  async readForIntent(
    operationId: string,
    workspaceId: string,
    relativePath: string,
  ) {
    await this.publishCurrent();
    const admission = await this.authority.admitRead({
      sessionId: this.sessionId,
      taskId: operationId,
      turnId: randomUUID(),
      workspaceIds: [workspaceId],
    });
    const result = await this.computer.read(
      {
        ownerId: admission.ownerId,
        sessionId: admission.sessionId,
        taskId: admission.taskId,
        taskEpoch: admission.taskEpoch,
        participantId: admission.participantId,
        turnId: admission.turnId,
        generation: admission.generation,
        callId: randomUUID(),
        workspaceId,
        relativePath,
      },
      { requestId: randomUUID(), context: this.client.verifiedContext },
    );
    return { admission, result };
  }
  inspectSettingsWorkspace(
    computerGeneration: number,
    workspaceId: string,
    relativePath: string,
  ) {
    if (this.closeResult)
      throw new BridgeError("unavailable", "host_computer_unavailable");
    return this.authority.inspectSettings(
      computerGeneration,
      workspaceId,
      relativePath,
    );
  }
  listSettingsWorkspace(
    computerGeneration: number,
    workspaceId: string,
    relativePath: string,
  ) {
    if (this.closeResult)
      throw new BridgeError("unavailable", "host_computer_unavailable");
    return this.authority.listSettings(
      computerGeneration,
      workspaceId,
      relativePath,
    );
  }
  searchSettingsWorkspace(
    computerGeneration: number,
    workspaceId: string,
    relativePath: string,
    pattern: string,
  ) {
    if (this.closeResult)
      throw new BridgeError("unavailable", "host_computer_unavailable");
    return this.authority.searchSettings(
      computerGeneration,
      workspaceId,
      relativePath,
      pattern,
    );
  }
  resolveTaskModel(
    revision: number,
    config: unknown,
    selection: TaskSelectionRequest,
  ) {
    if (this.closeResult)
      throw new BridgeError(
        "unavailable",
        "host_task_model_policy_unavailable",
      );
    return this.taskModelPolicy.resolve(revision, config, selection);
  }
  describeTaskModels(
    revision: number,
    config: unknown,
    harness: string,
    catalogue: unknown,
  ) {
    if (this.closeResult)
      throw new BridgeError(
        "unavailable",
        "host_task_model_catalogue_unavailable",
      );
    return this.taskModelCatalogue.describe(
      revision,
      config,
      harness,
      catalogue,
    );
  }
  ruleSettings(revision: number, facts: string, command: string) {
    if (this.closeResult)
      throw new BridgeError("unavailable", "host_settings_policy_unavailable");
    return this.settingsPolicy.decide(revision, facts, command);
  }
  openComputerConnector(
    runtimeId: string,
    launchDigest: string,
    challengeSha256: string,
    lifecycleRoot: string,
    recoveryFrom?: ComputerConnectorBinding,
  ) {
    if (this.closeResult || !this.connector)
      throw new BridgeError("unavailable", "host_connector_unavailable");
    const settings = this.settings();
    return this.connector.open({
      publication: this.authority.settingsMutationPublication(
        settings.computer.generation,
      ),
      runtimeId,
      connectorGeneration: String(settings.connectors.secureMcp.generation),
      launchDigest,
      challengeSha256,
      lifecycleRoot,
      ...(recoveryFrom ? { recoveryFrom } : {}),
    });
  }
  currentComputerConnectorBinding() {
    return this.connector?.currentBinding;
  }
  // Launch qualification only; workspace/task grants still decide each command.
  get shellAvailable(): boolean {
    return this.backendAvailable && this.qualifiedShell;
  }
  get backendAvailable(): boolean {
    if (this.closeResult) return false;
    try {
      // This is the original verified pipe's liveness, not a new handshake or
      // a claim that its pending operations completed or may be replayed.
      void this.client.verifiedContext;
      return true;
    } catch {
      return false;
    }
  }
  computerConnectorClosureReceipt() {
    return this.connector?.closureReceipt;
  }
  computerConnectorOwnerStoppedReceipt() {
    return this.backendAvailable
      ? this.connector?.ownerStoppedReceipt
      : undefined;
  }
  closeComputerConnector(
    reason?: "owner_stop",
    originalStopParent?: string,
  ): Promise<void> {
    if (
      originalStopParent !== undefined &&
      (!this.connector || this.closeResult)
    )
      return Promise.reject(
        new BridgeError(
          "unavailable",
          "host_original_stop_connector_unavailable",
        ),
      );
    return (
      this.connector?.close(reason, originalStopParent) ?? Promise.resolve()
    );
  }
  observeComputerConnectorOwnerStoppedHealth(
    receipt: import("../bridge/connector-host.ts").ConnectorClosureReceipt,
  ) {
    if (!this.backendAvailable || !this.connector)
      throw new BridgeError("unavailable", "host_connector_unavailable");
    return this.connector.observeOwnerStoppedHealth(receipt);
  }
  observeComputerConnectorHealth(
    expectedInstanceId: string,
    snapshot?: import("../bridge/wire.ts").ComputerConnectorHealthSnapshot,
  ) {
    if (this.closeResult || !this.connector)
      throw new BridgeError("unavailable", "host_connector_unavailable");
    return this.connector.observeHealth(expectedInstanceId, snapshot);
  }
  observeComputerConnectorPolling(
    samples: import("../bridge/wire.ts").ComputerConnectorPollingSamples,
  ) {
    if (this.closeResult || !this.connector)
      throw new BridgeError("unavailable", "host_connector_unavailable");
    return this.connector.observePolling(samples);
  }
  observeComputerConnectorVerification() {
    if (this.closeResult || !this.connector)
      throw new BridgeError("unavailable", "host_connector_unavailable");
    return this.connector.verification();
  }
  expectComputerConnectorStatusCheck(checkId: string) {
    if (this.closeResult || !this.connector)
      throw new BridgeError("unavailable", "host_connector_unavailable");
    return this.connector.expectStatusCheck(checkId);
  }
  snapshotSettingsWorkspace(
    computerGeneration: number,
    workspaceId: string,
    relativePath: string,
  ) {
    if (this.closeResult)
      throw new BridgeError("unavailable", "host_computer_unavailable");
    return this.authority.snapshotSettings(
      computerGeneration,
      workspaceId,
      relativePath,
    );
  }

  settingsMutationProfile(): string {
    if (
      this.closeResult ||
      !this.hasMutationStorage ||
      this.documents.state !== "running"
    )
      throw new BridgeError("unavailable", "host_mutation_storage_unavailable");
    return this.client.verifiedContext.profileId;
  }

  private selfTestManager(): SelfTestManager {
    this.settingsMutationProfile();
    if (!this.connector || !this.connector.availableBinding)
      throw new BridgeError("unavailable", "host_connector_unavailable");
    if (
      this.selfTests &&
      !isDeepStrictEqual(this.connector.availableBinding, this.selfTestBinding)
    ) {
      if (!this.selfTests.canRetire())
        throw new BridgeError("unavailable", "self_test_original_unconfirmed");
      this.selfTests = undefined;
      this.selfTestBinding = undefined;
    }
    if (!this.selfTests) {
      const originalBinding = Object.freeze({
        ...this.connector.availableBinding,
      });
      this.selfTestBinding = originalBinding;
      this.selfTests = new SelfTestManager(
        this.client,
        this.client.verifiedContext,
        () => {
          this.settingsMutationProfile();
          if (
            !this.connector?.availableBinding ||
            !isDeepStrictEqual(this.connector.availableBinding, originalBinding)
          )
            throw new BridgeError("unavailable", "host_connector_unavailable");
        },
        () =>
          this.authority.settingsMutationPublication(
            this.settings().computer.generation,
          ),
      );
    }
    return this.selfTests;
  }
  private selfTestObserver(): SelfTestObserver {
    this.settingsMutationProfile();
    const original = this.connector?.availableBinding;
    if (!original)
      throw new BridgeError("unavailable", "host_connector_unavailable");
    const binding = Object.freeze({ ...original });
    return new SelfTestObserver(
      this.client,
      this.client.verifiedContext,
      () => {
        this.settingsMutationProfile();
        if (
          !this.connector?.availableBinding ||
          !isDeepStrictEqual(this.connector.availableBinding, binding)
        )
          throw new BridgeError("unavailable", "host_connector_unavailable");
      },
    );
  }
  async selfTestHistory(workspaceId: string) {
    const history = await this.selfTestObserver().history(workspaceId);
    const live = this.selfTests?.pending(workspaceId);
    const unresolved =
      live &&
      !history.unresolved.some(
        (entry) => entry.operationId === live.operationId,
      )
        ? Object.freeze([live, ...history.unresolved])
        : history.unresolved;
    return Object.freeze({ ...history, unresolved, pending: unresolved[0] });
  }
  startSelfTest(workspaceId: string) {
    return this.selfTestManager().start(workspaceId);
  }
  pendingSelfTest(workspaceId: string) {
    return this.selfTests?.pending(workspaceId);
  }
  observeSelfTest(workspaceId: string, selection: SelfTestSelection) {
    if (
      this.selfTests &&
      this.selfTestBinding &&
      isDeepStrictEqual(this.connector?.availableBinding, this.selfTestBinding)
    )
      return this.selfTests.observe(workspaceId, selection);
    return this.selfTestObserver().observe(workspaceId, selection);
  }
  editSettingsWorkspace(
    operationId: string,
    computerGeneration: number,
    workspaceId: string,
    relativePath: string,
    expectedSHA256: string,
    oldText: string,
    newText: string,
  ) {
    this.settingsMutationProfile();
    return this.thenShown(
      this.settingsDelivery.apply(operationId, {
        publication:
          this.authority.settingsMutationPublication(computerGeneration),
        workspaceId,
        relativePath,
        expectedSHA256,
        edits: [{ oldText, newText }],
      }),
    );
  }
  observeSettingsMutation(input: SettingsStorePending) {
    if (this.settingsMutationProfile() !== input.profileId)
      throw new BridgeError("refused", "host_mutation_profile_crossed");
    return this.thenShown(this.settingsDelivery.observe(input));
  }
  acknowledgeSettingsMutation(operationId: string) {
    this.settingsMutationProfile();
    return this.thenShown(this.settingsDelivery.acknowledge(operationId));
  }
  // Go writes the pending edit and its outcome itself during these calls: they
  // are shown before the caller reads the settings again.
  private async thenShown<T>(call: Promise<T>): Promise<T> {
    try {
      return await call;
    } finally {
      await this.documents.refresh();
    }
  }
  promoteReadIntent(input: ChatReadIntentPromote) {
    if (this.closeResult)
      throw new BridgeError("unavailable", "host_read_intent_unavailable");
    return this.readIntent.promote(input);
  }
  resolveReadIntent(input: ChatReadIntentResolve) {
    if (this.closeResult)
      throw new BridgeError("unavailable", "host_read_intent_unavailable");
    return this.readIntent.resolve(input);
  }
  approveReadAccount(input: ChatReadIntentAccountApprove) {
    if (this.closeResult)
      throw new BridgeError("unavailable", "host_read_intent_unavailable");
    return this.readIntent.approveAccount(input);
  }
  revokeReadAccount(input: ChatReadIntentAccountRevoke) {
    if (this.closeResult)
      throw new BridgeError("unavailable", "host_read_intent_unavailable");
    return this.readIntent.revokeAccount(input);
  }
  withdrawReadIntent(admission: ChatComputerAdmissionResponse) {
    if (this.closeResult)
      throw new BridgeError("unavailable", "host_read_intent_unavailable");
    return this.readIntent.withdraw(admission);
  }
  // Exact child closure remains distinct from module/journal clean retirement.
  close(): Promise<void> {
    if (!this.closeResult) this.closeResult = this.closeOnce(true);
    return this.closeResult;
  }
  // Electron can still fail after this backend connects. Startup failure only
  // cleans the original resources; it must not mint a retirement or recorder.
  abortStartup(): Promise<void> {
    if (!this.closeResult) this.closeResult = this.closeOnce(false);
    return this.closeResult;
  }
  private async closeOnce(retire: boolean): Promise<void> {
    let retirementError: unknown;
    // No further poll leaves. The one that is out returns when Go seals its
    // turns, and is joined before EOF wherever the other polls are.
    const turnsPolled = this.routeTurns?.close();
    const contextPolled = this.contextSession?.close();
    try {
      await this.connector?.close();
    } catch (error) {
      retirementError = error;
    }
    // No poll of the updater may be out when Go quiesces and loses the pipe.
    await this.updates.end();
    if (
      retirementError === undefined &&
      retire &&
      this.completeRetirement &&
      this.browserConnected &&
      !this.freshSession
    ) {
      try {
        const handoffId = randomUUID();
        const prepared = await this.client.request(
          "core.retirement.prepare",
          { handoffId },
          { operationId: randomUUID(), timeoutMs: CORE_DRAIN_REPLY_MS },
        );
        const publication = acceptRetirementPrepared(handoffId, prepared);
        // Go has stopped idle polls after actual owner retirement. Preserve the
        // pipe for explicit ACK; do not use transport loss to stop this pump.
        await turnsPolled;
        await contextPolled;
        await this.pump?.stop();
        if (this.pump && this.pump.state !== "stopped")
          throw new BridgeError(
            "unknown",
            "core_retirement_browser_unconfirmed",
          );
        await this.documents.stop();
        if (this.documents.state !== "stopped")
          throw new BridgeError(
            "unknown",
            "core_retirement_settings_unconfirmed",
          );
        const acknowledged = await this.client.request(
          "core.retirement.ack",
          {
            handoffId: publication.handoffId,
            receiptDigest: publication.receiptDigest,
          },
          { operationId: randomUUID(), timeoutMs: CORE_ACK_REPLY_MS },
        );
        const ack = acceptRetirementAck(publication, acknowledged);
        await this.completeRetirement(ack);
      } catch (error) {
        retirementError = error;
      }
    }
    if (retirementError === undefined && retire && this.freshSession) {
      try {
        const result = await this.client.request(
          "core.fresh.close",
          {},
          { operationId: randomUUID(), timeoutMs: CORE_DRAIN_REPLY_MS },
        );
        confirmFreshDrained(result);
        // Native quiescence wakes reciprocal reads without losing their replies.
        // Join every poll before EOF can cancel a still-writing Go poll worker.
        await Promise.all([
          turnsPolled,
          contextPolled,
          this.pump?.stop(),
          this.documents.stop(),
        ]);
        if (
          (this.pump && this.pump.state !== "stopped") ||
          this.documents.state !== "stopped"
        )
          throw new BridgeError("unknown", "fresh_session_drain_unconfirmed");
      } catch (error) {
        retirementError = error;
      }
    }
    let withdrawalError: unknown;
    try {
      this.browser?.withdraw();
    } catch (error) {
      withdrawalError = error;
    }
    // Closing the same Client releases the outstanding bounded browser poll.
    // Do not wait up to its deadline before starting exact child cleanup.
    const results = await Promise.allSettled([
      this.pump?.stop(),
      this.documents.stop(),
      this.freshSession
        ? this.client.closeAndObserve().then((terminal) => {
            confirmFreshTerminal(terminal);
          })
        : this.client.close(),
    ]);
    for (const result of results) {
      if (result.status === "rejected") throw result.reason;
    }
    if (retirementError !== undefined) throw retirementError;
    if (withdrawalError !== undefined) throw withdrawalError;
  }
}

export async function startDesktopGoCore(
  selection: DesktopCoreSelection,
): Promise<DesktopGoCore> {
  if (selection.startupPurpose === "fresh") {
    refuseInvalidFreshLaunch(
      selection.startupPurpose,
      selection.previousHostDrainConfirmed,
    );
    if (typeof selection.withInactiveMcp !== "function")
      throw new BridgeError("refused", "fresh_mcp_owner_unconfirmed");
    let current: DesktopGoCore | undefined;
    try {
      return await selection.withInactiveMcp(async () => {
        current = await startSelectedDesktopGoCore(selection);
        return current;
      });
    } catch (error) {
      // Fresh marker archival and lock release happen after native admission.
      // If either refuses, retain no unreturned running core.
      if (current) await current.abortStartup();
      throw error;
    }
  }
  return startSelectedDesktopGoCore(selection);
}

async function startSelectedDesktopGoCore(
  selection: DesktopCoreSelection,
): Promise<DesktopGoCore> {
  const codexRead = copyNativeCodexReadLaunch(selection);
  const fresh = selection.startupPurpose === "fresh";
  refuseInvalidFreshLaunch(
    selection.startupPurpose,
    selection.previousHostDrainConfirmed,
  );
  refuseUnconfirmedPreviousDrain(
    selection.startupPurpose,
    selection.previousHostDrainConfirmed,
  );
  const expected = desktopCoreExpectation(selection);
  const settings = selection.settings();
  const artifact = readDesktopCoreDeclaration(selection.artifactRoot, expected);
  // Capture trusted inputs before yielding to resource IO. The support parser
  // freezes its copy; the source copy cannot be changed by the caller later.
  const selectedShell = selection.compiledShell;
  refuseInvalidShellSource(selectedShell);
  const shell = selectedShell
    ? {
        support: bindShellSupportDeclaration(
          selectedShell.support,
          selectedShell.support,
          expected,
        ),
        source: Buffer.from(selectedShell.watchdogSource),
      }
    : undefined;
  refuseMissingShellResources(shell !== undefined, selection.compiledResources);
  const qualificationDeadline =
    performance.now() + CORE_QUALIFICATION_BUDGET_MS;
  // New builds carry this independent closure. Older fixture/host selections
  // remain compatible; Shell activation must require the completed closure.
  if (
    selection.compiledResources !== undefined &&
    selection.compiledResources !== null
  )
    await verifyCoreResources(
      selection.artifactRoot,
      selection.compiledResources,
      expected,
      qualificationDeadline,
      selection.onQualificationObservation,
    );
  let shellBundle: Awaited<ReturnType<typeof attestShellRuntime>> | undefined;
  if (shell) {
    const appRoot = shellAppRoot(selection.artifactRoot);
    shellBundle = await attestShellRuntime(
      appRoot,
      shell.support,
      qualificationDeadline,
      selection.onQualificationObservation,
    );
    if (shellBundle.path !== appRoot)
      throw new BridgeError("refused", "shell_host_layout_mismatch");
  }
  const storage = openNativeProfileStorage(
    selection.stateRoot,
    settings.computer.computerId,
  );
  const qualified = qualifyProfileLaunch({
    profileId: storage.profileId,
    root: storage.root,
    home: selection.home,
  });
  if (qualified.state !== "qualified")
    throw new BridgeError(qualified.state, qualified.code);
  let handedToClient = false;
  let released = false;
  const profile = {
    beforeSpawn: () => {
      handedToClient = true;
      return qualified.profile.beforeSpawn();
    },
    close: () => {
      released = true;
      return qualified.profile.close();
    },
  };
  let client: Client;
  let qualifiedShell = false;
  const attested = new AttestedCore(artifact, {
    artifactRoot: selection.artifactRoot,
    build: expected.build,
    binary: expected.binary,
    profileId: storage.profileId,
  });
  try {
    const hostLifetimeId = randomUUID();
    const childLaunchId = randomUUID();
    // Version-1 profiles retain their read-only Go route. Package attestation
    // still ran above; optional Shell cannot add storage or force a migration.
    const shellMetadata =
      shell && shellBundle && storage.settingsMutations
        ? encodeShellLaunch(shell.support, shell.support, expected, {
            profileId: storage.profileId,
            hostLifetimeId,
            childLaunchId,
            appRoot: shellBundle,
            watchdogSource: shell.source,
          })
        : undefined;
    qualifiedShell = shellMetadata !== undefined;
    client = await attested.start(DESKTOP_CORE_STARTUP_TIMEOUT_MS, {
      profile,
      ownerId: "owner-desktop",
      computerId: settings.computer.computerId,
      storeMode: storage.storeMode,
      settingsMutations: storage.settingsMutations,
      ...(fresh ? { startupMode: "fresh" as const } : {}),
      previousHostDrainConfirmed: selection.previousHostDrainConfirmed,
      hostLifetimeId,
      childLaunchId,
      ...(codexRead ? { codexRead } : {}),
      // Go owns the settings document and the live tasks of this directory.
      stateDirectory: selection.stateRoot,
      ...(shellMetadata ? { shellMetadata } : {}),
      ...(selection.onLifecycleObservation
        ? { onLifecycleObservation: selection.onLifecycleObservation }
        : {}),
    });
  } catch (error) {
    if (!handedToClient && !released) {
      const closed = profile.close();
      if (closed.state !== "closed")
        throw new BridgeError(closed.state, closed.code);
    }
    throw error;
  }
  const host = new DesktopGoCore(
    client,
    selection.settings,
    (ack) => attested.completeRetirement(ack),
    storage.settingsMutations,
    selection.build.buildId,
    qualifiedShell,
    fresh,
  );
  try {
    await host.publishStarted();
    host.connectBrowser(selection.browser(client.verifiedContext));
    return host;
  } catch (error) {
    await host.abortStartup();
    throw error;
  }
}
