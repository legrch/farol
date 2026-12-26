import type { BuildIdentity } from "../../../src/pkg/build-info/identity";
import type { ChatGptRoute } from "../../../src/apps/desktop/chatgpt/route";
import type { ProductConfigurationService } from "../configuration/product";
import type { ConnectionBridge } from "../bridge/connection";
import type { TaskMutationGate } from "../task/gate";
import type { DesktopAuthority } from "../host/authority";
import { BridgeError } from "../bridge/errors";
import { RESTART_REQUIRED } from "../bridge/update";
import { handedOffBlocker, type DesktopAdmission } from "../host/admission";
import type { OperationsRecorder } from "../renderer/operations-contract";
import { createQuitUpdatePreparation } from "../quit/preparation";
import { drainInstalledComputer } from "../../../src/apps/desktop/installed-computer-drain";
import type {
  InstalledUpdateRuntimeOptions,
  InstalledUpdateResourcesOrigin,
  UpdateCore,
} from "./runtime";
import {
  InstalledUpdateCommandSchema,
  isRetiredInstalledUpdateCommand,
  type InstalledUpdateView,
  type NormalQuitApplyContext,
  type NormalQuitUpdateRequest,
  type NormalQuitUpdateReceipt,
  type InstalledUpdateCommand,
  type AutomaticUpdatePreferenceResult,
  type InstallOnQuitPreferenceResult,
} from "../../../src/modules/release/contract/installed";
import {
  acquirePromotionLease,
  verifyPromotionLease,
  releasePromotionLease,
  type PromotionLeaseHandle,
} from "./lease";
import { withStartupPromotionLease } from "./promotion";

export type InstalledUpdateOwner = Readonly<{
  snapshot(): InstalledUpdateView;
  initialize(): Promise<void>;
  scheduledCheck(): Promise<void>;
  close(): Promise<void>;
  ownerHandoffSafe(): boolean;
  manualCheck(): Promise<void>;
  download(): Promise<void>;
  skip(): Promise<void>;
  later(): Promise<void>;
  acknowledgeNotice(key: string): Promise<void>;
  setAutomaticUpdatePreference(
    enabled: boolean,
    scope: Extract<
      InstalledUpdateCommand,
      { kind: "set-automatic-update-preference" }
    >["scope"],
  ): Promise<AutomaticUpdatePreferenceResult>;
  setInstallOnQuitPreference(
    enabled: boolean,
  ): Promise<InstallOnQuitPreferenceResult>;
  restartConfirmed(version: string): Promise<void>;
  restart(): Promise<void>;
  applyOnNormalQuit(
    request: NormalQuitUpdateRequest,
  ): Promise<NormalQuitUpdateReceipt>;
  /** The next lifetime over a new core; null where this one left work open. */
  successor?(core: UpdateCore): InstalledUpdateOwner | null;
}>;

type UpdateRoute = Pick<
  ChatGptRoute,
  "acquireUpdateIdle" | "acquireUpdateClose"
>;
export type InstalledUpdateHostPorts = Readonly<{
  buildEnvironment: string;
  sidecarOnly: boolean;
  directory: string;
  build: BuildIdentity;
  goCoreArtifact: unknown;
  // The Go core that decides; null where none started.
  desktopGoCore(): Readonly<{ updates: UpdateCore }> | null;
  physicalFiles: NonNullable<InstalledUpdateRuntimeOptions["physicalFiles"]>;
  createRuntime(
    options: InstalledUpdateRuntimeOptions,
  ): Promise<InstalledUpdateOwner | null>;
  idleCheckMs: number;
  createHelperLifetime(): NonNullable<
    InstalledUpdateRuntimeOptions["helperLifetime"]
  >;
  operations(): OperationsRecorder;
  userData(): string;
  /** The Codex configuration file the running build uses. */
  codexConfig(): string;
  quit(): void;
  publish(view: InstalledUpdateView): void;
  /** Optional: a background cue for a newly available or ready update. */
  attention?(view: InstalledUpdateView): void;
  configurationChanged(): void;
  admission: Pick<
    DesktopAdmission,
    "quitInProgress" | "updateBlocker" | "settled" | "enterUpdate" | "told"
  >;
  configuration(): Pick<ProductConfigurationService, "snapshot"> | null;
  authority: Pick<DesktopAuthority, "hold">;
  taskMutations(): Pick<TaskMutationGate, "tryEnter">;
  /** Go's owner of the connector; null where no core runs. */
  connection(): Pick<ConnectionBridge, "stop" | "resume"> | null;
  /** No Stop of the owner is without a done answer. */
  stopsAnswered(): boolean;
  routes(): Iterable<UpdateRoute>;
  // Every task change sent so far has ended and none is in doubt.
  saved(): Promise<boolean>;
  launchRoot(): string;
  // Runs work with the core holding the Computer execution fence alone.
  drained<T>(work: () => Promise<T>): Promise<T>;
  stage(stage: string): void;
  applyLayout(): void;
}>;

// One installed-update owner per desktop. Construction reads no late host state;
// every callback below observes its original call-time owners through ports.
export function createInstalledUpdateHost(host: InstalledUpdateHostPorts) {
  let installedUpdater: InstalledUpdateOwner | null = null;
  let installedResourcesOrigin: InstalledUpdateResourcesOrigin | undefined;

  // Every delayed bundled execution keeps the independently authenticated image.
  function desktopExecutionResources() {
    return {
      directory:
        installedResourcesOrigin?.execution.directory ?? host.directory,
      executable:
        installedResourcesOrigin?.execution.executable ?? process.execPath,
      recheck: installedResourcesOrigin?.recheck ?? (async () => undefined),
    };
  }

  const quitUpdatePreparation = createQuitUpdatePreparation(
    () => installedUpdater,
  );
  let installedUpdaterInitialization: Promise<void> | null = null;
  // One lifetime after another, each over the core that replaced a lost one.
  let succession: Promise<void> = Promise.resolve();
  let installedUpdateTimer: NodeJS.Timeout | null = null;
  let explicitCheck: Promise<void> | null = null;
  let installedUpdateView: InstalledUpdateView = {
    phase: "unavailable",
    code: "UPDATE_NOT_INSTALLED",
  };

  function publishInstalledUpdate(view: InstalledUpdateView): void {
    installedUpdateView = view;
    host.publish(view);
    host.attention?.(view);
  }
  async function installedUpdateCommand(
    value: unknown,
  ): Promise<InstalledUpdateView> {
    if (isRetiredInstalledUpdateCommand(value))
      return { phase: "unavailable", code: "UPDATE_FORWARD_ONLY" };
    const command = InstalledUpdateCommandSchema.safeParse(value);
    const updater = installedUpdater;
    if (!command.success || !updater || host.admission.quitInProgress)
      return installedUpdateView;
    try {
      return await commanded(updater, command.data);
    } catch (error) {
      if (error instanceof BridgeError && error.code === RESTART_REQUIRED)
        return restartRequired(updater);
      throw error;
    }
  }
  // The reply to a command that a lost core cannot take. The published view may
  // hold an outcome still unknown, and it stays; so do the choices here.
  function restartRequired(updater: InstalledUpdateOwner): InstalledUpdateView {
    const { automaticUpdatePreference, installOnQuitPreference } =
      updater.snapshot();
    return {
      phase: "unavailable",
      code: RESTART_REQUIRED,
      ...(automaticUpdatePreference ? { automaticUpdatePreference } : {}),
      ...(installOnQuitPreference ? { installOnQuitPreference } : {}),
    };
  }
  async function commanded(
    updater: InstalledUpdateOwner,
    command: InstalledUpdateCommand,
  ): Promise<InstalledUpdateView> {
    const chosen = (
      result: AutomaticUpdatePreferenceResult | InstallOnQuitPreferenceResult,
    ) =>
      result.status === "refused" && result.code === RESTART_REQUIRED
        ? restartRequired(updater)
        : updater.snapshot();
    if (command.kind === "check") await updater.manualCheck();
    else if (command.kind === "download") await updater.download();
    else if (command.kind === "skip") await updater.skip();
    else if (command.kind === "later") await updater.later();
    else if (command.kind === "notice-seen") {
      await updater.acknowledgeNotice(command.noticeKey);
      // Go publishes the mark beside its reply to the command, so the last
      // published view may not carry it yet.
      return updater.snapshot();
    } else if (command.kind === "set-automatic-update-preference")
      return chosen(
        await updater.setAutomaticUpdatePreference(
          command.enabled,
          command.scope,
        ),
      );
    else if (command.kind === "set-install-on-quit-preference")
      return chosen(await updater.setInstallOnQuitPreference(command.enabled));
    else if (command.kind === "restart-confirmed")
      await updater.restartConfirmed(command.version);
    else if (command.kind === "restart") await updater.restart();
    return installedUpdateView;
  }
  async function initializeInstalledUpdater(): Promise<void> {
    // Owner Preview is an on-demand artifact, never an installed update owner.
    // Refuse before constructing a runtime or inspecting installed resources.
    if (host.buildEnvironment !== "preview") return;
    try {
      // The core of this moment decides until it is lost.
      const core = host.desktopGoCore();
      installedUpdater = await host.createRuntime({
        ...(core ? { updateCore: core.updates } : {}),
        ...(host.sidecarOnly
          ? { relaunchPresentation: "sidecar-only" as const }
          : {}),
        helperLifetime: host.createHelperLifetime(),
        operations: host.operations(),
        directory: host.directory,
        userData: host.userData(),
        codexConfig: host.codexConfig(),
        build: host.build,
        ...(host.goCoreArtifact === null
          ? {}
          : { goCoreArtifact: host.goCoreArtifact }),
        physicalFiles: host.physicalFiles,
        ...(installedResourcesOrigin
          ? { resourcesOrigin: installedResourcesOrigin }
          : {}),
        copyApp: (source, destination) =>
          host.physicalFiles.cp(source, destination, {
            recursive: true,
            force: false,
            errorOnExist: true,
            verbatimSymlinks: true,
            preserveTimestamps: true,
          }),
        removeDirectory: (directory, force) =>
          host.physicalFiles.rm(directory, { recursive: true, force }),
        publish: publishInstalledUpdate,
        quit: () => host.quit(),
        canStartNormalQuitEffect: () =>
          host.admission.quitInProgress &&
          quitUpdatePreparation.effectAllowed(),
        acquireAdmission: async (
          desktopWorkSettled,
          quit?: NormalQuitApplyContext,
          confirmation?: Parameters<
            InstalledUpdateRuntimeOptions["acquireAdmission"]
          >[2],
          restoring?: true,
        ) => {
          // Only the host's original preparation may borrow the Quit admission.
          // New IPC work remains fenced by quitInProgress throughout preparation.
          const admissionCurrent = () =>
            quit === undefined
              ? !host.admission.quitInProgress
              : host.admission.quitInProgress &&
                quitUpdatePreparation.admissionAllowed(quit);
          const settings = () => {
            const snapshot = host.configuration()?.snapshot();
            return snapshot?.status === "ready" ? snapshot.settings : null;
          };
          const blocked = () =>
            host.admission.updateBlocker(admissionCurrent()) ??
            (settings() ? null : "UPDATE_STATE_UNREADABLE");
          const before = blocked();
          if (before) return { ok: false, code: before };
          const close = () => {
            const taskClaim = host.taskMutations().tryEnter();
            if (!taskClaim) return null;
            const updateAdmission = host.admission.enterUpdate();
            if (!updateAdmission) {
              taskClaim.release();
              return null;
            }
            // Hide embedded input before any asynchronous probe; IPC and
            // configuration admission stay reserved through the final helper
            // handoff.
            host.applyLayout();
            return { taskClaim, updateAdmission };
          };
          const reopen = (from: ReturnType<typeof close>) => {
            if (!from) return;
            from.taskClaim.release();
            from.updateAdmission.release();
            host.applyLayout();
          };
          const told = () => host.admission.told().catch(() => false);
          // Go is asked before the desktop closes, so that an update that has to
          // wait disturbs no work. It refuses over a task, an edit, a command or a
          // settings request under way, and admits none from its answer on. A
          // question that is lost proves nothing, so the update waits.
          //
          // It does not refuse a closed desktop over a command: Quit ends it, and
          // so does the way back to the earlier version, which closes first.
          const early = restoring ? close() : null;
          if (restoring && !early)
            return { ok: false, code: "UPDATE_WORK_PENDING" };
          const transition = await host.admission
            .settled()
            .then(told)
            .then((heard) => (heard ? host.authority.hold("update") : null))
            .catch(() => null);
          if (!transition?.held) {
            reopen(early);
            return { ok: false, code: "UPDATE_WORK_PENDING" };
          }
          const refuse = async (
            code: string,
            from: ReturnType<typeof close> = early,
          ) => {
            await transition.release().catch(() => undefined);
            reopen(from);
            return { ok: false as const, code };
          };
          // What only the desktop knows may have changed while Go was asked, unless
          // it was closed meanwhile. From here to the closing nothing is awaited.
          const meanwhile = early
            ? admissionCurrent()
              ? null
              : "UPDATE_WORK_PENDING"
            : blocked();
          if (meanwhile) return refuse(meanwhile);
          const approved = settings();
          if (!approved) return refuse("UPDATE_STATE_UNREADABLE");
          const closed = early ?? close();
          if (!closed) return refuse("UPDATE_WORK_PENDING");
          const { taskClaim, updateAdmission } = closed;
          // A lost answer is no reason for this desktop to stay closed.
          if (!early && !(await told()))
            return refuse("UPDATE_WORK_PENDING", closed);
          const handedOff = handedOffBlocker(transition.handedOff);
          const browserAdmissions: Array<
            Extract<
              Awaited<ReturnType<ChatGptRoute["acquireUpdateIdle"]>>,
              { ok: true }
            >
          > = [];
          const recheck = async () => {
            if (!admissionCurrent())
              return { ok: false as const, code: "UPDATE_WORK_PENDING" };
            for (const browser of browserAdmissions) {
              const result = await browser.recheck();
              if (!result.ok) return result;
              if (!admissionCurrent())
                return { ok: false as const, code: "UPDATE_WORK_PENDING" };
            }
            return { ok: true as const };
          };
          let lease: Awaited<ReturnType<typeof acquirePromotionLease>> = null;
          let browserReleaseUnconfirmed = false;
          // Go's name for the drain of this update, once it stopped the
          // connector and recorded that the connection is owed back.
          let drain: string | undefined;
          // The connector may have handed a task off between the hold and its
          // stop, so Go says it again with the stop.
          const since: { by: ReturnType<typeof handedOffBlocker> } = {
            by: null,
          };
          // An update that is called off gives the connection back, once, after
          // everything it held is released: Go starts nothing under the hold.
          // Go refuses while it still takes the desktop as closed, and keeps the
          // drain: it is told again and asked once more.
          const callOff = async (told: boolean): Promise<void> => {
            if (drain === undefined) return;
            // The owner wants no connector, whatever became of his Stop.
            if (!host.stopsAnswered()) {
              host.stage("update-abort-connector-resume-refused");
              return;
            }
            if (!told) await host.admission.told();
            const asked = drain;
            const ask = async () =>
              host.admission.quitInProgress
                ? null
                : host
                    .connection()
                    ?.resume({ kind: "calledoff", drain: asked });
            let reply = await ask();
            if (
              reply?.status === "refused" &&
              reply.code === "AUTHORITY_CHANGE_IN_PROGRESS"
            ) {
              await host.admission.told();
              reply = await ask();
            }
            // Quit keeps the saved connection for the next launch.
            if (reply === null) return;
            const outcome = reply?.answer?.outcome;
            // The connector did not run before the update: nothing is owed.
            if (outcome === "skipped") return;
            host.stage(
              outcome === "started"
                ? "update-abort-connector-resumed"
                : reply === undefined || reply.status === "unknown"
                  ? "update-abort-connector-resume-failed"
                  : "update-abort-connector-resume-refused",
            );
            if (!host.admission.quitInProgress) host.configurationChanged();
          };
          let releasing: Promise<void> | null = null;
          const release = () =>
            (releasing ??= (async () => {
              for (const browser of browserAdmissions) await browser.release();
              if (browserReleaseUnconfirmed)
                throw new Error("UPDATE_BROWSER_RELEASE_UNCONFIRMED");
              if (lease) await releasePromotionLease(lease);
              taskClaim.release();
              await transition.release();
              updateAdmission.release();
              const told = await host.admission.told();
              host.applyLayout();
              await callOff(told);
            })());
          const abort = async (code: string) => {
            try {
              await release();
              return { ok: false as const, code };
            } catch {
              return {
                ok: false as const,
                code: "UPDATE_BROWSER_RELEASE_UNCONFIRMED",
              };
            }
          };
          if (handedOff) return abort(handedOff);
          try {
            const routes = new Set(host.routes());
            for (const route of routes) {
              if (!admissionCurrent()) return abort("UPDATE_WORK_PENDING");
              const browser = confirmation
                ? await route.acquireUpdateClose()
                : await route.acquireUpdateIdle(
                    quit
                      ? {
                          deadlineAt: quit.deadlineAt,
                          canStartEffect: admissionCurrent,
                        }
                      : undefined,
                  );
              if (!browser.ok) {
                browserReleaseUnconfirmed =
                  browser.code === "UPDATE_BROWSER_RELEASE_UNCONFIRMED";
                return abort(browser.code);
              }
              browserAdmissions.push(browser);
              if (!admissionCurrent()) return abort("UPDATE_WORK_PENDING");
            }
            if (!admissionCurrent()) return abort("UPDATE_WORK_PENDING");
            lease = await acquirePromotionLease(
              host.userData(),
              host.build.buildId,
              "promotion",
            );
            if (!lease || !(await verifyPromotionLease(lease))) {
              return abort("UPDATE_WORK_PENDING");
            }
            // Under the lease the task owner admits nothing new; what it was
            // already saving has to end before the image is replaced. This
            // takes no drain: an update that is aborted leaves tasks usable.
            if (!(await host.saved())) return abort("UPDATE_WORK_PENDING");
            if (!admissionCurrent()) return abort("UPDATE_WORK_PENDING");
            const drained = await drainInstalledComputer({
              root: host.launchRoot(),
              drained: (work) => host.drained(work),
              settings: approved,
              desktopWorkSettled,
              stillCurrent: () => {
                return (
                  admissionCurrent() &&
                  settings()?.revision === approved.revision
                );
              },
              stopOwnedClients: async () => {
                if (!admissionCurrent())
                  throw new Error("UPDATE_QUIT_DEADLINE_EXPIRED");
                // Go stops the connector and saves that the update took it:
                // route, grants, selected app and credentials stay.
                const stopped = await host
                  .connection()
                  ?.stop("update", quit?.deadlineAt);
                drain = stopped?.answer?.drain;
                since.by = handedOffBlocker(stopped?.answer?.handedOff);
                if (stopped?.status !== "done" || drain === undefined)
                  throw new Error("UPDATE_CONNECTOR_DRAIN_UNCONFIRMED");
                if (!admissionCurrent())
                  throw new Error("UPDATE_QUIT_DEADLINE_EXPIRED");
              },
            });
            if (!drained.ok) {
              return abort(drained.code);
            }
            if (since.by) return abort(since.by);
            if (!admissionCurrent()) return abort("UPDATE_WORK_PENDING");
            return { ok: true, release, recheck };
          } catch {
            return abort("UPDATE_STATE_UNREADABLE");
          }
        },
      });
      if (!installedUpdater) return;
      if (host.admission.quitInProgress) {
        await installedUpdater.close();
        return;
      }
      publishInstalledUpdate(installedUpdater.snapshot());
      await installedUpdater.initialize();
      if (host.admission.quitInProgress) {
        await installedUpdater.close();
        return;
      }
      void installedUpdater.scheduledCheck();
      installedUpdateTimer = setInterval(() => {
        void installedUpdater?.scheduledCheck();
      }, host.idleCheckMs);
      installedUpdateTimer.unref();
    } catch {
      initializationFailed();
    }
  }
  function initializationFailed(): void {
    publishInstalledUpdate({
      phase: "failed",
      code: "UPDATE_INITIALIZATION_FAILED",
      recoveryRequired: true,
    });
  }
  // The timer of the first lifetime goes on and asks the next one.
  async function succeedInstalledUpdater(): Promise<void> {
    const core = host.desktopGoCore();
    if (!core || host.admission.quitInProgress) return;
    const next = installedUpdater?.successor?.(core.updates);
    if (!next) return;
    installedUpdater = next;
    try {
      publishInstalledUpdate(next.snapshot());
      await next.initialize();
      if (host.admission.quitInProgress) await next.close();
    } catch {
      initializationFailed();
    }
  }

  return {
    get updater() {
      return installedUpdater;
    },
    get view() {
      return installedUpdateView;
    },
    get resourcesOrigin() {
      return installedResourcesOrigin;
    },
    set resourcesOrigin(value: InstalledUpdateResourcesOrigin | undefined) {
      installedResourcesOrigin = value;
    },
    quitPreparation: quitUpdatePreparation,
    resources: desktopExecutionResources,
    command: installedUpdateCommand,
    /** An explicit "Check for Updates…" must discover, not only show the cache. */
    requestCheck(): Promise<void> {
      if (explicitCheck) return explicitCheck;
      if (
        !installedUpdater ||
        host.admission.quitInProgress ||
        (installedUpdateView.phase !== "idle" &&
          installedUpdateView.phase !== "failed")
      )
        return Promise.resolve();
      explicitCheck = installedUpdater
        .manualCheck()
        .catch(() => {})
        .finally(() => {
          explicitCheck = null;
        });
      return explicitCheck;
    },
    initialize(): Promise<void> {
      return (installedUpdaterInitialization ??= initializeInstalledUpdater());
    },
    /** Another engine took the place of the lost one and works. */
    engineReplaced(): Promise<void> {
      // Without a first lifetime there is none to follow: it asks the new core.
      if (!installedUpdaterInitialization) return succession;
      return (succession = Promise.all([
        succession,
        installedUpdaterInitialization,
      ]).then(succeedInstalledUpdater));
    },
    stopTimer(): void {
      if (installedUpdateTimer) clearInterval(installedUpdateTimer);
    },
    async close(): Promise<void> {
      await installedUpdater?.close();
      // Creation can still be reading private state when Quit starts. The
      // initializer closes that late lifetime before this join completes.
      await installedUpdaterInitialization;
      await succession;
      await installedUpdater?.close();
    },
  };
}

export async function withInstalledStartupFence<Update, T>(
  args: readonly string[],
  userData: string,
  generation: string,
  observe: () => Promise<Update>,
  start: (
    update: Update,
    verify: () => Promise<boolean>,
    lease: PromotionLeaseHandle,
    // False for a relaunch: it is observed before the lease is held.
    observedInLease: boolean,
  ) => Promise<T>,
  promotion: typeof withStartupPromotionLease = withStartupPromotionLease,
): Promise<T> {
  // Match the updater's hint detection, including malformed hints: its parser
  // must reject those before a lease can block an explicit helper relaunch.
  const hint = "--farol-installed-update-relaunch";
  const explicit = args.some(
    (arg) => arg === hint || arg.startsWith(hint + "="),
  );
  const relaunch = explicit ? await observe() : undefined;
  return promotion(userData, generation, async (verify, lease) =>
    start(explicit ? relaunch! : await observe(), verify, lease, !explicit),
  );
}
