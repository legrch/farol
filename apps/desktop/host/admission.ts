import type { HandedOff } from "../bridge/authority";
import type { DesktopFactsOwner, Entry } from "./facts";

export type DesktopWork =
  "chatgpt-task" | "connector-task" | "codex-host-task" | "workspace-mutation";

type Refused = Extract<Entry, { entered: false }>["code"];

export type DesktopReservation = Readonly<{ release(): void }>;
export type WorkReservation = DesktopReservation &
  Readonly<{
    /**
     * Go's own admission of the work, asked as it was reserved: null once Go
     * has it, otherwise why not, and then nothing of the work may be done.
     */
    refusal(): Promise<Refused | null>;
  }>;
export type ConnectorPurpose = "manual-diagnostic" | null;

export type DesktopPendingWork = Readonly<{
  chatGptReadonlyTask(): boolean;
  directChatStart(): boolean;
  workspaceEdit(): boolean;
  codexAgent(): boolean;
  hostCheck(): boolean;
  connectorStart(): boolean;
  /** A lost Go core is being started again. */
  engineRestart(): boolean;
  /** It is lost and none has its place, also where none is started any more. */
  engineDown(): boolean;
}>;

/**
 * What an unfinished handed-off task keeps back, by what the engine said of them
 * under the update's hold. One that is not known does too. A Chat task is never
 * among them, and an engine that says nothing has none.
 */
export function handedOffBlocker(
  handedOff: HandedOff,
): "UPDATE_TASK_ROUTE_NEEDS_DRAIN" | null {
  return handedOff === undefined || handedOff === "none"
    ? null
    : "UPDATE_TASK_ROUTE_NEEDS_DRAIN";
}

export class DesktopAdmission {
  private quitting = false;
  private readonly quit = new AbortController();
  private update: DesktopReservation | null = null;
  private requests = 0;
  private readonly work = new Map<DesktopWork, DesktopReservation>();
  // How the work that yields to an update leaves Go before its own end.
  private readonly yielding = new Map<DesktopReservation, () => void>();
  // What has ended here and Go has not answered yet.
  private readonly parting = new Set<Promise<void>>();
  private purpose: ConnectorPurpose = null;

  constructor(
    private readonly pending: DesktopPendingWork,
    private readonly facts: Pick<DesktopFactsOwner, "changed" | "enter">,
    /**
     * Until its release nothing waits for a slow effect of Go past that one's
     * limit. Quit and an update hold it, and an owner's Stop while it runs.
     */
    readonly hurry: () => () => void,
  ) {}

  /** No new command is taken: the app is leaving, or its engine is not there. */
  closed(): boolean {
    return this.leaving() || this.engineDown();
  }

  /** Quit or an update has this run of the app. */
  leaving(): boolean {
    return this.quitting || this.update !== null;
  }

  /** The engine was lost; what needs none of it is still taken. */
  engineDown(): boolean {
    return this.pending.engineDown();
  }

  beginQuit(): void {
    this.quitting = true;
    this.quit.abort();
    this.hurry();
    void this.facts.changed();
  }

  /** Whether Go holds what this admission now says, once it answered. */
  told(): Promise<boolean> {
    return this.facts.changed();
  }

  get quitInProgress(): boolean {
    return this.quitting;
  }

  /** Fires once when Quit begins, for what Quit can end early. */
  get quitSignal(): AbortSignal {
    return this.quit.signal;
  }

  get installedUpdateAdmission(): boolean {
    return this.update !== null;
  }

  get configurationRequests(): number {
    return this.requests;
  }

  get connectorTaskAdmissionPurpose(): ConnectorPurpose {
    return this.purpose;
  }

  /** A Settings request or a piece of work this admitted has not ended. */
  working(): boolean {
    return this.requests > 0 || this.work.size > 0;
  }

  occupied(kind: DesktopWork): boolean {
    return this.work.has(kind);
  }

  // Existing caller admission owns cross-kind policy and authority. This local
  // reservation neither grants authority nor reopens a closed desktop.
  acquire(
    kind: DesktopWork,
    purpose: ConnectorPurpose = null,
  ): WorkReservation | null {
    if (this.closed() || this.work.has(kind)) return null;
    return this.reserveAdmitted(kind, purpose);
  }

  // The caller has already selected its operation-specific admission/refusal
  // order. In particular combined Setup reserves dispatch before its existing
  // closed-desktop check. Holding dispatch grants no effect authority.
  //
  // An update does not wait for work that yields to it: work that only reads and
  // keeps nothing of what it read once the desktop is closed. Go is told that it
  // ended before the update asks (`settled`).
  reserveAdmitted(
    kind: DesktopWork,
    purpose: ConnectorPurpose = null,
    yields = false,
  ): WorkReservation {
    if (this.work.has(kind)) throw new Error("DESKTOP_WORK_ALREADY_RESERVED");
    // The connector's task is Go's to admit where its effect is asked.
    const entry = kind === "connector-task" ? null : this.facts.enter(kind);
    let left = false;
    const leave = () => {
      if (left || !entry) return;
      left = true;
      const parted = entry
        .then((entered) => (entered.entered ? entered.leave() : undefined))
        .finally(() => this.parting.delete(parted));
      this.parting.add(parted);
    };
    const reservation = {
      refusal: async () => {
        const entered = await entry;
        return !entered || entered.entered ? null : entered.code;
      },
      release: () => {
        if (this.work.get(kind) !== reservation) return;
        this.work.delete(kind);
        if (kind === "connector-task") this.purpose = null;
        this.yielding.delete(reservation);
        leave();
      },
    };
    this.work.set(kind, reservation);
    if (yields) this.yielding.set(reservation, leave);
    if (kind === "connector-task") this.purpose = purpose;
    return reservation;
  }

  /**
   * Go alone counts the tasks and edits that keep an update back. This answers
   * once it has heard of all that ended here, and of the work that yields.
   */
  async settled(): Promise<void> {
    for (const leave of this.yielding.values()) leave();
    await Promise.all(this.parting);
  }

  // Normal-Quit update preparation may enter while Quit is latched, but only
  // after its existing owner has checked the original preparation context.
  enterUpdate(): DesktopReservation | null {
    if (this.update !== null) return null;
    const unhurried = this.hurry();
    const reservation = {
      release: () => {
        if (this.update !== reservation) return;
        this.update = null;
        unhurried();
        void this.facts.changed();
      },
    };
    this.update = reservation;
    void this.facts.changed();
    return reservation;
  }

  async withConfigurationRequest<T>(request: () => Promise<T>): Promise<T> {
    this.requests += 1;
    if (this.requests === 1) void this.facts.changed();
    try {
      return await request();
    } finally {
      this.requests -= 1;
      if (this.requests === 0) void this.facts.changed();
    }
  }

  /**
   * What only the desktop knows to stand before an update. The tasks, the edits
   * and the settings requests under way Go counts itself, and refuses its hold.
   */
  updateBlocker(
    admissionCurrent: boolean,
  ): "UPDATE_WORK_PENDING" | "UPDATE_CONNECTOR_ACTIVE" | null {
    if (
      this.update !== null ||
      !admissionCurrent ||
      this.requests > 0 ||
      this.pending.engineRestart() ||
      this.pending.chatGptReadonlyTask() ||
      this.pending.directChatStart() ||
      this.pending.workspaceEdit() ||
      this.pending.codexAgent() ||
      this.pending.hostCheck()
    )
      return "UPDATE_WORK_PENDING";
    if (this.occupied("connector-task") || this.pending.connectorStart())
      return "UPDATE_CONNECTOR_ACTIVE";
    return null;
  }
}
