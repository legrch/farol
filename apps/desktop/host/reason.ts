import type { Dialog } from "electron";
import type { DesktopAdmission } from "./admission";
import type { DesktopEnvironment } from "./settings";
import type { PrimaryStartup } from "./single";
import { limitEndTime } from "../../../src/ui/update-block-message";
import { StartAbandoned } from "../bridge/abandon";
import { BridgeError } from "../bridge/client";

export const DESKTOP_STARTUP_FAILURE_PREFIX = "FAROL_STARTUP_FAILURE:";
export const DESKTOP_LAUNCH_RESULT_PREFIX = "FAROL_SECOND_INSTANCE_RESULT:";

const SAFE_FAILURE_CODE = /^[A-Z][A-Z0-9_]{2,63}$/u;
const STARTUP_PHASES = [
  "configuration",
  "go-core",
  "go-settings",
  "task-state",
  "context",
  "native-menu",
  "local-runtime",
  "main-window",
] as const;
type StartupPhase = (typeof STARTUP_PHASES)[number];
// Bridge codes are boundary data. Never copy a merely code-shaped provider
// string, native exception, or path into a startup report.
const BRIDGE_FAILURE_CODES = new Set([
  "previous_host_drain_unconfirmed",
  "core_host_build_mismatch",
  "core_host_artifact_mismatch",
  "native_profile_storage_invalid",
  "invalid_core_artifact",
  "core_artifact_changed",
  "invalid_computer_publication",
  "crossed_computer_publication",
  "computer_publication_unavailable",
  "host_settings_store_unavailable",
  "backend_unavailable",
  "backend_cleanup_unconfirmed",
  "core_resources_unqualified",
  "core_resources_deadline_expired",
  "shell_runtime_unqualified",
  "shell_runtime_deadline_expired",
]);
const PROFILE_NEWER_THAN_BUILD_CODE = "FAROL_PROFILE_NEWER_THAN_BUILD";
class StartupBoundaryFailure extends Error {
  constructor(
    readonly phase: StartupPhase,
    code: string,
    readonly outcomeUnknown: boolean,
  ) {
    super(code);
  }
}

/** Observes one existing startup call; never retries or changes its cleanup. */
export async function runDesktopStartupBoundary<T>(
  phase: StartupPhase,
  run: () => T | Promise<T>,
): Promise<T> {
  if (!STARTUP_PHASES.includes(phase))
    throw new Error("DESKTOP_STARTUP_PHASE_INVALID");
  try {
    return await run();
  } catch (error) {
    throw new StartupBoundaryFailure(
      phase,
      desktopStartupFailureCode(error),
      error instanceof BridgeError && error.state === "unknown",
    );
  }
}
const DISPLAY_PRECONDITION_CODES = new Set([
  "SIDECAR_DISPLAY_UNAVAILABLE",
  "VISIBLE_TEST_DISPLAY_CONFLICT",
  "PREVIEW_WINDOW_SIZE_INVALID",
  "BUILT_IN_DISPLAY_UNAVAILABLE",
  "SECONDARY_DISPLAY_UNAVAILABLE",
  "WINDOW_DISPLAY_UNAVAILABLE",
  "WINDOW_PRIMARY_DISPLAY_MISSING",
  "WINDOW_DISPLAY_GEOMETRY_INVALID",
  "VISIBLE_TEST_VIEWPORT_UNAVAILABLE",
]);
// A spent budget is not positive attestation. Preserve startup/lifetime
// evidence; a previous clean Quit does not qualify the failed generation.
const QUALIFICATION_DEADLINE_CODES = new Set([
  "GO_CORE_CORE_RESOURCES_DEADLINE_EXPIRED",
  "GO_CORE_SHELL_RUNTIME_DEADLINE_EXPIRED",
]);
const PREVIOUS_DRAIN_FAILURE_CODES = new Set([
  "DESKTOP_PREVIOUS_QUIT_UNCONFIRMED",
  "GO_CORE_PREVIOUS_HOST_DRAIN_UNCONFIRMED",
]);

// A startup failure comes before any window, so without a native box it ends in
// silence. These are the words for the owner; the developer's remedy stays in
// the stderr report. A code listed here also gives the report its remedy. Keyed
// by closed code, never by text.
type StartupNotice = Readonly<{ title: string; message: string }>;

const USER_NOTICES: ReadonlyMap<string, StartupNotice> = new Map([
  [
    "DESKTOP_DISK_FULL",
    {
      title: "Your disk is full",
      message:
        "Farol could not write to your disk because it is full, so it did not start. Free up some space, then open Farol again.",
    },
  ],
  [
    "DESKTOP_DISK_READ_ONLY",
    {
      title: "Your disk is read-only",
      message:
        "Farol could not write to your disk because it is read-only, so it did not start. Restart your Mac, then open Farol again.",
    },
  ],
  [
    PROFILE_NEWER_THAN_BUILD_CODE,
    {
      title: "Farol data is from a newer version",
      message:
        "The saved Farol data was written by a newer version of Farol than this one. Open it with that newer version. This version did not change the data.",
    },
  ],
  [
    "UPDATE_RELAUNCH_TIMEOUT",
    {
      title: "Farol did not open after the update",
      message:
        "Farol could not finish checking the update in time, so it did not start. Your folders were not changed. Open Farol again in a few minutes.",
    },
  ],
  [
    "UPDATE_INSTALLER_CUSTODY_UNCONFIRMED",
    {
      title: "Farol installation is not confirmed",
      message:
        "Farol cannot confirm that its installation finished, so it did not start. Nothing was changed. If an installation is still running, let it finish and open Farol again: Farol reads the result each time it opens. Otherwise move the folder io.github.legrch.farol-installer out of ~/Library/Application Support, keeping it, and open Farol again: Farol then checks this copy against the published releases before it starts.",
    },
  ],
  [
    "UPDATE_INSTALLER_RECORD_DISK_FULL",
    {
      title: "Your disk is full",
      message:
        "Farol could not finish recording its installation because the disk is full, so it did not start. Free up some space, then open Farol again.",
    },
  ],
  [
    "UPDATE_ADOPTION_NETWORK_FAILURE",
    {
      title: "Farol can't verify this copy yet",
      message:
        "Farol could not verify this copy on its first launch, so it did not start. Nothing was changed. Connect to the internet, then open Farol again.",
    },
  ],
  [
    "UPDATE_ADOPTION_RATE_LIMITED",
    {
      title: "Farol can't verify this copy yet",
      message:
        "GitHub is limiting requests from this network, so Farol could not check this copy and did not start. Nothing was changed. Wait up to an hour, then open Farol again.",
    },
  ],
  [
    "UPDATE_ADOPTION_RELEASE_WITHDRAWN",
    {
      title: "Farol can't verify this copy",
      message:
        "GitHub no longer has this version's release file, so Farol could not check this copy and did not start. Nothing was changed. Download Farol from its releases page.",
    },
  ],
  [
    "UPDATE_ADOPTION_RELEASE_NOT_FOUND",
    {
      title: "Farol isn't a published release",
      message:
        "This copy of Farol isn't a published release. Nothing was changed. Download Farol from its releases page.",
    },
  ],
  [
    "UPDATE_ADOPTION_TREE_MISMATCH",
    {
      title: "Farol doesn't match its release",
      message:
        "This copy of Farol doesn't match its published release. Nothing was changed. Download it again.",
    },
  ],
  [
    "UPDATE_ADOPTION_RELEASE_MISMATCH",
    {
      title: "Farol doesn't match its release",
      message:
        "This copy of Farol doesn't match its published release. Nothing was changed. Download it again.",
    },
  ],
]);

const UNLISTED_NOTICE: StartupNotice = {
  title: "Farol could not start",
  message:
    "Something went wrong while Farol was starting, so it closed. Your folders were not changed. Open Farol again. If this happens again, report the code below.",
};
// Updates need the engine, so one that never starts must name the way past this
// version.
const ENGINE_NOTICE: StartupNotice = {
  title: "Farol could not start",
  message:
    "Farol's engine did not start, so Farol closed. Your folders were not changed. Open Farol again. If this happens again, download Farol from its releases page and report the code below.",
};
const UNCONFIRMED_NOTICE: StartupNotice = {
  title: "Farol could not confirm its start",
  message:
    "Farol could not tell how its start ended, so it closed. Your folders were not changed. Keep Farol's saved data and open Farol again. If this happens again, report the code below.",
};

// A launch beside a running update leaves at once and shows nothing: a box
// would keep this process open while the update helper opens the new version,
// which it does only once.
const BESIDE_AN_UPDATE_CODES = new Set([
  "STARTUP_PROMOTION_BUSY",
  "UPDATE_HELPER_EXIT_UNCONFIRMED",
]);

// Not where an earlier engine may still run: another copy would not help there.
function engineRefused(code: string): boolean {
  return (
    code.startsWith("GO_CORE_") &&
    code !== "GO_CORE_STARTUP_CLEANUP_UNCONFIRMED" &&
    !PREVIOUS_DRAIN_FAILURE_CODES.has(code)
  );
}

// GitHub's limit is named with the time it ends when the failure carries one.
function userNotice(code: string, error: unknown): StartupNotice | undefined {
  const notice = USER_NOTICES.get(code);
  const retryAt = (error as { retryAt?: unknown } | null | undefined)?.retryAt;
  if (
    !notice ||
    code !== "UPDATE_ADOPTION_RATE_LIMITED" ||
    typeof retryAt !== "number" ||
    !Number.isFinite(retryAt)
  )
    return notice;
  return {
    title: notice.title,
    message: notice.message.replace(
      "Wait up to an hour, then open Farol again.",
      `Open Farol again after ${limitEndTime(retryAt)}.`,
    ),
  };
}

/** The owner's notice for a startup failure, or null beside a running update. */
export function desktopStartupFailureNotice(
  code: string,
  outcomeUnknown = false,
  error?: unknown,
): StartupNotice | null {
  if (BESIDE_AN_UPDATE_CODES.has(code)) return null;
  const { title, message } = outcomeUnknown
    ? UNCONFIRMED_NOTICE
    : (userNotice(code, error) ??
      (engineRefused(code) ? ENGINE_NOTICE : UNLISTED_NOTICE));
  return { title, message: `${message}\n\nCode: ${code}` };
}

function outcomeUnconfirmed(error: unknown, code: string): boolean {
  return (
    (error instanceof BridgeError && error.state === "unknown") ||
    (error instanceof StartupBoundaryFailure && error.outcomeUnknown) ||
    code === "GO_CORE_UNKNOWN"
  );
}

// A full or read-only disk fails whichever write comes first, under a system
// message that names a private path: the errno says which of the two it is.
const DISK_FAILURE_CODES: Readonly<Record<string, string>> = {
  ENOSPC: "DESKTOP_DISK_FULL",
  EDQUOT: "DESKTOP_DISK_FULL",
  EROFS: "DESKTOP_DISK_READ_ONLY",
};

export function desktopStartupFailureCode(error: unknown): string {
  if (error instanceof BridgeError) {
    if (error.code === PROFILE_NEWER_THAN_BUILD_CODE) return error.code;
    // A disk the engine could not write is answered by its errno name.
    const disk = DISK_FAILURE_CODES[error.code];
    if (disk) return disk;
    if (BRIDGE_FAILURE_CODES.has(error.code))
      return `GO_CORE_${error.code.toUpperCase()}`;
    switch (error.state) {
      case "unavailable":
        return "GO_CORE_UNAVAILABLE";
      case "unknown":
        return "GO_CORE_UNKNOWN";
      case "refused":
        return "GO_CORE_REFUSED";
      case "unsupported":
        return "GO_CORE_UNSUPPORTED";
      default:
        return "GO_CORE_FAILURE";
    }
  }
  if (error instanceof StartAbandoned)
    return "GO_CORE_STARTUP_CLEANUP_UNCONFIRMED";
  const errno = (error as NodeJS.ErrnoException | null | undefined)?.code;
  const disk =
    typeof errno === "string" ? DISK_FAILURE_CODES[errno] : undefined;
  if (disk) return disk;
  const message = error instanceof Error ? error.message : "";
  return SAFE_FAILURE_CODE.test(message) ? message : "DESKTOP_STARTUP_FAILED";
}

export function desktopStartupFailureReport(
  error: unknown,
  environment: DesktopEnvironment,
): string {
  const code = desktopStartupFailureCode(error);
  const product =
    environment === "dev"
      ? "Farol Dev"
      : environment === "owner-preview"
        ? "Farol Preview"
        : "Farol";
  const notice = userNotice(code, error);
  const outcomeUnknown = outcomeUnconfirmed(error, code);
  const remedy =
    code === "DEV_SECONDARY_DISPLAY_UNAVAILABLE"
      ? "No non-primary display is available. Connect a second display, then run task dev -- --display=secondary again."
      : code === "DEV_SECONDARY_DISPLAY_TOO_SMALL"
        ? "The non-primary display work area is smaller than 640 by 520. Increase its available work area before launching Dev there."
        : outcomeUnknown
          ? "The startup outcome is unconfirmed. Preserve the profile and startup records, and inspect the original process and its result before deciding what to do next. Do not repeat an unconfirmed operation."
          : notice
            ? notice.message
            : QUALIFICATION_DEADLINE_CODES.has(code)
              ? "Checking the app's files exceeded the startup budget. Preserve the profile and startup records; inspect the qualification diagnostics and previous shutdown state before another launch."
              : PREVIOUS_DRAIN_FAILURE_CODES.has(code)
                ? "The previous session did not confirm shutdown. Preserve the existing profile and its recovery records; rebuilding the app does not settle this state. Use a qualified recovery procedure before reopening that profile."
                : DISPLAY_PRECONDITION_CODES.has(code)
                  ? "The visible-test display requirements are not met. Check available displays and the requested viewport before launching again. For ordinary Dev that fits a second display, use task dev -- --display=secondary. Use hidden mode only for an equivalent check."
                  : environment === "owner-preview" &&
                      code === "OWNER_PREVIEW_PROFILE_DIRECTORY_UNSAFE"
                    ? "The Preview profile or its parent is aliased or unsafe. Preserve the existing directories and resolve their physical separation before another launch; rebuilding does not repair this state."
                    : environment === "dev" &&
                        code === "DEV_PROFILE_DIRECTORY_AMBIGUOUS"
                      ? "Two distinct Dev profiles exist. Stop here and choose a profile explicitly; neither was moved or merged."
                      : environment === "dev"
                        ? "Fix the reported local build or configuration issue, then run 'task dev' again."
                        : "Rebuild the exact candidate, then launch it again.";
  return (
    `${product} main-process startup failed before the app became ready (${code}). ${remedy}\n` +
    (error instanceof StartupBoundaryFailure
      ? `FAROL_STARTUP_FAILURE_STAGE:${error.phase}\n`
      : "") +
    `${DESKTOP_STARTUP_FAILURE_PREFIX}${code}\n` +
    `${DESKTOP_LAUNCH_RESULT_PREFIX}startup-failed\n`
  );
}

// A native notice is modal: it holds the exit until someone dismisses it. A
// launch nobody is watching (E2E harness, CI, an explicit non-interactive or
// hidden run) must never get one, or it would block instead of exiting.
export function startupNoticeAllowed(
  env: NodeJS.ProcessEnv,
  argv: readonly string[],
): boolean {
  return (
    !argv.includes("--owner-background-only") &&
    !argv.includes("--preview-window-mode=hidden") &&
    env.FAROL_E2E !== "1" &&
    env.FAROL_NONINTERACTIVE !== "1" &&
    (env.CI === undefined || env.CI === "" || env.CI === "false")
  );
}

// What the owner can do about a window that did not open, by its cause.
const WINDOW_FAILURE_ADVICE: Readonly<Record<string, string>> = {
  DESKTOP_DISK_FULL:
    "Your disk is full. Free up some space, then open the window again.",
  DESKTOP_DISK_READ_ONLY:
    "Your disk is read-only. Restart your Mac, then open Farol again.",
};

/**
 * A window that could not open after startup, told as a failed start is: the
 * reason on stderr, and a box for a launch somebody is watching. Before startup
 * succeeded the failed start has its own notice, and during Quit or an update
 * Farol is leaving: then the line is all. The box holds nothing, and only one is
 * open at a time.
 */
export function windowFailureReporter(
  ports: Readonly<{
    env: NodeJS.ProcessEnv;
    argv: readonly string[];
    stderr: Readonly<{ write: (message: string) => unknown }>;
    dialog: Pick<Dialog, "showMessageBox">;
    startup: Pick<PrimaryStartup, "succeeded">;
    admission: Pick<
      DesktopAdmission,
      "quitInProgress" | "installedUpdateAdmission"
    >;
  }>,
): (error: unknown) => void {
  let open = false;
  return (error) => {
    const cause = desktopStartupFailureCode(error);
    const code =
      cause === "DESKTOP_STARTUP_FAILED" ? "WINDOW_OPEN_FAILED" : cause;
    ports.stderr.write(`FAROL_WINDOW_FAILURE:${code}\n`);
    if (
      open ||
      !ports.startup.succeeded ||
      ports.admission.quitInProgress ||
      ports.admission.installedUpdateAdmission ||
      !startupNoticeAllowed(ports.env, ports.argv)
    )
      return;
    open = true;
    const closed = () => {
      open = false;
    };
    try {
      void ports.dialog
        .showMessageBox({
          type: "error",
          message: "Farol could not open its window",
          detail: `${WINDOW_FAILURE_ADVICE[code] ?? "Farol is still running. Quit it, then open it again."}\n\nCode: ${code}`,
        })
        .then(closed, closed);
    } catch {
      closed();
    }
  };
}

export function terminateDesktopStartup(
  error: unknown,
  environment: DesktopEnvironment,
  sink: Readonly<{
    write: (message: string) => void;
    exit: (code: number) => void;
    // The native notice. It is shown once and never retried. It cannot skip the exit, but a modal notice
    // delays it until dismissed, so callers pass it only for an interactive
    // launch (`startupNoticeAllowed`). A notice that holds nothing answers with
    // a promise, and the exit follows its dismissal.
    notify?: (title: string, message: string) => void | Promise<unknown>;
  }>,
): void {
  let shown: void | Promise<unknown> = undefined;
  try {
    sink.write(desktopStartupFailureReport(error, environment));
    const code = desktopStartupFailureCode(error);
    const notice = desktopStartupFailureNotice(
      code,
      outcomeUnconfirmed(error, code),
      error,
    );
    if (notice && sink.notify) {
      try {
        shown = sink.notify(notice.title, notice.message);
      } catch {
        // The report above already carries the remedy; the exit still follows.
      }
    }
  } finally {
    // Startup has not been accepted as ready, so there is no useful process
    // to keep alive. Electron's default uncaught-exception path can otherwise
    // show a native JavaScript dialog and leave the main process running.
    const leave = () => sink.exit(1);
    if (shown instanceof Promise) void shown.then(leave, leave);
    else leave();
  }
}
