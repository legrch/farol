import type { DesktopEnvironment } from "./settings";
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
  "profile_cleanup_unconfirmed",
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

// First-launch adoption failures and an update relaunch out of time are the
// startup failures a recipient can act on, and the process has no window yet:
// these are shown in a native error box and repeated in the stderr remedy. Keyed by closed code, never by text.
const USER_NOTICES: ReadonlyMap<
  string,
  Readonly<{ title: string; message: string }>
> = new Map([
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
        "Farol could not finish checking the update in time, so it did not start; open Farol again in a few minutes.",
    },
  ],
  [
    "UPDATE_INSTALLER_CUSTODY_UNCONFIRMED",
    {
      title: "Farol installation needs review",
      message:
        "Farol cannot confirm that its installation finished. If the installer is still running, wait for it to end and open Farol again. Otherwise move the folder io.github.legrch.farol-installer out of ~/Library/Application Support, keeping it, and open Farol again: Farol then checks this copy against the published releases before it starts.",
    },
  ],
  [
    "UPDATE_INSTALLER_RECORD_DISK_FULL",
    {
      title: "Not enough disk space",
      message:
        "Farol could not finish recording its installation because the disk is full. Free disk space and open Farol again.",
    },
  ],
  [
    "UPDATE_ADOPTION_NETWORK_FAILURE",
    {
      title: "Farol can't verify this copy yet",
      message:
        "Connect to the internet to verify Farol on first launch, then open Farol again.",
    },
  ],
  [
    "UPDATE_ADOPTION_RATE_LIMITED",
    {
      title: "Farol can't verify this copy yet",
      message:
        "GitHub is limiting requests from this network, so Farol couldn't check this copy. Wait up to an hour, then open Farol again.",
    },
  ],
  [
    "UPDATE_ADOPTION_RELEASE_WITHDRAWN",
    {
      title: "Farol can't verify this copy",
      message:
        "GitHub no longer has this version's release file. Download Farol from its releases page.",
    },
  ],
  [
    "UPDATE_ADOPTION_RELEASE_NOT_FOUND",
    {
      title: "Farol isn't a published release",
      message:
        "This copy of Farol isn't a published release. Download Farol from its releases page.",
    },
  ],
  [
    "UPDATE_ADOPTION_TREE_MISMATCH",
    {
      title: "Farol doesn't match its release",
      message:
        "This copy of Farol doesn't match its published release. Download it again.",
    },
  ],
  [
    "UPDATE_ADOPTION_RELEASE_MISMATCH",
    {
      title: "Farol doesn't match its release",
      message:
        "This copy of Farol doesn't match its published release. Download it again.",
    },
  ],
]);

/** The user-facing notice for a recoverable startup code, or null. */
export function desktopStartupFailureNotice(
  code: string,
): Readonly<{ title: string; message: string }> | null {
  return USER_NOTICES.get(code) ?? null;
}

export function desktopStartupFailureCode(error: unknown): string {
  if (error instanceof BridgeError) {
    if (error.code === PROFILE_NEWER_THAN_BUILD_CODE) return error.code;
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
  const notice = desktopStartupFailureNotice(code);
  const outcomeUnknown =
    (error instanceof BridgeError && error.state === "unknown") ||
    (error instanceof StartupBoundaryFailure && error.outcomeUnknown) ||
    code === "GO_CORE_UNKNOWN";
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
// launch nobody is watching (E2E harness, CI, an explicit non-interactive
// run) must never get one, or it would block instead of exiting.
export function startupNoticeAllowed(env: NodeJS.ProcessEnv): boolean {
  return (
    env.FAROL_E2E !== "1" &&
    env.FAROL_NONINTERACTIVE !== "1" &&
    (env.CI === undefined || env.CI === "" || env.CI === "false")
  );
}

export function terminateDesktopStartup(
  error: unknown,
  environment: DesktopEnvironment,
  sink: Readonly<{
    write: (message: string) => void;
    exit: (code: number) => void;
    // Optional native notice for recoverable first-launch failures only. It is
    // shown once and never retried. It cannot skip the exit, but a modal notice
    // delays it until dismissed, so callers pass it only for an interactive
    // launch (`startupNoticeAllowed`).
    notify?: (title: string, message: string) => void;
  }>,
): void {
  try {
    sink.write(desktopStartupFailureReport(error, environment));
    const notice = desktopStartupFailureNotice(
      desktopStartupFailureCode(error),
    );
    if (notice && sink.notify) {
      try {
        sink.notify(notice.title, notice.message);
      } catch {
        // The report above already carries the remedy; the exit still follows.
      }
    }
  } finally {
    // Startup has not been accepted as ready, so there is no useful process
    // to keep alive. Electron's default uncaught-exception path can otherwise
    // show a native JavaScript dialog and leave the main process running.
    sink.exit(1);
  }
}
