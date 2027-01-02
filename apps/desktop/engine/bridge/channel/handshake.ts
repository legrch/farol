import {
  validate,
  type Handshake,
  type Identity,
  type Outcome,
} from "../wire.ts";

// The profile ID a native launch asks for: its engine opens the profile itself
// and names it in its reply (server.Unstated).
export const unstatedProfile = "unstated";

export type HandshakeQualification =
  | Readonly<{ code: "invalid_backend_identity" | "wrong_backend_identity" }>
  | Readonly<{ identity: Identity }>;

// Judges the backend's reply to the original handshake against what this host
// asked for. It adopts nothing and sends nothing: the caller freezes and keeps
// the identity and context only when no refusal code is returned.
export function qualifyHandshake(
  result: Outcome,
  expected: Handshake,
): HandshakeQualification {
  if (result.status !== "ok" || !validate("Identity", result.data))
    return { code: "invalid_backend_identity" };
  const identity = result.data as unknown as Identity;
  if (
    identity.protocolMajor !== expected.protocolMajor ||
    identity.protocolMinor < expected.protocolMinor ||
    identity.buildId !== expected.buildId ||
    (expected.profileId !== unstatedProfile &&
      identity.profileId !== expected.profileId) ||
    result.context.backendGeneration !== identity.backendGeneration ||
    result.context.profileId !== identity.profileId
  )
    return { code: "wrong_backend_identity" };
  return { identity };
}

// Settings codes go to the recovery window. Other launch codes go to the
// existing startup notice. Neither path displays a diagnostic from a pipe.
const settingsCodes = [
  "SETTINGS_CORRUPT",
  "CONFIG_RENAME_REQUIRED",
  "SETTINGS_UNSAFE",
  "SETTINGS_READ_FAILED",
];

const startupCodes = new Set([
  ...settingsCodes,
  "PROFILE_IN_USE",
  "PROFILE_BINDING_INVALID",
  "PROFILE_ROOT_REFUSED",
  "PROFILE_ROOT_UNAVAILABLE",
  "PROFILE_NATIVE_UNSUPPORTED",
  "PROFILE_CLEANUP_UNKNOWN",
  "native_profile_storage_invalid",
  "FAROL_PROFILE_NEWER_THAN_BUILD",
  "PROFILE_PATH_REFUSED",
  "ENOSPC",
  "EDQUOT",
  "EROFS",
  "FRESH_SESSION_CLAIM_BUSY",
  "SETTINGS_COMPUTER_MISMATCH",
  "STARTUP_UNCONFIRMED",
]);

export function startupCode(code: string): string {
  return startupCodes.has(code) ? code : "handshake_refused";
}

export function settingsRefusal(code: string): boolean {
  return settingsCodes.includes(code);
}
