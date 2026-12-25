import { randomUUID } from "node:crypto";
import {
  AutomaticUpdatePreferenceResultSchema,
  AutomaticUpdatePreferenceSchema,
  InstallOnQuitPreferenceResultSchema,
  InstallOnQuitPreferenceSchema,
  NormalQuitUpdateRequestSchema,
  UPDATE_BROWSER_STATE_UNKNOWN,
  updateBlockRepeats,
  updateOutcomeUnresolved,
  type NormalQuitUpdateReceipt,
  type NormalQuitUpdateRequest,
  type NormalQuitUpdateState,
} from "../../../src/modules/release/contract/installed";
import type {
  AutomaticUpdatePreference,
  AutomaticUpdatePreferenceResult,
  ConfirmedUpdateRestart,
  InstallOnQuitPreference,
  InstallOnQuitPreferenceResult,
  InstalledUpdaterPorts,
  ReadyUpdate,
  UpdateDownloadProgress,
  UpdateView,
} from "../../../src/modules/release/contract/updater";
import { BridgeError, RequestNotSentError, type Client } from "./client.ts";
import {
  validate,
  type Json,
  type Outcome,
  type ReleaseUpdateEffect,
  type ReleaseUpdateNextResult,
  type ReleaseUpdatePackage,
  type ReleaseUpdatePreference,
  type ReleaseUpdateReceipt,
  type ReleaseUpdateState,
  type ReleaseUpdateView,
} from "./wire.ts";

// How long Go may hold one request, and how much longer the client waits for its
// reply: a reply the client gives up on fails the whole pipe.
const WAIT_MS = 14_000;
const REPLY_MS = 20_000;
// Between two observations of a command that outlived its request.
const WATCH_MS = 500;
// Between two asks of a command that is joined by asking again.
const JOIN_MS = 50;
// A backpressure refusal ran nothing, so the same request may go again. A
// command gives up; effects and answers are asked for until the channel ends.
const ATTEMPTS = 5;
const RETRY_MS = 50;
const MAX_RETRY_MS = 1_000;
const MAX_TIMER_MS = 2_147_483_647;
const MAX_PACKAGE_BYTES = 2_147_483_648;
const CODE = /^[A-Z][A-Z0-9_]{0,100}$/u;
const NOTICE_OUTCOME_UNKNOWN = "UPDATE_NOTICE_OUTCOME_UNKNOWN";
const QUIT_OUTCOME_UNKNOWN = "UPDATE_QUIT_OUTCOME_UNKNOWN";
export const RESTART_REQUIRED = "UPDATE_RESTART_REQUIRED";
const OWNER_UNAVAILABLE = {
  status: "skipped",
  code: "UPDATE_QUIT_OWNER_UNAVAILABLE",
} as const;
const LOST = { result: "lost" } as const;
const DONE = { result: "done" } as const;

type Kind = ReleaseUpdateEffect["kind"];
type Answered = Exclude<Kind, "cancelPending">;
type Eligibility = "eligible" | "relaunch" | "unconfirmed";

const answerShapes: Readonly<Record<Answered, string>> = {
  publish: "ReleaseUpdatePublishAnswer",
  recover: "ReleaseUpdateRecoverAnswer",
  discover: "ReleaseUpdateDiscoverAnswer",
  download: "ReleaseUpdateStageAnswer",
  prepareLocal: "ReleaseUpdateStageAnswer",
  retain: "ReleaseUpdateDoneAnswer",
  skip: "ReleaseUpdateDoneAnswer",
  defer: "ReleaseUpdateDoneAnswer",
  restart: "ReleaseUpdateHandoffAnswer",
  applyOnQuit: "ReleaseUpdateHandoffAnswer",
  restore: "ReleaseUpdateHandoffAnswer",
  notice: "ReleaseUpdateNoticeAnswer",
  noticeSeen: "ReleaseUpdateDoneAnswer",
  noticeFailureResolved: "ReleaseUpdateDoneAnswer",
  readAutomaticUpdatePreference: "ReleaseUpdatePreferenceAnswer",
  writeAutomaticUpdatePreference: "ReleaseUpdatePreferenceAnswer",
  readInstallOnQuitPreference: "ReleaseUpdatePreferenceAnswer",
  writeInstallOnQuitPreference: "ReleaseUpdatePreferenceAnswer",
};

type Method =
  | "check"
  | "manual"
  | "scheduled"
  | "download"
  | "skip"
  | "later"
  | "prepare"
  | "restart"
  | "confirm"
  | "restore"
  | "acknowledge"
  | "automatic"
  | "onquit";

const commandShapes: Readonly<Record<Method, string>> = {
  check: "ReleaseUpdateCheck",
  manual: "ReleaseUpdateCommand",
  scheduled: "ReleaseUpdateCommand",
  download: "ReleaseUpdateCommand",
  skip: "ReleaseUpdateCommand",
  later: "ReleaseUpdateCommand",
  prepare: "ReleaseUpdatePrepare",
  restart: "ReleaseUpdateCommand",
  confirm: "ReleaseUpdateConfirm",
  restore: "ReleaseUpdateRestore",
  acknowledge: "ReleaseUpdateAcknowledge",
  automatic: "ReleaseUpdateAutomatic",
  onquit: "ReleaseUpdateOnQuit",
};

type Reply =
  | Readonly<{ kind: "ok"; data: unknown }>
  // The command still runs: this is not its outcome.
  | Readonly<{ kind: "pending" }>
  // Refused for backpressure every time it was sent: nothing ran.
  | Readonly<{ kind: "busy" }>
  | Readonly<{ kind: "refused" | "unavailable" | "unknown"; code: string }>
  // Nothing will answer on this channel again.
  | Readonly<{ kind: "gone" }>;

const GONE: Reply = { kind: "gone" };

const pause = (millis: number): Promise<void> =>
  new Promise((resolve) => setTimeout(resolve, millis));
const deadline = (): string => String(Date.now() + WAIT_MS);
const text = <K extends string>(name: K, value: string | null | undefined) =>
  (value ? { [name]: value } : {}) as { [P in K]?: string };

function stateOf(data: unknown): ReleaseUpdateState | null {
  return validate("ReleaseUpdateState", data)
    ? (data as ReleaseUpdateState)
    : null;
}

/** The public view of a wire view, without its preference projections. */
function phaseView(view: ReleaseUpdateView): UpdateView {
  const notice = view.notice
    ? {
        notice: {
          key: view.notice.key,
          seen: view.notice.seen,
          blockedBy: view.notice.blockedBy ?? null,
        },
      }
    : {};
  const version = view.version ?? "";
  switch (view.phase) {
    case "idle":
      return {
        phase: "idle",
        checkedAt: view.checkedAt === undefined ? null : Number(view.checkedAt),
        ...text("rollbackVersion", view.rollbackVersion),
        ...text("blockedBy", view.blockedBy),
      };
    case "recovery":
      return { phase: "recovery", version, blockedBy: view.blockedBy ?? null };
    case "checking":
      return { phase: "checking" };
    case "downloading": {
      const progress = view.progress;
      if (!progress) return { phase: "downloading" };
      return {
        phase: "downloading",
        progress:
          progress.stage === "verifying"
            ? { stage: "verifying" }
            : {
                stage: "transferring",
                receivedBytes: Number(progress.receivedBytes),
                totalBytes: Number(progress.totalBytes),
              },
      };
    }
    case "available":
    case "ready": {
      const shared = {
        version,
        deferred: view.deferred === true,
        ...text("notes", view.notes),
        ...notice,
      };
      return view.phase === "available"
        ? { phase: "available", ...shared }
        : {
            phase: "ready",
            blockedBy: view.blockedBy ?? null,
            ...(view.installsByItself ? { installsByItself: true } : {}),
            ...shared,
          };
    }
    case "applying":
      return { phase: "applying", version };
    case "failed":
      return {
        phase: "failed",
        code: view.code ?? "UPDATE_UNCLASSIFIED",
        recoveryRequired: view.recoveryRequired === true,
        ...(view.retryAt === undefined
          ? {}
          : { retryAt: Number(view.retryAt) }),
        ...text("rollbackVersion", view.rollbackVersion),
        ...notice,
      };
  }
}

function automaticChoice(
  held: ReleaseUpdatePreference | undefined,
): AutomaticUpdatePreference | null {
  if (!held || held.status === "refused") return null;
  if (held.status === "confirmed")
    return {
      status: "confirmed",
      enabled: held.enabled,
      ...(held.scope === "download-and-install" ? { scope: held.scope } : {}),
    };
  return { status: held.status, enabled: false, code: held.code ?? "" };
}

function quitChoice(
  held: ReleaseUpdatePreference | undefined,
): InstallOnQuitPreference | null {
  if (!held || held.status === "refused") return null;
  if (held.status === "confirmed")
    return {
      status: "confirmed",
      scope: "install-on-normal-quit",
      enabled: held.enabled,
    };
  return { status: held.status, enabled: false, code: held.code ?? "" };
}

/** A known failure with its code and what it says about recovery, else lost. */
function failure(result: unknown): Json {
  const value = result as
    | { ok?: unknown; code?: unknown; recoveryRequired?: unknown }
    | null
    | undefined;
  if (
    value?.ok !== false ||
    typeof value.code !== "string" ||
    !CODE.test(value.code)
  )
    return LOST;
  const recovery =
    value.recoveryRequired === undefined
      ? "unstated"
      : value.recoveryRequired === true
        ? "required"
        : value.recoveryRequired === false
          ? "not-required"
          : null;
  return recovery ? { result: "refused", code: value.code, recovery } : LOST;
}

const acknowledged = (result: unknown): Json =>
  (result as { ok?: unknown } | null | undefined)?.ok === true
    ? DONE
    : failure(result);

/** Accepted, blocked or unknown; a Quit handoff must have exactly its shape. */
function handoff(outcome: unknown, exact: boolean): Json {
  const value = outcome as
    { status?: unknown; code?: unknown } | null | undefined;
  if (!value) return LOST;
  const keys = Object.keys(value);
  if (value.status === "accepted")
    return exact && keys.length !== 1 ? LOST : { result: "accepted" };
  if (
    (value.status === "blocked" || value.status === "unknown") &&
    typeof value.code === "string" &&
    CODE.test(value.code) &&
    (!exact || keys.every((key) => key === "status" || key === "code"))
  )
    return { result: value.status, code: value.code };
  return LOST;
}

/** A choice the closed schema took, as the answer of its effect. */
function chosen(
  value:
    | AutomaticUpdatePreference
    | AutomaticUpdatePreferenceResult
    | InstallOnQuitPreference
    | InstallOnQuitPreferenceResult,
): Json {
  if (value.status !== "confirmed")
    return {
      result: value.status,
      // Only a read says that its fenced choice is off.
      ...("enabled" in value ? { enabled: value.enabled } : {}),
      code: value.code,
    };
  return {
    result: "confirmed",
    enabled: value.enabled,
    ...text("scope", "scope" in value ? value.scope : undefined),
  };
}

function admissible(
  value: Extract<UpdateDownloadProgress, { stage: "transferring" }>,
  last: number,
  total: number | undefined,
): boolean {
  return (
    Number.isSafeInteger(value.receivedBytes) &&
    Number.isSafeInteger(value.totalBytes) &&
    value.receivedBytes >= 0 &&
    value.receivedBytes >= last &&
    value.receivedBytes <= value.totalBytes &&
    value.totalBytes > 0 &&
    value.totalBytes <= MAX_PACKAGE_BYTES &&
    (total === undefined || value.totalBytes === total)
  );
}

type Refusal = Readonly<{ ok: false; code: string; retryAt: number }>;

/**
 * One installed updater lifetime as the Go service runs it. Go holds the state
 * and decides; this performs each effect it asks for through the desktop's
 * ports, once, and keeps what Go last published or answered for the reads that
 * cannot wait. Once the channel is lost nothing is sent or performed again, and
 * every command of the owner is refused with UPDATE_RESTART_REQUIRED; a core
 * that replaced the lost one is given to a `successor`.
 */
export class UpdateDriver {
  private view: UpdateView = { phase: "idle", checkedAt: null };
  private automatic: AutomaticUpdatePreference;
  private onQuit: InstallOnQuitPreference;
  private safe = false;
  // Counts what can move Go, so an older observation is not taken for now.
  private activity = 0;
  private publications = 0;
  private started = false;
  private initialized = false;
  private closed = false;
  // The close has ended, however it ended.
  private ended = false;
  private lost = false;
  private cancelled = false;
  private noticeTimedOut = false;
  private handedOff = false;
  // Lost with nothing unknown: there is nothing left to wait for.
  private restartRequired = false;
  // As above, and nothing that only the lost core knew would be forgotten.
  private succeeds = false;
  // Later was chosen for a ready package, which no record holds.
  private postponed = false;
  // The last limit a search or a download met. Go holds every request until its
  // end, and a successor's Go learns it from the same refusal.
  private limit: Refusal | null = null;
  private writing = false;
  private commands = 0;
  private readonly taken = new Set<string>();
  // Taken and not yet acknowledged as answered.
  private readonly held = new Map<string, Kind>();
  // Answered, and not yet seen in a published or observed view.
  private readonly unshown = new Set<Kind>();
  private readonly running = new Set<Promise<void>>();
  private readonly packages = new Map<string, ReadyUpdate>();
  private readonly waiting = new Set<() => void>();
  private quit: NormalQuitUpdateState = { status: "idle" };
  private quitAttempt: Promise<NormalQuitUpdateReceipt> | null = null;
  private closing: Promise<void> | null = null;
  private refreshing: Promise<void> | null = null;
  private stale = false;
  private ordered: Promise<unknown> = Promise.resolve();
  private queued = 0;
  private servingNow = false;
  private serving: Promise<void>;
  private serve: () => void;

  constructor(
    private readonly client: Pick<Client, "request">,
    private readonly ports: InstalledUpdaterPorts,
    // Told of the core of this lifetime, whose methods the ports use too.
    private readonly over: (client: Pick<Client, "request">) => void = () =>
      undefined,
  ) {
    over(client);
    this.automatic = ports.readAutomaticUpdatePreference
      ? {
          status: "blocked",
          enabled: false,
          code: "UPDATE_AUTOMATIC_PREFERENCE_NOT_LOADED",
        }
      : { status: "confirmed", enabled: false };
    this.onQuit = ports.readInstallOnQuitPreference
      ? {
          status: "blocked",
          enabled: false,
          code: "UPDATE_QUIT_PREFERENCE_NOT_LOADED",
        }
      : {
          status: "confirmed",
          scope: "install-on-normal-quit",
          enabled: false,
        };
    let serve!: () => void;
    this.serving = new Promise((resolve) => {
      serve = resolve;
    });
    this.serve = () => {
      this.servingNow = true;
      serve();
    };
  }

  snapshot(): UpdateView {
    return {
      ...this.view,
      ...(this.ports.readAutomaticUpdatePreference
        ? { automaticUpdatePreference: this.automatic }
        : {}),
      ...(this.ports.readInstallOnQuitPreference
        ? { installOnQuitPreference: this.onQuit }
        : {}),
    };
  }

  ownerHandoffSafe(): boolean {
    // A window opened after the loss binds to the view that asks for a restart.
    const owned = this.restartRequired || (this.safe && !this.lost);
    return owned && !this.isClosing() && !this.noticeTimedOut;
  }

  automaticUpdatePreference(): AutomaticUpdatePreference {
    return this.automatic;
  }

  installOnQuitPreference(): InstallOnQuitPreference {
    return this.onQuit;
  }

  normalQuitUpdateState(): NormalQuitUpdateState {
    return this.quit;
  }

  initialize(): Promise<void> {
    if (this.started || this.isClosing()) return Promise.resolve();
    this.started = true;
    return this.open();
  }

  check(manual = false): Promise<void> {
    return this.run("check", { manual });
  }

  manualCheck(): Promise<void> {
    return this.run("manual", {});
  }

  /** The timer's. Nobody waits for its answer, so a loss refuses nothing. */
  async scheduledCheck(): Promise<void> {
    try {
      await this.run("scheduled", {});
    } catch (error) {
      if ((error as Partial<BridgeError>).code !== RESTART_REQUIRED)
        throw error;
    }
  }

  download(): Promise<void> {
    return this.run("download", {}, true);
  }

  skip(): Promise<void> {
    return this.run("skip", {}, true);
  }

  later(): Promise<void> {
    if (this.usable() && this.view.phase === "ready") this.postponed = true;
    return this.run("later", {}, true);
  }

  prepareLocal(expectedReadyBuildId?: string): Promise<void> {
    return this.run(
      "prepare",
      expectedReadyBuildId === undefined
        ? {}
        : { expectedBuildId: expectedReadyBuildId },
    );
  }

  restartConfirmed(version: string): Promise<void> {
    return this.restart({ kind: "interrupt-browser", version });
  }

  restart(confirmation?: ConfirmedUpdateRestart): Promise<void> {
    return confirmation
      ? this.run("confirm", { version: confirmation.version }, true)
      : this.run("restart", {}, true);
  }

  restore(action: "recover" | "rollback"): Promise<void> {
    return this.run("restore", { action }, true);
  }

  acknowledgeNotice(key: string): Promise<void> {
    return this.run("acknowledge", { key });
  }

  setAutomaticUpdatePreference(
    enabled: boolean,
    scope?: "download-and-install",
  ): Promise<AutomaticUpdatePreferenceResult> {
    const refused = (code: string) =>
      Promise.resolve({ status: "refused", code } as const);
    if (this.refuses()) return refused(RESTART_REQUIRED);
    if (this.automatic.status === "unknown")
      return Promise.resolve({ status: "unknown", code: this.automatic.code });
    if (
      typeof enabled !== "boolean" ||
      (scope !== undefined && scope !== "download-and-install")
    )
      return refused("UPDATE_AUTOMATIC_PREFERENCE_INVALID");
    if (!this.usable() || this.writing)
      return refused("UPDATE_AUTOMATIC_PREFERENCE_UNAVAILABLE");
    return this.write<AutomaticUpdatePreferenceResult>(
      "automatic",
      { enabled, ...(scope ? { scope } : {}) },
      {
        unavailable: "UPDATE_AUTOMATIC_PREFERENCE_UNAVAILABLE",
        unknown: "UPDATE_AUTOMATIC_PREFERENCE_OUTCOME_UNKNOWN",
      },
      () => this.automatic,
    );
  }

  setInstallOnQuitPreference(
    enabled: boolean,
  ): Promise<InstallOnQuitPreferenceResult> {
    const refused = (code: string) =>
      Promise.resolve({ status: "refused", code } as const);
    if (this.refuses()) return refused(RESTART_REQUIRED);
    if (this.onQuit.status === "unknown")
      return Promise.resolve({ status: "unknown", code: this.onQuit.code });
    if (typeof enabled !== "boolean")
      return refused("UPDATE_QUIT_PREFERENCE_INVALID");
    if (!this.usable() || this.writing)
      return refused("UPDATE_QUIT_PREFERENCE_UNAVAILABLE");
    return this.write<InstallOnQuitPreferenceResult>(
      "onquit",
      { enabled },
      {
        unavailable: "UPDATE_QUIT_PREFERENCE_UNAVAILABLE",
        unknown: "UPDATE_QUIT_PREFERENCE_OUTCOME_UNKNOWN",
      },
      () => this.onQuit,
    );
  }

  /** One attempt per lifetime. No wait in it passes the caller's deadline. */
  applyOnNormalQuit(
    request: NormalQuitUpdateRequest,
  ): Promise<NormalQuitUpdateReceipt> {
    const parsed = NormalQuitUpdateRequestSchema.safeParse(request);
    if (!parsed.success)
      return Promise.resolve({
        status: "blocked",
        code: "UPDATE_QUIT_REQUEST_INVALID",
      });
    if (this.quitAttempt) return this.quitAttempt;
    const wasClosing = this.closed;
    const { deadlineAt } = parsed.data;
    this.quit = { status: "pending", deadlineAt };
    this.moved();
    let settle!: (receipt: NormalQuitUpdateReceipt) => void;
    // Held before a port is asked, so re-entry finds this attempt.
    this.quitAttempt = new Promise((resolve) => {
      settle = resolve;
    });
    void this.applying(deadlineAt, wasClosing).then((receipt) => {
      this.quit = { status: "settled", deadlineAt, receipt };
      settle(receipt);
    });
    return this.quitAttempt;
  }

  /** Resolves only on a close Go confirmed. */
  close(): Promise<void> {
    if (this.closing) return this.closing;
    this.closed = true;
    this.moved();
    return (this.closing = this.drain().finally(() => {
      this.ended = true;
    }));
  }

  /**
   * The next lifetime, over the core that replaced a lost one: it begins as a
   * launch does, from the records on disk, and nothing is asked again for this
   * one. Null where the lost core left anything open. That is known here, since
   * every effect runs in this process through the ports: what Go asked and was
   * not taken never ran. The ports stay, with what they hold as unknown.
   */
  successor(client: Pick<Client, "request">): UpdateDriver | null {
    if (!this.succeeds || this.isClosing()) return null;
    this.succeeds = false;
    const next = new UpdateDriver(client, this.ports, this.over);
    next.limit = this.limit;
    return next;
  }

  // --- commands ---

  private isClosing(): boolean {
    return this.closed || this.quit.status !== "idle";
  }

  private usable(): boolean {
    return this.initialized && !this.lost && !this.isClosing();
  }

  // Nothing takes a command any more. A Quit has its own answer.
  private refuses(): boolean {
    return this.lost && !this.isClosing();
  }

  // Whether the view a loss left tells how a command under way ended.
  private tells(method: Method): boolean {
    const { view } = this;
    if (method === "acknowledge" && "notice" in view)
      return updateOutcomeUnresolved(view.notice?.blockedBy);
    return (
      view.phase === "failed" ||
      view.phase === "applying" ||
      view.phase === "unavailable"
    );
  }

  private moved(): void {
    this.activity++;
    this.safe = false;
  }

  private async open(): Promise<void> {
    const opened = this.call(
      "release.update.open",
      {
        deadlineMillis: deadline(),
        ports: {
          readAutomatic: !!this.ports.readAutomaticUpdatePreference,
          writeAutomatic: !!this.ports.writeAutomaticUpdatePreference,
          readOnQuit: !!this.ports.readInstallOnQuitPreference,
          writeOnQuit: !!this.ports.writeInstallOnQuitPreference,
          notice: !!this.ports.notice,
          noticeSeen: !!this.ports.noticeSeen,
          failureResolved: !!this.ports.noticeFailureResolved,
          prepareLocal: !!this.ports.prepareLocal,
          applyOnQuit: !!this.ports.applyOnQuit,
        },
      },
      randomUUID(),
    );
    // Go asks for effects while it initializes, so they are taken at once.
    void this.poll();
    const reply = await opened;
    this.serve();
    const state = reply.kind === "ok" ? stateOf(reply.data) : null;
    if (!state || state.initializing) {
      // An initialize that still runs or failed is read from its state.
      if (!state && reply.kind !== "pending" && reply.kind !== "unknown")
        return this.lose();
      await this.watch((observed) => !observed.initializing);
    }
    if (this.lost) return;
    this.initialized = true;
    await this.refresh();
  }

  private command(
    method: Method,
    fields: Readonly<Record<string, Json>>,
  ): Promise<Reply> {
    const body = { deadlineMillis: deadline(), ...fields };
    // What the wire cannot carry is not sent: Go would ignore it as well.
    if (!validate(commandShapes[method], body))
      return Promise.resolve({ kind: "refused", code: "invalid_request" });
    return this.call(`release.update.${method}`, body, randomUUID());
  }

  // Commands whose order matters go out one after another's reply.
  private inOrder<T>(send: () => Promise<T>): Promise<T> {
    const sent = this.queued === 0 ? send() : this.ordered.then(send);
    this.queued++;
    const after = () => {
      this.queued--;
    };
    this.ordered = sent.then(after, after);
    return sent;
  }

  private async run(
    method: Method,
    fields: Readonly<Record<string, Json>>,
    ordered = false,
  ): Promise<void> {
    if (this.refuses()) throw new BridgeError("refused", RESTART_REQUIRED);
    if (!this.usable()) return;
    this.commands++;
    this.moved();
    try {
      const send = () => this.command(method, fields);
      const reply = await (ordered ? this.inOrder(send) : send());
      if (reply.kind === "pending") await this.watch(quiet);
      else if (reply.kind === "unknown")
        throw new BridgeError("unknown", reply.code);
      if (this.refuses() && !this.tells(method))
        throw new BridgeError("refused", RESTART_REQUIRED);
    } finally {
      this.commands--;
      await this.refresh();
    }
  }

  private async write<
    T extends AutomaticUpdatePreferenceResult | InstallOnQuitPreferenceResult,
  >(
    method: "automatic" | "onquit",
    fields: Readonly<Record<string, Json>>,
    codes: Readonly<{ unavailable: string; unknown: string }>,
    held: () => AutomaticUpdatePreference | InstallOnQuitPreference,
  ): Promise<T> {
    this.writing = true;
    this.commands++;
    this.moved();
    const result = (value: object) => value as T;
    const settled = (
      choice: AutomaticUpdatePreference | InstallOnQuitPreference | null,
    ): T => {
      if (choice?.status === "confirmed") return result(choice);
      if (choice)
        return result({
          status: choice.status === "unknown" ? "unknown" : "refused",
          code: choice.code,
        });
      return result({ status: "unknown", code: codes.unknown });
    };
    try {
      const reply = await this.inOrder(() => this.command(method, fields));
      if (reply.kind === "pending") {
        await this.watch(quiet);
        return settled(this.lost ? null : held());
      }
      if (
        reply.kind === "busy" ||
        reply.kind === "refused" ||
        (reply.kind === "unavailable" && reply.code === "update_closed")
      )
        return result({ status: "refused", code: codes.unavailable });
      if (
        reply.kind !== "ok" ||
        !validate("ReleaseUpdatePreference", reply.data)
      )
        return settled(null);
      const written = reply.data as ReleaseUpdatePreference;
      if (written.status !== "confirmed")
        return result({
          status: written.status === "unknown" ? "unknown" : "refused",
          code: written.code ?? "",
        });
      return settled(
        method === "automatic" ? automaticChoice(written) : quitChoice(written),
      );
    } finally {
      this.writing = false;
      this.commands--;
      await this.refresh();
    }
  }

  // --- quit and close ---

  private async applying(
    deadlineAt: number,
    wasClosing: boolean,
  ): Promise<NormalQuitUpdateReceipt> {
    if (wasClosing || this.lost) return this.withoutOwner();
    if (!this.initialized) {
      this.tell(deadlineAt);
      return OWNER_UNAVAILABLE;
    }
    // A busy owner refuses whatever the host could install, so it is not asked.
    let eligibility: Eligibility = "unconfirmed";
    if (!this.writing && ![...this.held.values()].some((kind) => works(kind)))
      try {
        eligibility =
          this.ports.canInstallOnNormalQuit?.() === false
            ? "relaunch"
            : "eligible";
      } catch {
        eligibility = "unconfirmed";
      }
    let now = Number.NaN;
    try {
      now = this.ports.now();
    } catch {
      /* Without a clock no wait can be bounded. */
    }
    if (!Number.isFinite(now) || now >= deadlineAt) {
      // Go is told, so it starts nothing more, and may not apply.
      this.tell(deadlineAt);
      return Number.isFinite(now)
        ? { status: "skipped", code: "UPDATE_QUIT_DEADLINE_EXPIRED" }
        : { status: "blocked", code: "UPDATE_QUIT_CLOCK_UNREADABLE" };
    }
    let timer: ReturnType<typeof setTimeout> | undefined;
    const late = new Promise<"late">((resolve) => {
      timer = setTimeout(
        () => resolve("late"),
        Math.min(deadlineAt - now, MAX_TIMER_MS),
      );
    });
    const unknown = {
      status: "unknown",
      code: QUIT_OUTCOME_UNKNOWN,
    } as const;
    try {
      let asked = false;
      for (;;) {
        const reply = await Promise.race([
          this.askQuit(deadlineAt, eligibility),
          late,
        ]);
        if (reply === "late") return unknown;
        if (reply.kind === "pending") {
          asked = true;
          if ((await Promise.race([pause(JOIN_MS), late])) === "late")
            return unknown;
          continue;
        }
        if (
          reply.kind === "ok" &&
          validate("ReleaseUpdateReceipt", reply.data)
        ) {
          const receipt = reply.data as ReleaseUpdateReceipt;
          await Promise.race([this.refresh(), late]);
          return receipt.status === "accepted"
            ? { status: "accepted", relaunch: false }
            : {
                status: receipt.status,
                code: receipt.code ?? QUIT_OUTCOME_UNKNOWN,
              };
        }
        // Only a first ask that was refused is known to have run nothing.
        return !asked &&
          (reply.kind === "busy" ||
            reply.kind === "refused" ||
            reply.kind === "unavailable")
          ? OWNER_UNAVAILABLE
          : unknown;
      }
    } finally {
      clearTimeout(timer);
    }
  }

  private askQuit(
    deadlineAt: number,
    eligibility: Eligibility,
  ): Promise<Reply> {
    return this.call(
      "release.update.quit",
      {
        deadlineMillis: deadline(),
        kind: "ordinary-quit",
        deadlineAt: String(deadlineAt),
        eligibility,
      },
      randomUUID(),
    );
  }

  private tell(deadlineAt: number): void {
    if (this.started) void this.askQuit(deadlineAt, "unconfirmed");
  }

  private withoutOwner(): NormalQuitUpdateReceipt {
    const view = this.view;
    return this.lost &&
      view.phase === "failed" &&
      view.recoveryRequired &&
      updateOutcomeUnresolved(view.code)
      ? { status: "unknown", code: view.code }
      : OWNER_UNAVAILABLE;
  }

  private async drain(): Promise<void> {
    if (!this.started) return this.cancel();
    await this.serving;
    // Go is gone, and it left nothing whose end could be unknown.
    let confirmed = this.restartRequired;
    let refusals = 0;
    while (!this.lost) {
      const reply = await this.call(
        "release.update.close",
        { deadlineMillis: deadline() },
        randomUUID(),
      );
      if (reply.kind === "ok") {
        confirmed = true;
        break;
      }
      const notRun =
        reply.kind === "busy" ||
        (reply.kind === "refused" && reply.code === "update_not_open");
      if (reply.kind !== "pending" && !(notRun && ++refusals < ATTEMPTS)) break;
      await pause(JOIN_MS);
    }
    await Promise.allSettled([...this.running]);
    if (this.lost) this.cancel();
    if (confirmed) await this.refresh();
    if (!confirmed || this.noticeTimedOut)
      throw new Error(NOTICE_OUTCOME_UNKNOWN);
  }

  private cancel(): void {
    if (this.cancelled) return;
    this.cancelled = true;
    try {
      this.ports.cancelPending();
    } catch {
      /* Cancellation is a request; what runs still settles. */
    }
  }

  // --- the channel ---

  private async call(
    method: string,
    body: Json | (() => Json),
    operationId?: string,
  ): Promise<Reply> {
    // Giving up on these would leave an update unknown for a busy moment.
    const persistent =
      method === "release.update.next" || method === "release.update.answer";
    for (let attempt = 1; ; attempt++) {
      if (this.lost) return GONE;
      let outcome: Outcome | "gone" | "busy";
      try {
        outcome = await this.unlessLost(
          this.client.request(
            method,
            typeof body === "function" ? body() : body,
            {
              ...(operationId ? { operationId } : {}),
              timeoutMs: REPLY_MS,
            },
          ),
        );
      } catch (error) {
        outcome =
          error instanceof RequestNotSentError && error.code === "backpressure"
            ? "busy"
            : "gone";
      }
      if (
        typeof outcome !== "string" &&
        outcome.status === "unavailable" &&
        outcome.code === "handler_backpressure"
      )
        outcome = "busy";
      if (outcome === "busy") {
        if (persistent ? this.ended : attempt >= ATTEMPTS)
          return { kind: "busy" };
        await pause(Math.min(RETRY_MS * attempt, MAX_RETRY_MS));
        continue;
      }
      if (
        outcome === "gone" ||
        (outcome.status === "unavailable" &&
          outcome.code === "update_unavailable")
      ) {
        this.lose();
        return GONE;
      }
      if (outcome.status === "ok") return { kind: "ok", data: outcome.data };
      const code = outcome.code ?? "";
      if (code === "update_command_pending") return { kind: "pending" };
      return {
        kind:
          outcome.status === "unavailable"
            ? "unavailable"
            : outcome.status === "unknown"
              ? "unknown"
              : "refused",
        code,
      };
    }
  }

  // A reply in flight is not waited for once the channel is known to be lost.
  private unlessLost<T>(work: Promise<T>): Promise<T | "gone"> {
    return new Promise((resolve, reject) => {
      const drop = () => resolve("gone");
      this.waiting.add(drop);
      work.then(
        (value) => {
          this.waiting.delete(drop);
          resolve(value);
        },
        (error: unknown) => {
          this.waiting.delete(drop);
          reject(error);
        },
      );
    });
  }

  private async observe(): Promise<ReleaseUpdateState | null> {
    const published = this.publications;
    const before = this.activity;
    const reply = await this.call("release.update.status", {});
    const state = reply.kind === "ok" ? stateOf(reply.data) : null;
    if (!state || this.lost) return null;
    if (state.lost) {
      this.lose();
      return null;
    }
    // A view published since the question is newer than the answer may be.
    if (published !== this.publications) return state;
    this.hold(state.view);
    this.automatic =
      automaticChoice(
        state.view.automaticUpdatePreference ??
          state.heldAutomaticUpdatePreference,
      ) ?? this.automatic;
    this.onQuit =
      quitChoice(
        state.view.installOnQuitPreference ?? state.heldInstallOnQuitPreference,
      ) ?? this.onQuit;
    if (
      before === this.activity &&
      this.held.size === 0 &&
      this.commands === 0
    ) {
      this.safe = state.handoffSafe;
      this.unshown.clear();
    }
    return state;
  }

  private refresh(): Promise<void> {
    if (this.refreshing) {
      this.stale = true;
      return this.refreshing;
    }
    const again = async () => {
      do {
        this.stale = false;
        await this.observe();
      } while (this.stale && !this.lost);
      this.refreshing = null;
    };
    if (this.lost) return Promise.resolve();
    return (this.refreshing = again());
  }

  // A command that outlived its request is never sent again. It has ended once
  // nothing is held here and Go is twice seen at rest.
  private async watch(
    ended: (state: ReleaseUpdateState) => boolean,
  ): Promise<void> {
    let rested = 0;
    while (!this.lost && rested < 2) {
      const before = this.activity;
      const state = await this.observe();
      // A closing owner starts nothing more, and may show its work forever.
      rested =
        state &&
        (this.isClosing() || ended(state)) &&
        this.held.size === 0 &&
        before === this.activity
          ? rested + 1
          : 0;
      if (rested < 2) await pause(WATCH_MS);
    }
  }

  // --- effects ---

  private async poll(): Promise<void> {
    let refusals = 0;
    while (!this.lost) {
      // Backpressure can outlast a deadline, so each attempt names its own.
      const reply = await this.call("release.update.next", () => ({
        deadlineMillis: deadline(),
      }));
      // A reply already resolved is not taken back by a loss in the same turn.
      // Busy is given only once the driver has closed.
      if (this.lost || reply.kind === "busy") return;
      if (
        reply.kind === "ok" &&
        validate("ReleaseUpdateNextResult", reply.data)
      ) {
        const { effect } = reply.data as ReleaseUpdateNextResult;
        if (effect) this.take(effect);
        continue;
      }
      // A drained service after this driver's close hands out nothing more.
      if (
        this.closed &&
        reply.kind === "unavailable" &&
        reply.code === "update_closed"
      )
        return;
      if (
        reply.kind === "refused" &&
        reply.code === "update_not_open" &&
        !this.servingNow &&
        ++refusals < ATTEMPTS
      ) {
        await pause(RETRY_MS);
        continue;
      }
      return this.lose();
    }
  }

  // Publications and cancellation are done here, in the order taken; every other
  // effect runs beside the rest.
  private take(effect: ReleaseUpdateEffect): void {
    if (this.lost) return;
    this.serve();
    const id = effect.effect;
    if (id !== undefined) {
      if (this.taken.has(id)) return;
      this.taken.add(id);
    }
    this.moved();
    this.dispatch(effect);
    // Go may have changed what it shows without publishing it, as it does for a
    // choice being written or a view its notice is still being asked for.
    void this.refresh();
  }

  private dispatch(effect: ReleaseUpdateEffect): void {
    const id = effect.effect;
    if (effect.kind === "cancelPending") return this.cancel();
    if (effect.kind === "publish") {
      const body = this.publish(effect.view);
      if (id === undefined) return;
      this.held.set(id, "publish");
      void this.answer(id, "publish", body);
      return;
    }
    if (id === undefined) return;
    this.held.set(id, effect.kind);
    const work: Promise<void> = this.perform(id, effect).finally(() =>
      this.running.delete(work),
    );
    this.running.add(work);
  }

  private hold(view: ReleaseUpdateView): void {
    this.view = phaseView(view);
    this.automatic =
      automaticChoice(view.automaticUpdatePreference) ?? this.automatic;
    this.onQuit = quitChoice(view.installOnQuitPreference) ?? this.onQuit;
  }

  private publish(view: ReleaseUpdateView | undefined): Json {
    if (!view) return LOST;
    this.publications++;
    this.unshown.clear();
    this.hold(view);
    try {
      this.ports.publish(this.snapshot());
      return DONE;
    } catch {
      return LOST;
    }
  }

  private async perform(
    id: string,
    effect: ReleaseUpdateEffect,
  ): Promise<void> {
    const kind = effect.kind as Answered;
    let body: Json;
    try {
      body = await this.ask(id, effect);
    } catch (error) {
      // A notice write that timed out was abandoned, not cancelled, so it may
      // still land: nothing is confirmed after it.
      if ((error as Error | null)?.name === "UpdateNoticeTimeoutError") {
        this.noticeTimedOut = true;
        this.safe = false;
      }
      body = LOST;
    }
    await this.answer(id, kind, body);
  }

  private async answer(id: string, kind: Answered, body: Json): Promise<void> {
    if (this.lost) return;
    this.activity++;
    const reply = await this.call(
      "release.update.answer",
      {
        effect: id,
        kind,
        body: validate(answerShapes[kind], body) ? body : LOST,
      },
      randomUUID(),
    );
    if (this.lost || reply.kind === "busy") return;
    // An effect Go no longer awaits was abandoned there; any other refusal
    // leaves it waiting for an answer that is never sent twice.
    if (
      reply.kind !== "ok" &&
      !(
        reply.kind === "refused" &&
        reply.code === "update_effect_not_outstanding"
      )
    )
      return this.lose();
    if (
      reply.kind === "ok" &&
      (body as { result?: unknown }).result === "accepted"
    )
      this.handOff();
    if (this.held.delete(id) && kind !== "publish") this.unshown.add(kind);
    void this.refresh();
  }

  private async ask(id: string, effect: ReleaseUpdateEffect): Promise<Json> {
    const ports = this.ports;
    switch (effect.kind) {
      case "recover": {
        const found = await ports.recover();
        if (!found.ok) return failure(found);
        return {
          result: "restored",
          restored: {
            ...(found.update ? { package: this.keep(found.update) } : {}),
            ...text("rollbackVersion", found.rollbackVersion),
            ...text("recoveryVersion", found.recoveryVersion),
          },
        };
      }
      case "discover": {
        const { limit } = this;
        const found =
          limit && ports.now() < limit.retryAt ? limit : await ports.discover();
        if (!found.ok) return this.limited(found);
        if (!found.available)
          return { result: "found", found: { available: false } };
        return {
          result: "found",
          found: {
            available: true,
            version: found.version,
            buildId: found.buildId,
            deferred: found.deferred,
            ...text("notes", found.notes),
          },
        };
      }
      case "download":
        return this.transfer(id);
      case "prepareLocal":
        return this.staged(await ports.prepareLocal!());
      case "retain": {
        const refusal = await ports.retain(this.package(effect));
        return refusal ? failure(refusal) : DONE;
      }
      case "skip":
        return acknowledged(await ports.skip(effect.buildId!));
      case "defer":
        return acknowledged(await ports.defer(effect.buildId!));
      case "restart": {
        const update = this.package(effect);
        const version = effect.confirmedVersion;
        return handoff(
          await (version === undefined
            ? ports.restart(update)
            : ports.restart(update, { kind: "interrupt-browser", version })),
          false,
        );
      }
      case "applyOnQuit":
        return handoff(
          await ports.applyOnQuit!(this.package(effect), {
            kind: "ordinary-quit",
            deadlineAt: Number(effect.deadlineAt),
            relaunch: false,
            requestQuit: false,
          }),
          true,
        );
      case "restore":
        return handoff(await ports.restore(effect.action!), false);
      case "notice": {
        const { automaticUpdatePreference, installOnQuitPreference, ...view } =
          effect.view!;
        const notice = await ports.notice!(
          phaseView(view),
          effect.version ?? null,
          effect.reuse === true,
        );
        return {
          result: "notice",
          notice: {
            key: notice.key,
            seen: notice.seen,
            ...(notice.blockedBy === null
              ? {}
              : { blockedBy: notice.blockedBy }),
          },
        };
      }
      case "noticeSeen":
        return acknowledged(await ports.noticeSeen!(effect.key!));
      case "noticeFailureResolved":
        return acknowledged(await ports.noticeFailureResolved!());
      case "readAutomaticUpdatePreference":
        return chosen(
          AutomaticUpdatePreferenceSchema.parse(
            await ports.readAutomaticUpdatePreference!(),
          ),
        );
      case "writeAutomaticUpdatePreference":
        return chosen(
          AutomaticUpdatePreferenceResultSchema.parse(
            await ports.writeAutomaticUpdatePreference!(
              effect.enabled!,
              effect.scope,
            ),
          ),
        );
      case "readInstallOnQuitPreference": {
        const read = InstallOnQuitPreferenceSchema.safeParse(
          await ports.readInstallOnQuitPreference!(),
        );
        // A record of another shape is no consent, which is not unreadable.
        return read.success
          ? chosen(read.data)
          : { result: "blocked", code: "UPDATE_QUIT_PREFERENCE_INVALID" };
      }
      case "writeInstallOnQuitPreference": {
        const written = InstallOnQuitPreferenceResultSchema.safeParse(
          await ports.writeInstallOnQuitPreference!(effect.enabled!),
        );
        // An echo of another shape is a mismatch, as one of another value is.
        return written.success
          ? chosen(written.data)
          : { result: "unknown", code: "UPDATE_QUIT_PREFERENCE_ACK_MISMATCH" };
      }
      case "publish":
      case "cancelPending":
        return LOST;
    }
  }

  // Go took the helper's acceptance. It shows applying without publishing it
  // for a Quit, so the ready view is not left to say otherwise.
  private handOff(): void {
    this.handedOff = true;
    if (this.view.phase === "ready")
      this.view = { phase: "applying", version: this.view.version };
  }

  private keep(update: ReadyUpdate): Json {
    const manifest = update.manifest;
    const value: ReleaseUpdatePackage = {
      handle: update.handle,
      version: manifest.version,
      buildId: manifest.buildId,
      archiveSha256: manifest.archiveSha256,
      artifactSha256: manifest.artifactSha256,
      ...text("notes", update.notes),
    };
    this.packages.set(`${value.handle} ${value.buildId}`, update);
    return value as unknown as Json;
  }

  // Go names a package by its facts; the port takes the one it gave.
  private package(effect: ReleaseUpdateEffect): ReadyUpdate {
    const named = effect.package;
    const update =
      named && this.packages.get(`${named.handle} ${named.buildId}`);
    if (
      !update ||
      named.handle !== update.handle ||
      named.version !== update.manifest.version ||
      named.buildId !== update.manifest.buildId ||
      named.archiveSha256 !== update.manifest.archiveSha256 ||
      named.artifactSha256 !== update.manifest.artifactSha256
    )
      throw new Error("update package unknown");
    return update;
  }

  private staged(
    result: Awaited<ReturnType<InstalledUpdaterPorts["download"]>>,
  ): Json {
    return result.ok
      ? { result: "staged", package: this.keep(result.update) }
      : this.limited(result);
  }

  // A refused search or download, with the end of the limit it met.
  private limited(
    result: Omit<Refusal, "retryAt"> & { retryAt?: number },
  ): Json {
    const refused = failure(result);
    const { ok, code, retryAt } = result;
    if (
      refused === LOST ||
      retryAt === undefined ||
      !Number.isSafeInteger(retryAt) ||
      retryAt < 0
    )
      return refused;
    this.limit = { ok, code, retryAt };
    return { ...(refused as object), retryAt: String(retryAt) };
  }

  // At most one progress request is out and the newest value waits for it; the
  // last one is sent before the download is answered.
  private async transfer(effect: string): Promise<Json> {
    let open = true;
    let last = -1;
    let total: number | undefined;
    let verifying = false;
    let next: Json | null = null;
    let sending: Promise<void> | null = null;
    const send = async () => {
      while (next !== null && !this.lost) {
        const body = next;
        next = null;
        const reply = await this.call(
          "release.update.progress",
          body,
          randomUUID(),
        );
        if (reply.kind === "refused") break;
      }
      sending = null;
    };
    const report = (value: UpdateDownloadProgress): void => {
      if (!open || verifying || this.lost) return;
      if (value.stage === "verifying") {
        verifying = true;
        next = { effect, stage: "verifying" };
      } else if (
        value.stage === "transferring" &&
        admissible(value, last, total)
      ) {
        last = value.receivedBytes;
        total = value.totalBytes;
        next = {
          effect,
          stage: "transferring",
          receivedBytes: String(last),
          totalBytes: String(total),
        };
      } else return;
      sending ??= send();
    };
    try {
      return this.staged(await this.ports.download(report));
    } finally {
      open = false;
      await sending;
    }
  }

  // --- the end of the channel ---

  // Nothing is sent or performed again. What was held or not yet shown is left
  // unknown: never refused, and never at rest.
  private lose(): void {
    if (this.lost) return;
    this.lost = true;
    // An abandoned notice write may still land.
    const rested =
      this.held.size === 0 &&
      this.unshown.size === 0 &&
      this.commands === 0 &&
      !this.noticeTimedOut &&
      !this.postponed;
    // No record holds a final block: a next core would hand the package over.
    const blocked = this.view.phase === "ready" ? this.view.blockedBy : null;
    const repeats = blocked === null || updateBlockRepeats(blocked);
    this.moved();
    for (const drop of this.waiting) drop();
    this.waiting.clear();
    this.serve();
    // Go never asked for anything: no core, or one that refused this updater.
    const untouched =
      !this.initialized && this.taken.size === 0 && this.publications === 0;
    const before = JSON.stringify(this.snapshot());
    const unknown = this.forget(untouched);
    // The timer asks Go, so nothing installs a ready package now.
    if (this.view.phase === "ready") {
      const { installsByItself, ...left } = this.view;
      this.view = left;
    }
    // A shown button would do nothing, so only a view that holds an outcome, or
    // a helper's work, stays. A choice is shown beside either.
    const restart =
      !this.isClosing() && !this.handedOff && reconciled(this.view);
    this.restartRequired = restart && !unknown;
    this.succeeds =
      this.restartRequired &&
      rested &&
      repeats &&
      this.automatic.status !== "unknown" &&
      this.onQuit.status !== "unknown";
    // For a successor nothing runs that could be cancelled: it has the ports.
    if (!this.succeeds) this.cancel();
    if (this.isClosing()) return;
    if (restart) this.view = { phase: "unavailable", code: RESTART_REQUIRED };
    if (JSON.stringify(this.snapshot()) === before) return;
    try {
      this.ports.publish(this.snapshot());
    } catch {
      /* The held view stays readable. */
    }
  }

  // Says whether anything that was asked may still have happened, or happen. A
  // search and the reading of a choice leave nothing of the kind.
  private forget(untouched: boolean): boolean {
    const open = new Set<Kind>([...this.held.values(), ...this.unshown]);
    const any = (...kinds: Kind[]) => kinds.some((kind) => open.has(kind));
    // A handoff Go took stays applying: there is nothing unknown about it.
    const failure =
      this.handedOff || untouched
        ? null
        : unfinished(any, this.view.phase, this.initialized);
    if (failure) this.view = { phase: "failed", ...failure };

    const view = this.view;
    const noticed = any("notice", "noticeSeen", "noticeFailureResolved");
    if (
      noticed &&
      (view.phase === "available" ||
        view.phase === "ready" ||
        view.phase === "failed")
    )
      this.view = {
        ...view,
        notice: {
          key: view.notice?.key ?? "unconfirmed",
          seen: false,
          blockedBy: NOTICE_OUTCOME_UNKNOWN,
        },
      };

    let written = false;
    const lostChoice = (
      held: AutomaticUpdatePreference | InstallOnQuitPreference,
      write: Kind,
      read: Kind,
      unknown: string,
      unreadable: string,
    ) => {
      const code = held.status === "confirmed" ? "" : held.code;
      if (any(write) || code.endsWith("_WRITING")) {
        written = true;
        return { status: "unknown", enabled: false, code: unknown } as const;
      }
      if (any(read) || code.endsWith("_NOT_LOADED"))
        return { status: "blocked", enabled: false, code: unreadable } as const;
      return held;
    };
    this.automatic = lostChoice(
      this.automatic,
      "writeAutomaticUpdatePreference",
      "readAutomaticUpdatePreference",
      "UPDATE_AUTOMATIC_PREFERENCE_OUTCOME_UNKNOWN",
      "UPDATE_AUTOMATIC_PREFERENCE_UNREADABLE",
    ) as AutomaticUpdatePreference;
    this.onQuit = lostChoice(
      this.onQuit,
      "writeInstallOnQuitPreference",
      "readInstallOnQuitPreference",
      "UPDATE_QUIT_PREFERENCE_OUTCOME_UNKNOWN",
      "UPDATE_QUIT_PREFERENCE_UNREADABLE",
    ) as InstallOnQuitPreference;
    return failure?.recoveryRequired === true || noticed || written;
  }
}

/** A view that holds no outcome still to be reconciled. */
function reconciled(view: UpdateView): boolean {
  if (view.phase === "applying" || view.phase === "recovery") return false;
  if (
    view.phase === "failed" &&
    (view.recoveryRequired || updateOutcomeUnresolved(view.code))
  )
    return false;
  if (
    view.phase === "ready" &&
    view.blockedBy !== UPDATE_BROWSER_STATE_UNKNOWN &&
    updateOutcomeUnresolved(view.blockedBy)
  )
    return false;
  return !("notice" in view && updateOutcomeUnresolved(view.notice?.blockedBy));
}

// What is left unknown of an operation. The outstanding effect tells which one,
// because Go announces several operations with one phase; the phase tells only
// when no effect does.
function unfinished(
  any: (...kinds: Kind[]) => boolean,
  phase: UpdateView["phase"],
  initialized: boolean,
): Readonly<{ code: string; recoveryRequired: boolean }> | null {
  const unknown = (code: string) => ({ code, recoveryRequired: true });
  const handoffUnknown = unknown("UPDATE_HANDOFF_UNKNOWN");
  const stagingUnknown = unknown("UPDATE_STAGING_OUTCOME_UNKNOWN");
  const recovery = unknown("UPDATE_RECOVERY_UNAVAILABLE");
  const check = { code: "UPDATE_CHECK_FAILED", recoveryRequired: false };
  if (any("restart", "applyOnQuit", "restore")) return handoffUnknown;
  // An import keeps its name through the retention that follows it.
  if (any("prepareLocal")) return unknown("UPDATE_LOCAL_IMPORT_UNKNOWN");
  if (any("download", "retain")) return stagingUnknown;
  if (any("skip")) return unknown("UPDATE_SKIP_OUTCOME_UNKNOWN");
  if (any("defer")) return unknown("UPDATE_LATER_OUTCOME_UNKNOWN");
  if (any("recover")) return recovery;
  if (any("discover")) return check;
  if (phase === "applying") return handoffUnknown;
  if (phase === "downloading") return stagingUnknown;
  if (!initialized) return recovery;
  return phase === "checking" ? check : null;
}

// Effects during which Go's owner is busy.
function works(kind: Kind): boolean {
  return [
    "recover",
    "discover",
    "download",
    "prepareLocal",
    "retain",
    "skip",
    "defer",
    "restart",
    "restore",
  ].includes(kind);
}

/** Go neither checks, transfers nor writes a choice. */
function quiet(state: ReleaseUpdateState): boolean {
  const writing = [
    state.view.automaticUpdatePreference?.code,
    state.view.installOnQuitPreference?.code,
    state.heldAutomaticUpdatePreference?.code,
    state.heldInstallOnQuitPreference?.code,
  ].some((code) => code?.endsWith("_WRITING"));
  return (
    !writing &&
    state.view.phase !== "checking" &&
    state.view.phase !== "downloading"
  );
}
