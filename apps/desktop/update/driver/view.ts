// How the engine's state is shown to the window: its view, the owner's two
// choices beside it, and whether the engine is at rest.
import type {
  AutomaticUpdatePreference,
  InstallOnQuitPreference,
  UpdateView,
} from "../../../../src/modules/release/contract/updater";
import {
  validate,
  type ReleaseUpdatePreference,
  type ReleaseUpdateState,
  type ReleaseUpdateView,
} from "../../bridge/wire.ts";

/** A field only where it says something. */
export const text = <K extends string>(
  name: K,
  value: string | null | undefined,
) => (value ? { [name]: value } : {}) as { [P in K]?: string };

export function stateOf(data: unknown): ReleaseUpdateState | null {
  return validate("ReleaseUpdateState", data)
    ? (data as ReleaseUpdateState)
    : null;
}

/** The public view of a wire view, without its preference projections. */
export function phaseView(view: ReleaseUpdateView): UpdateView {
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
      };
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
        ...text("offer", view.offer),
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
        ...notice,
      };
  }
}

export function automaticChoice(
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

export function quitChoice(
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

/** Go neither checks, transfers nor writes a choice. */
export function quiet(state: ReleaseUpdateState): boolean {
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
