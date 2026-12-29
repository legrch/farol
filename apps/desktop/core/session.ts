import type { PublicationEvidence } from "../bridge/computer/settings";
import { randomUUID } from "node:crypto";
import { isDeepStrictEqual } from "node:util";
import type { ChatBridge } from "../bridge/chat/chat.ts";
import type { ChatHistoryBridge } from "../bridge/chat/history.ts";
import type { ReadonlyTaskBridge } from "../bridge/chat/readonly.ts";
import type { Client } from "../bridge/client.ts";
import { exportSupport } from "../bridge/computer/evidence.ts";
import { BridgeError } from "../bridge/errors.ts";
import type { ClientEnd } from "../bridge/listeners.ts";
import type { SelfTestSelection } from "../bridge/selftest/diagnostic.ts";
import { SelfTestManager } from "../bridge/selftest/manager.ts";
import { SelfTestObserver } from "../bridge/selftest/observer.ts";
import type { TaskSelectionRequest } from "../bridge/task/settings";
import type {
  SupportExportRequest,
  ChatReadonlyPrepare,
  Context,
  CoreRetirementAcknowledged,
  ComputerConnectorBinding,
  ComputerCheckClaimRequest,
  ComputerCheckPrepareRequest,
  ComputerCheckAdvanceRequest,
} from "../bridge/wire.ts";
import type { ProductSettings } from "../ipc/configuration/contract";
import type { OperationsLink } from "../operations/store.ts";
import type { RecoveryArchiveReader } from "../recovery/archive.ts";
import { CoreBridges } from "./bridges.ts";
import { interruptedCommandOf } from "./drain.ts";
import { CoreLifetime, type DesktopBrowserConnection } from "./lifetime.ts";

const unpublished = (status: "refused" | "unknown") =>
  new BridgeError(status, "computer_publication_failed");

// Why Go makes no publication now that it could make later.
const withheld: ReadonlySet<string> = new Set([
  "AUTHORITY_CHANGE_IN_PROGRESS",
  "CONNECTOR_STOP_REQUIRED",
]);

// One normal Electron-owned backend lifetime. This class only composes the real
// Go authorities and typed adapters; it cannot grant permission or restart work.
export class DesktopGoCore extends CoreBridges {
  private selfTests: SelfTestManager | undefined;
  private selfTestBinding: Readonly<ComputerConnectorBinding> | undefined;
  private readonly coreLifetime: CoreLifetime;
  constructor(
    private readonly client: Client,
    private readonly settings: () => ProductSettings,
    completeRetirement?: (ack: CoreRetirementAcknowledged) => Promise<void>,
    private readonly hasMutationStorage = false,
    buildId?: string,
    private readonly qualifiedShell = false,
    private readonly freshSession = false,
  ) {
    super(client, buildId);
    this.coreLifetime = new CoreLifetime(
      client,
      {
        documents: this.documents,
        connection: this.connection,
      },
      completeRetirement,
      freshSession,
    );
  }

  connectBrowser(connection: DesktopBrowserConnection): void {
    this.coreLifetime.connectBrowser(connection);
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
    return this.coreLifetime.chat;
  }
  /** The pipe the operations log is written and read through. */
  get operationsLink(): OperationsLink {
    return this.client;
  }
  /** Has Go build the support report and write it to the chosen file. */
  exportSupport(body: SupportExportRequest) {
    return exportSupport(this.client, body);
  }
  get historyContext(): Readonly<Context> | null {
    if (this.coreLifetime.closing) return null;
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
  // Original explicit Test connection, not ordinary deep-test, an automatic
  // startup action, or a renderer-selected verification bypass.
  claimConnectionCheck(input: ComputerCheckClaimRequest) {
    if (this.coreLifetime.closing)
      throw new BridgeError("unavailable", "host_connection_check_unavailable");
    return this.connectionCheck.claim(input);
  }
  prepareConnectionCheck(input: ComputerCheckPrepareRequest) {
    if (this.coreLifetime.closing)
      throw new BridgeError("unavailable", "host_connection_check_unavailable");
    return this.connectionCheck.prepare(input);
  }
  advanceConnectionCheck(input: ComputerCheckAdvanceRequest) {
    if (this.coreLifetime.closing)
      throw new BridgeError("unavailable", "host_connection_check_unavailable");
    return this.connectionCheck.advance(input);
  }
  observeConnectionCheck(operationId: string, replay = false) {
    if (this.coreLifetime.closing)
      throw new BridgeError("unavailable", "host_connection_check_unavailable");
    return this.connectionCheck.observe(operationId, replay);
  }
  // Go serves the approval of the document it holds, under its own turn.
  async publishCurrent(): Promise<void> {
    const { status, code } = await this.documents.publish();
    if (status === "done") return;
    if (status === "refused" && code !== undefined && withheld.has(code))
      throw new BridgeError(status, code);
    throw unpublished(status);
  }
  // A settings fault only Go finds is shown by the settings and publishes
  // nothing, and so do a Stop left unfinished and a change left open;
  // none ends the app. An unknown answer and a failed request do.
  async publishStarted(unanswered?: PublicationEvidence): Promise<void> {
    const { status, code } = await this.documents.publish(unanswered);
    if (status === "done") return;
    if (
      status === "refused" &&
      (this.documents.fault !== undefined ||
        this.documents.withheld ||
        code === "AUTHORITY_CHANGE_IN_PROGRESS")
    )
      return;
    throw unpublished(status);
  }
  // One preview of a picked file. The approval is published first, because the
  // read intent Go admits uses a publication up.
  async prepareReadonlyTask(
    command: Omit<ChatReadonlyPrepare, "publication" | "sessionId" | "turnId">,
  ) {
    try {
      await this.publishCurrent();
    } catch (error) {
      // Go publishes nothing beside a connector that runs or starts, nor beside
      // a change of the authority. No intent was admitted, and the owner is told.
      if (
        error instanceof BridgeError &&
        error.state === "refused" &&
        withheld.has(error.code)
      )
        return { status: "refused" as const, code: error.code };
      throw error;
    }
    return this.authority.spend((publication) =>
      this.readonlyTasks.prepare({
        ...command,
        sessionId: this.sessionId,
        turnId: randomUUID(),
        publication,
      }),
    );
  }
  listSettingsWorkspace(
    computerGeneration: number,
    workspaceId: string,
    relativePath: string,
  ) {
    if (this.coreLifetime.closing)
      throw new BridgeError("unavailable", "host_computer_unavailable");
    return this.authority.listSettings(
      computerGeneration,
      workspaceId,
      relativePath,
    );
  }
  resolveTaskModel(
    revision: number,
    config: unknown,
    selection: TaskSelectionRequest,
  ) {
    if (this.coreLifetime.closing)
      throw new BridgeError(
        "unavailable",
        "host_task_model_policy_unavailable",
      );
    return this.taskModelPolicy.resolve(revision, config, selection);
  }
  currentComputerConnectorBinding() {
    return this.backendAvailable ? this.connector?.currentBinding : undefined;
  }
  get savedSettings(): boolean {
    return this.client.savedSettings;
  }

  // Launch qualification only; workspace/task grants still decide each command.
  get shellAvailable(): boolean {
    return this.backendAvailable && this.qualifiedShell;
  }
  get backendAvailable(): boolean {
    if (this.coreLifetime.closing) return false;
    try {
      // This is the original verified pipe's liveness, not a new handshake or
      // a claim that its pending operations completed or may be replayed.
      void this.client.verifiedContext;
      return true;
    } catch {
      return false;
    }
  }
  /** Tells at once that this backend was lost; `onEnded` tells how it ended. */
  onLost(listener: () => void): () => void {
    return this.client.onLost(listener);
  }
  /**
   * Tells how this backend ended, also after this core was closed. Only an exit
   * that was seen lets another backend take its place.
   */
  onEnded(listener: (end: ClientEnd) => void): () => void {
    return this.client.onEnded(listener);
  }
  /** Until the release nothing waits for a slow effect past its limit. */
  hurry(): () => void {
    return this.client.hurry();
  }
  computerConnectorOwnerStoppedBinding() {
    return this.backendAvailable
      ? this.connector?.ownerStoppedBinding
      : undefined;
  }
  observeComputerConnectorOwnerStoppedHealth(
    binding: Readonly<ComputerConnectorBinding>,
  ) {
    if (!this.backendAvailable || !this.connector)
      throw new BridgeError("unavailable", "host_connector_unavailable");
    return this.connector.observeOwnerStoppedHealth(binding);
  }
  observeComputerConnectorHealth(
    expectedInstanceId: string,
    snapshot?: import("../bridge/wire.ts").ComputerConnectorHealthSnapshot,
  ) {
    if (this.coreLifetime.closing || !this.connector)
      throw new BridgeError("unavailable", "host_connector_unavailable");
    return this.connector.observeHealth(expectedInstanceId, snapshot);
  }
  observeComputerConnectorPolling(
    samples: import("../bridge/wire.ts").ComputerConnectorPollingSamples,
  ) {
    if (this.coreLifetime.closing || !this.connector)
      throw new BridgeError("unavailable", "host_connector_unavailable");
    return this.connector.observePolling(samples);
  }
  observeComputerConnectorVerification() {
    if (this.coreLifetime.closing || !this.connector)
      throw new BridgeError("unavailable", "host_connector_unavailable");
    return this.connector.verification();
  }
  expectComputerConnectorStatusCheck(checkId: string) {
    if (this.coreLifetime.closing || !this.connector)
      throw new BridgeError("unavailable", "host_connector_unavailable");
    return this.connector.expectStatusCheck(checkId);
  }
  settingsMutationProfile(): string {
    if (
      this.coreLifetime.closing ||
      !this.hasMutationStorage ||
      this.documents.state !== "running"
    )
      throw new BridgeError("unavailable", "host_mutation_storage_unavailable");
    return this.client.verifiedContext.profileId;
  }

  private selfTestManager(): SelfTestManager {
    this.settingsMutationProfile();
    if (!this.connector || !this.connector.currentBinding)
      throw new BridgeError("unavailable", "host_connector_unavailable");
    if (
      this.selfTests &&
      !isDeepStrictEqual(this.connector.currentBinding, this.selfTestBinding)
    ) {
      if (!this.selfTests.canRetire())
        throw new BridgeError("unavailable", "self_test_original_unconfirmed");
      this.selfTests = undefined;
      this.selfTestBinding = undefined;
    }
    if (!this.selfTests) {
      const originalBinding = Object.freeze({
        ...this.connector.currentBinding,
      });
      this.selfTestBinding = originalBinding;
      this.selfTests = new SelfTestManager(
        this.client,
        this.client.verifiedContext,
        () => {
          this.settingsMutationProfile();
          if (
            !this.connector?.currentBinding ||
            !isDeepStrictEqual(this.connector.currentBinding, originalBinding)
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
    const original = this.connector?.currentBinding;
    if (!original)
      throw new BridgeError("unavailable", "host_connector_unavailable");
    const binding = Object.freeze({ ...original });
    return new SelfTestObserver(
      this.client,
      this.client.verifiedContext,
      () => {
        this.settingsMutationProfile();
        if (
          !this.connector?.currentBinding ||
          !isDeepStrictEqual(this.connector.currentBinding, binding)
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
      isDeepStrictEqual(this.connector?.currentBinding, this.selfTestBinding)
    )
      return this.selfTests.observe(workspaceId, selection);
    return this.selfTestObserver().observe(workspaceId, selection);
  }
  /** The commands on the preview that is held. */
  get readonlyTask(): Pick<
    ReadonlyTaskBridge,
    "approve" | "discard" | "submit"
  > {
    if (this.coreLifetime.closing)
      throw new BridgeError("unavailable", "host_readonly_task_unavailable");
    return this.readonlyTasks;
  }
  close(): Promise<void> {
    return this.coreLifetime.close();
  }
  abortStartup(): Promise<void> {
    return this.coreLifetime.abortStartup();
  }
  withdrawBrowser(): void {
    this.coreLifetime.withdrawBrowser();
  }
  discard(): Promise<void> {
    return this.coreLifetime.discard();
  }
}
