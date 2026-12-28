// The window as its views know it. A method forwards to the owner of what it
// asks; none decides anything.
import type { ProductTaskCommand } from "../../../../src/modules/chat/contract/product-task";
import type { EngineAction } from "../../../../src/pkg/ipc/runtime";
import type { NavigationShortcuts } from "../../../../src/pkg/ipc/shortcuts";
import type { ProductConfigurationCommand } from "../../../../src/pkg/product-settings/contract";
import type { Appearance, WindowSnapshot } from "../contract/snapshot";
import type { Destination } from "../contract/destination";
import type { Intent } from "../contract/intent";
import type { NativeRefreshResult, RendererFacade } from "../contract/facade";
import type { PreloadApi } from "../contract/preload";
import type { UpdateAction } from "../release/update/model";
import type { WorkspaceReadbackBinding } from "../computer/folder/access";
import { reads as archiveReads } from "../chat/archive/reads";
import { ConversationDraftStore } from "../chat/conversation/draft";
import { reads as historyReads } from "../chat/history/reads";
import { returnToSetup } from "../chat/session/back";
import { deepTestUnconfirmedPatch } from "../computer/check/adopt";
import {
  acknowledgeDelivery,
  observeDelivery,
} from "../computer/folder/deliver";
import { askSelfTest } from "../computer/selftest/ask";
import { sendTask } from "../task/work/send";
import { createOwners } from "./owners";

export class WindowController implements RendererFacade {
  readonly conversationDraft = new ConversationDraftStore();
  private readonly owners: ReturnType<typeof createOwners>;
  private readonly store: ReturnType<typeof createOwners>["store"];
  readonly getSnapshot: RendererFacade["getSnapshot"];
  readonly subscribe: RendererFacade["subscribe"];
  readonly history: RendererFacade["history"];
  readonly archive: RendererFacade["archive"];
  constructor(
    private readonly api: PreloadApi,
    keepAppearance: (value: Appearance) => void = () => {},
    keepShortcuts: (value: NavigationShortcuts) => void = () => {},
    compact: () => boolean = () => false,
  ) {
    this.owners = createOwners({
      ...{ api, keepAppearance, keepShortcuts, compact },
      facade: this,
    });
    const { store, session } = this.owners;
    this.store = store;
    this.getSnapshot = store.snapshot;
    this.subscribe = store.subscribe;
    // Only a session that found the bridge method present lets a send happen.
    this.history = historyReads(
      session.reads(() => api.chatHistory),
      (request) => api.chatHistory!(request),
    );
    this.archive = archiveReads(
      session.reads(() => api.retiredReplies),
      (request) => api.retiredReplies!(request),
    );
  }
  /** Called exactly once by the window entrypoint, outside React. */
  start(): Promise<void> {
    return this.owners.boot.start();
  }
  /** Window teardown only. React observation disposers never call this. */
  dispose(): void {
    if (this.store.disposed()) return;
    this.store.dispose();
    this.owners.connection.retire();
    this.owners.signin.dispose();
    this.store.leave({ signInObservation: null });
    this.conversationDraft.dispose();
    this.owners.host.forgetSection();
    this.owners.boot.unsubscribe();
    this.store.forgetListeners();
  }
  async refresh(): Promise<void> {
    await this.refreshReadback();
  }
  async engine(action: EngineAction): Promise<void> {
    // What came of it is what the next bootstrap says.
    await this.api.engine?.(action)?.catch(() => undefined);
  }
  answerPageNotice(action: "open" | "again" | "dismiss", id: number): void {
    this.owners.browser.answerNotice(action, id);
  }
  refreshSignInStatus(): void {
    this.owners.signin.observe();
  }
  refreshReadback(): Promise<NativeRefreshResult> {
    return this.owners.writes.refresh();
  }
  lapseFolderCheck(intention: string): void {
    this.owners.writes.lapse(intention);
  }
  reconcileWorkspaceReadback(
    receipt: NativeRefreshResult,
    intention: string,
    pending: WorkspaceReadbackBinding,
  ): Intent | null {
    return this.owners.readback.reconcileWorkspace(receipt, intention, pending);
  }
  selfTest(command: unknown): Promise<unknown> {
    return askSelfTest(this.owners.window, command);
  }
  configure(
    command: ProductConfigurationCommand,
    intention: string,
  ): Promise<Intent> {
    return this.owners.configure(command, intention);
  }
  markDeepTestUnconfirmed(operationId: string): void {
    const state = this.getSnapshot();
    this.store.patch(deepTestUnconfirmedPatch(state, operationId) ?? {});
  }
  task(command: ProductTaskCommand, intention: string): Promise<Intent> {
    const { window, dispatcher, readback, session } = this.owners;
    const ports = {
      ...window,
      dispatch: dispatcher.send,
      adoptTasks: readback.adoptTasks,
      staleRevision: session.staleRevision,
    };
    return sendTask(ports, command, intention);
  }
  update(action: UpdateAction, noticeKey?: string): Promise<Intent> {
    return this.owners.updates.update(action, noticeKey);
  }
  setAutomaticDownloads(enabled: boolean): Promise<Intent> {
    return this.owners.updates.setAutomaticDownloads(enabled);
  }
  setInstallOnQuitPreference(enabled: boolean): Promise<Intent> {
    return this.owners.updates.setInstallOnQuitPreference(enabled, this);
  }
  observeWorkspaceEdit(operationId: string): Promise<Intent> {
    return observeDelivery(this, operationId);
  }
  acknowledgeWorkspaceEdit(operationId: string): Promise<Intent> {
    return acknowledgeDelivery(this, operationId);
  }
  shortcuts(value: NavigationShortcuts): Promise<Intent> {
    return this.owners.preferences.shortcuts(value);
  }
  appearance(value: Appearance): void {
    this.owners.preferences.appearance(value);
  }
  navigate(destination: Partial<Destination>): void {
    this.owners.visits.navigate(destination);
  }
  travel(direction: -1 | 1): void {
    this.owners.visits.travel(direction);
  }
  toggleSidebar(_compact: boolean): void {
    this.owners.layout.toggleSidebar();
  }
  overlay(kind: WindowSnapshot["overlay"]): void {
    this.owners.layout.overlay(kind);
  }
  openUpdates(): void {
    this.owners.host.openUpdates();
  }
  dismissOverlay(): void {
    this.owners.layout.dismissOverlay();
  }
  returnToSetup(): void {
    returnToSetup({ ...this.owners.window, signin: this.owners.signin });
  }
  presentation(): void {
    this.owners.layout.present();
  }
}
