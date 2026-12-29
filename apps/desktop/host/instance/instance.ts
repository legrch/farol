import type { Dialog } from "electron";
import {
  acknowledgementFailureCode,
  decideSecondInstance,
  sameLaunchIdentity,
  secondInstanceRefusalMessage,
  type foreignAcknowledgementCount,
  type InstanceAcknowledgement,
  type InstanceRequest,
  type LaunchIdentity,
  type waitForInstanceAcknowledgement,
  type writeInstanceAcknowledgement,
} from "./peer";
import { containWindowOpenFailure } from "../../window/policy";
import { startupNoticeAllowed } from "../reason";
import { primaryStartupReady, type PrimaryStartup } from "./single";
import type { DesktopAdmission } from "../admission";

// The single-instance host: what the primary does when a second launch reaches
// it, what a second launch does while it waits to be acknowledged, and what
// counts as a primary that is ready to be reopened. Main keeps every owner and
// the one import-time lock request; each `let` there is a late getter here, so a
// Quit, an update Apply or a recovery window that appears while a launch waits
// is seen at the next read. The pure decision, the readiness predicate and the
// refusal text are imported, not lent, so no caller can swap them. Nothing here
// retries: a launch is acknowledged once with its classified status, and a
// failed acknowledgement is reported, never repeated.

/** Written on stderr, one line per launch, for the launcher that started it. */
export const secondInstanceResultPrefix = "FAROL_SECOND_INSTANCE_RESULT:";
/** Written on stderr when the acknowledgement could not be published or found. */
export const secondInstanceAcknowledgementPrefix =
  "FAROL_SECOND_INSTANCE_ACK_FAILED:";
// A second launch waits ten seconds for its answer: a startup still running at
// half of that says so, instead of leaving it to report silence.
const STARTING_AFTER_MS = 5_000;

/** True once `work` settles; false when `milliseconds` pass first. */
function settlesWithin(
  work: Promise<unknown>,
  milliseconds: number,
): Promise<boolean> {
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => resolve(false), milliseconds);
    work.then(
      () => {
        clearTimeout(timer);
        resolve(true);
      },
      (error: unknown) => {
        clearTimeout(timer);
        reject(error);
      },
    );
  });
}

export type InstanceApp = Readonly<{
  getPath: (name: "userData") => string;
  on: (
    event: "second-instance",
    listener: (
      event: unknown,
      commandLine: string[],
      workingDirectory: string,
      additionalData: unknown,
    ) => void,
  ) => unknown;
  requestSingleInstanceLock: () => boolean;
  releaseSingleInstanceLock: () => void;
  quit: () => void;
  exit: (code: number) => void;
}>;

export type InstancePorts = Readonly<{
  app: InstanceApp;
  stderr: Readonly<{ write: (text: string) => unknown }>;
  desktopAdmission: Pick<
    DesktopAdmission,
    "quitInProgress" | "installedUpdateAdmission"
  >;
  launchIdentity: LaunchIdentity;
  instanceRequest: InstanceRequest;
  primaryStartup: Pick<PrimaryStartup, "whenReady">;
  runtimeStopping: () => boolean;
  runtimeState: () => "starting" | "ready";
  window: () => Readonly<{ isDestroyed: () => boolean }> | null;
  /** True once startup opened the window, also after the owner closed it. */
  openedAtStartup: () => boolean;
  taskViewKinds: Pick<Map<string, "runtime" | "chatgpt">, "values">;
  expectedTasks: Readonly<{ length: number }>;
  ensureWindow: () => Promise<void>;
  recoverWindowOpenFailure: (error: unknown) => void;
  writeInstanceAcknowledgement: typeof writeInstanceAcknowledgement;
  waitForInstanceAcknowledgement: typeof waitForInstanceAcknowledgement;
  foreignAcknowledgementCount: typeof foreignAcknowledgementCount;
  dialog: Pick<Dialog, "showErrorBox">;
  env: NodeJS.ProcessEnv;
  argv: readonly string[];
  /** True while an update, maintenance or a starting Farol holds the lease. */
  promotionLeaseHeld: (userData: string) => boolean;
}>;

export function createInstance(ports: InstancePorts) {
  const {
    app,
    stderr,
    desktopAdmission,
    launchIdentity,
    instanceRequest,
    primaryStartup,
    runtimeStopping,
    runtimeState,
    window,
    openedAtStartup,
    taskViewKinds,
    expectedTasks,
    ensureWindow,
    recoverWindowOpenFailure,
    writeInstanceAcknowledgement,
    waitForInstanceAcknowledgement,
    foreignAcknowledgementCount,
    dialog,
    env,
    argv,
    promotionLeaseHeld,
  } = ports;

  function ready(windowReady: boolean): boolean {
    return primaryStartupReady({
      stopping:
        desktopAdmission.quitInProgress ||
        runtimeStopping() ||
        desktopAdmission.installedUpdateAdmission,
      runtimeState: runtimeState(),
      windowReady,
      taskViewCount: [...taskViewKinds.values()].filter(
        (kind) => kind === "runtime",
      ).length,
      expectedTaskViewCount: expectedTasks.length,
    });
  }

  function hasWindow(): boolean {
    const current = window();
    return current !== null && !current.isDestroyed();
  }

  function isPrimaryReady(): boolean {
    return ready(hasWindow());
  }

  // Startup owes an opened window, not one that still stands: the owner may
  // close it while the last steps run, and that is not a failed start.
  function isStartupComplete(): boolean {
    return ready(openedAtStartup() || hasWindow());
  }

  // Quit or an update owns admission.
  function leaving(): boolean {
    return (
      desktopAdmission.quitInProgress ||
      runtimeStopping() ||
      desktopAdmission.installedUpdateAdmission
    );
  }

  async function acknowledge(
    candidate: unknown,
    status: InstanceAcknowledgement["status"],
  ): Promise<void> {
    try {
      await writeInstanceAcknowledgement(
        app.getPath("userData"),
        candidate,
        status,
        launchIdentity,
      );
    } catch (error) {
      // The secondary process fails closed if this bounded acknowledgement is
      // unavailable. Never reopen a mismatched build merely to make it exit 0.
      // Say that it happened, though: without this line the secondary waits its
      // whole deadline and reports "unverified" for a reason nothing on the
      // primary's side ever recorded. The token is content-free by contract.
      stderr.write(
        `${secondInstanceAcknowledgementPrefix}${acknowledgementFailureCode(error)}\n`,
      );
    }
  }

  async function handleSecondInstance(candidate: unknown): Promise<void> {
    const decision = decideSecondInstance(launchIdentity, candidate);
    if (!decision) return;
    // Acknowledge that it cannot take this launch, of this build or another,
    // instead of reopening a window that is about to close, or asking the owner
    // to quit a Farol that is already leaving.
    let status = leaving() ? "reopen-failed" : decision.status;
    let answered = false;
    if (status === "reopened") {
      try {
        const ready = primaryStartup.whenReady();
        if (!(await settlesWithin(ready, STARTING_AFTER_MS))) {
          // That launch leaves; the window still opens here when it can.
          await acknowledge(candidate, "starting");
          answered = true;
          await ready;
        }
        // Quit/update may have begun while this launch waited for startup: check
        // again before opening a window that is about to close.
        if (leaving()) {
          status = "reopen-failed";
        } else {
          const outcome = await containWindowOpenFailure(
            ensureWindow,
            recoverWindowOpenFailure,
          );
          if (outcome === "failed" || !isPrimaryReady()) {
            status = "reopen-failed";
          }
        }
      } catch {
        status = "reopen-failed";
      }
    }
    if (!answered) await acknowledge(candidate, status);
  }

  // Registered by the primary, from inside its startup, at the one place main
  // always registered it.
  function listenForSecondInstance(): void {
    app.on(
      "second-instance",
      (_event, _commandLine, _workingDirectory, candidate) => {
        void handleSecondInstance(candidate);
      },
    );
  }

  // A launcher that only reopens an existing Dev lost the race for the lock:
  // give the lock back and say so, instead of starting writable primary startup.
  function refuseDevReopen(): void {
    app.releaseSingleInstanceLock();
    stderr.write(`${secondInstanceResultPrefix}reopen-failed\n`);
    app.exit(1);
  }

  // A launch opened by hand that leaves without a window says why. Never in
  // Dev: `task dev` may run unattended without saying so, and a modal box would
  // hang it.
  function watched(): boolean {
    return (
      !instanceRequest.backgroundOnly &&
      launchIdentity.environment !== "dev" &&
      startupNoticeAllowed(env, argv)
    );
  }

  function tell(title: string, message: string): void {
    if (!watched()) return;
    try {
      dialog.showErrorBox(title, message);
    } catch {
      // The result line is already written; the quit below still happens.
    }
  }

  // No box about a running Farol that has gone meanwhile, which the lock being
  // granted shows, or that is being updated.
  function tellAboutRunning(message: string): void {
    if (!watched()) return;
    try {
      if (app.requestSingleInstanceLock()) {
        app.releaseSingleInstanceLock();
        return;
      }
      if (promotionLeaseHeld(app.getPath("userData"))) return;
    } catch {
      return;
    }
    tell("Farol is already running", message);
  }

  // A primary still being admitted, for minutes after an update, answers no one.
  function unanswered(): void {
    tellAboutRunning(
      "The running Farol has not answered. It may still be starting, or checking an update it just installed. Its window opens by itself; if none appears in a few minutes, quit that Farol and open it again.",
    );
  }

  // A launch that did not get the lock waits for the primary's acknowledgement
  // and exits with what it learned.
  function settleSecondInstance(): void {
    void waitForInstanceAcknowledgement(
      app.getPath("userData"),
      instanceRequest,
    )
      .then(async (acknowledgement) => {
        if (
          acknowledgement?.status === "starting" &&
          sameLaunchIdentity(launchIdentity, acknowledgement)
        ) {
          stderr.write(
            "Farol is still starting and opens its window when it has.\n",
          );
          stderr.write(`${secondInstanceResultPrefix}unverified\n`);
          app.quit();
          return;
        }
        const accepted =
          acknowledgement?.status === "reopened" &&
          sameLaunchIdentity(launchIdentity, acknowledgement);
        if (!accepted) {
          const outcome =
            acknowledgement?.status === "identity-mismatch" ||
            acknowledgement?.status === "reopen-failed"
              ? acknowledgement.status
              : "unverified";
          stderr.write(
            `${secondInstanceRefusalMessage(instanceRequest, acknowledgement)}\n`,
          );
          stderr.write(`${secondInstanceResultPrefix}${outcome}\n`);
          if (acknowledgement === null) {
            // Nothing arrived within the deadline. Say whether the primary
            // published nothing at all, or published for a launch that is not
            // this one — the second is a disagreement no wait can resolve.
            const foreign = await foreignAcknowledgementCount(
              app.getPath("userData"),
              instanceRequest,
            ).catch(() => -1);
            stderr.write(
              `${secondInstanceAcknowledgementPrefix}${foreign === 0 ? "absent" : `foreign:${foreign}`}\n`,
            );
            unanswered();
          } else if (acknowledgement.status !== "reopen-failed") {
            // Another build, whether it refused or reopened. A running Farol
            // that answers "reopen-failed" is quitting, updating or failing to
            // open its window: a box would only stay in the way.
            tell(
              "A different version of Farol is running",
              "Quit the running Farol first, then open this one again.",
            );
          }
          app.quit();
          return;
        }
        // Match Electron's graceful secondary-instance shutdown. A hard exit of
        // the second macOS application process can hide the primary window that
        // was just reopened.
        stderr.write(`${secondInstanceResultPrefix}reopened\n`);
        app.quit();
      })
      .catch((error: unknown) => {
        stderr.write(`${secondInstanceResultPrefix}unverified\n`);
        // Not a timeout: the running one may well have answered.
        stderr.write(
          `${secondInstanceAcknowledgementPrefix}${acknowledgementFailureCode(error)}\n`,
        );
        tellAboutRunning(
          "Farol could not read the running Farol's answer, so this launch closed. If no Farol window appears, quit that Farol and open it again.\n\nCode: INSTANCE_ANSWER_UNREADABLE",
        );
        app.quit();
      });
  }

  return {
    isPrimaryReady,
    isStartupComplete,
    handleSecondInstance,
    listenForSecondInstance,
    refuseDevReopen,
    settleSecondInstance,
  };
}
