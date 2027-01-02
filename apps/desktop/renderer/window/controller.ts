// The window as its views know it. A method forwards to the owner of what it
// asks; none decides anything.
import type { ProductTaskCommand } from "../../ipc/task/task";
import type { UpdateAction } from "../../ipc/shell/state";
import type { EngineAction } from "../../ipc/shell/runtime";
import type { NavigationShortcuts } from "../../ipc/shell/shortcuts";
import type { ProductConfigurationCommand } from "../../ipc/configuration/contract";
import type { Appearance, WindowSnapshot } from "../contract/snapshot";
import type { Destination } from "../contract/destination";
import type { Intent } from "../contract/intent";
import type { NativeRefreshResult, RendererFacade } from "../contract/facade";
import type { PreloadApi } from "../contract/preload";
import { reads as archiveReads } from "../chat/archive/reads";
import { ConversationDraftStore } from "../chat/conversation/draft";
import { reads as historyReads } from "../chat/history/reads";
import { returnToSetup } from "../chat/session/back";
import { acknowledgeDelivery, observeDelivery } from "../computer/edit/deliver";
import { sendTask } from "../task/send";
import { createOwners } from "./owners";

export class WindowController implements RendererFacade {
  readonly conversationDraft = new ConversationDraftStore();
  private readonly owners: ReturnType<typeof createOwners>;
  private readonly store: ReturnType<typeof createOwners>["store"];
  readonly getSnapshot: RendererFacade["getSnapshot"];
  readonly subscribe: RendererFacade["subscribe"];
  readonly agents?: NonNullable<RendererFacade["agents"]>;
  readonly copyClaudeSetup?: NonNullable<RendererFacade["copyClaudeSetup"]>;
  readonly commands?: NonNullable<RendererFacade["commands"]>;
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
    if (api.agents) this.agents = api.agents;
    if (api.copyClaudeSetup) this.copyClaudeSetup = api.copyClaudeSetup;
    if (api.commands) this.commands = api.commands;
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
  private latestRead?: Promise<NativeRefreshResult>;

  async refresh(): Promise<void> {
    // A page waiting for settings needs the winning read. Keep native
    // receipts request-owned for callers that qualify a specific operation.
    let read = this.refreshReadback();
    while (true) {
      const result = await read;
      if (
        result.status !== "unqualified" ||
        result.reason !== "superseded" ||
        !this.latestRead ||
        this.latestRead === read
      )
        return;
      read = this.latestRead;
    }
  }
  async update(action: UpdateAction): Promise<void> {
    if (this.getSnapshot().restarting || !this.api.update) return;
    if (action === "restart") this.store.patch({ restarting: true });
    const answer = await this.api.update(action).catch(() => null);
    if (
      action === "restart" &&
      !(
        answer &&
        typeof answer === "object" &&
        "ok" in answer &&
        answer.ok === true
      )
    )
      this.store.patch({ restarting: false });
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
    this.latestRead = this.owners.writes.refresh();
    return this.latestRead;
  }
  configure(
    command: ProductConfigurationCommand,
    intention: string,
  ): Promise<Intent> {
    return this.owners.configure(command, intention);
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
  dismissOverlay(): void {
    this.owners.layout.dismissOverlay();
  }
  returnToSetup(): void {
    returnToSetup({ ...this.owners.window, signin: this.owners.signin });
  }
  finishSetup(): Promise<Intent | null> {
    return this.owners.completion.finish();
  }
  setupInputs(changed: boolean): void {
    if (Boolean(this.getSnapshot().setupInputsChanged) !== changed)
      this.owners.window.patch({ setupInputsChanged: changed });
  }
  presentation(): void {
    this.owners.layout.present();
  }
}
