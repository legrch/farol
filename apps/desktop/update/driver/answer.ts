// What the engine is answered for an effect: the shape of the answer to each
// kind, and how a port's result is put in it. What no rule here knows is lost.
import type {
  AutomaticUpdatePreference,
  AutomaticUpdatePreferenceResult,
  InstallOnQuitPreference,
  InstallOnQuitPreferenceResult,
} from "../../../../src/modules/release/contract/updater";
import type { Json, ReleaseUpdateEffect } from "../../bridge/wire.ts";
import { text } from "./view.ts";

const CODE = /^[A-Z][A-Z0-9_]{0,100}$/u;
export const LOST = { result: "lost" } as const;
export const DONE = { result: "done" } as const;

export type Kind = ReleaseUpdateEffect["kind"];
export type Answered = Exclude<Kind, "cancelPending">;

export const answerShapes: Readonly<Record<Answered, string>> = {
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
  notice: "ReleaseUpdateNoticeAnswer",
  noticeSeen: "ReleaseUpdateDoneAnswer",
  noticeFailureResolved: "ReleaseUpdateDoneAnswer",
  readAutomaticUpdatePreference: "ReleaseUpdatePreferenceAnswer",
  writeAutomaticUpdatePreference: "ReleaseUpdatePreferenceAnswer",
  readInstallOnQuitPreference: "ReleaseUpdatePreferenceAnswer",
  writeInstallOnQuitPreference: "ReleaseUpdatePreferenceAnswer",
};

/** A known failure with its code and what it says about recovery, else lost. */
export function failure(result: unknown): Json {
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

export const acknowledged = (result: unknown): Json =>
  (result as { ok?: unknown } | null | undefined)?.ok === true
    ? DONE
    : failure(result);

/** Accepted, blocked or unknown; a Quit handoff must have exactly its shape. */
export function handoff(outcome: unknown, exact: boolean): Json {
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
export function chosen(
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
