import type { Dialog } from "electron";
import type { DesktopEnvironment } from "../settings";
import {
  desktopStartupFailureCode,
  startupNoticeAllowed,
  terminateDesktopStartup,
} from "../reason";
import {
  devReopenPrimaryRefused,
  type PrimaryStartup,
  type StartupStage,
} from "../instance/single";
import {
  secondInstanceResultPrefix,
  type createInstance,
} from "../instance/instance";

// What happens once the single-instance lock is known: record which lock this
// launch got, then refuse a Dev reopen that won it, wait as a second launch, or
// run the primary's startup and settle its result. Main keeps the lock request
// at import time and passes its answer here, so the request still happens
// when boot/run.ts loads, never from this function. The pure refusal predicate, the
// failure report and the notice gate are imported, not lent. Nothing here
// retries: a failed primary startup aborts the Go core once, reports once and
// exits with code 1, and a failed core cleanup replaces the original error with
// its own classified one. The primary's readiness is checked after startup,
// never assumed from it. Once Quit has begun its drain owns the Go core and
// the exit, so however startup ends then, nothing more is published or
// reported here; a failure's code only goes to the Quit trace.

type Instance = ReturnType<typeof createInstance>;

export type PrimaryStartupPorts = Readonly<{
  /** The answer of the import-time `requestSingleInstanceLock`. */
  primaryInstanceLock: boolean;
  runtimeEnvironment: DesktopEnvironment;
  process: Pick<NodeJS.Process, "argv" | "env" | "stderr">;
  app: Readonly<{ exit: (code: number) => void; isReady: () => boolean }>;
  dialog: Pick<Dialog, "showErrorBox" | "showMessageBox">;
  startupStage: (stage: StartupStage) => void;
  instance: () => Pick<
    Instance,
    "refuseDevReopen" | "settleSecondInstance" | "isStartupComplete"
  >;
  /** Builds the quit signals and runs main's startup: called only by the primary. */
  initialize: () => Promise<void>;
  primaryStartup: Pick<PrimaryStartup, "begin">;
  /** Throws when the manual-install proof cannot be written. */
  publishInstallProof: () => void;
  closeStartupSplash: () => void;
  /** True once Quit's drain claimed this process. */
  quitting: () => boolean;
  /** Keeps the code of a failure that Quit keeps off the screen and stderr. */
  traceStartupFailure: (code: string) => void;
  desktopGoCore: () => { abortStartup(): Promise<unknown> } | null | undefined;
}>;

export function runPrimaryStartup(ports: PrimaryStartupPorts): void {
  const { primaryInstanceLock, process, app } = ports;
  ports.startupStage(primaryInstanceLock ? "lock-primary" : "lock-secondary");
  if (
    devReopenPrimaryRefused(
      ports.runtimeEnvironment,
      process.argv,
      primaryInstanceLock,
    )
  ) {
    ports.instance().refuseDevReopen();
  } else if (!primaryInstanceLock) {
    ports.instance().settleSecondInstance();
  } else {
    const initialization = ports.initialize();
    const readiness = initialization.then(() => {
      if (!ports.instance().isStartupComplete())
        throw new Error("PRIMARY_STARTUP_INCOMPLETE");
    });
    ports.primaryStartup.begin(readiness);
    void initialization
      .then(() => {
        if (ports.quitting()) {
          ports.closeStartupSplash();
          return;
        }
        if (ports.instance().isStartupComplete()) {
          try {
            ports.publishInstallProof();
          } catch {
            process.stderr.write("INSTALL_STARTUP_PROOF_UNCONFIRMED\n");
          }
        }
        ports.closeStartupSplash();
        ports.startupStage("startup-complete");
        process.stderr.write(
          `${secondInstanceResultPrefix}${ports.instance().isStartupComplete() ? "primary-started" : "reopen-failed"}\n`,
        );
      })
      .catch(async (error: unknown) => {
        if (!ports.quitting()) {
          try {
            await ports.desktopGoCore()?.abortStartup();
          } catch {
            error = new Error("GO_CORE_STARTUP_CLEANUP_UNCONFIRMED");
          }
        }
        // Read before the splash closes: while it is the only window, closing
        // it asks Electron to quit, which must not silence this failure. A
        // Quit that began earlier owns the exit, also one during the abort.
        const quitting = ports.quitting();
        const notice = startupNoticeAllowed(process.env, process.argv);
        // Once ready, the failure is shown without holding the process, so a
        // second launch is still answered. The splash then stays until the
        // exit: closing the only window would begin a Quit under the dialog.
        const stays = !quitting && notice && app.isReady();
        if (!stays) ports.closeStartupSplash();
        if (quitting) {
          ports.traceStartupFailure(desktopStartupFailureCode(error));
          return;
        }
        terminateDesktopStartup(error, ports.runtimeEnvironment, {
          write: (message) => process.stderr.write(message),
          exit: (code) => app.exit(code),
          // A recipient who just opened the app sees nothing else. The error
          // box is the only surface Electron allows before ready, and it is
          // modal, so a non-interactive launch gets neither and exits at once.
          ...(notice
            ? {
                notify: (title: string, message: string) =>
                  app.isReady()
                    ? ports.dialog.showMessageBox({
                        type: "error",
                        message: title,
                        detail: message,
                      })
                    : ports.dialog.showErrorBox(title, message),
              }
            : {}),
        });
      });
  }
}
