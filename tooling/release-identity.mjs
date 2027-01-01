// Only committed package metadata chooses this channel; no environment or workspace URL.
export function requiresGoCore(version) {
  if (typeof version !== "string") return false;
  const prefix = /^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\./u.exec(version);
  // Only the historical 0.0/0.1 lines predate the mandatory Go core. Compare
  // decimal components as strings so large future versions cannot overflow.
  return (
    prefix !== null && (prefix[1] !== "0" || !["0", "1"].includes(prefix[2]))
  );
}

export const RELEASE_TAG =
  /^v(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)(-owner\.beta\.(?:0|[1-9][0-9]*))?$/u;

export function releaseBuildFields(packageDocument) {
  const release = packageDocument.farolRelease;
  if (release === undefined) return {};
  const tag =
    typeof packageDocument.version === "string"
      ? RELEASE_TAG.exec(`v${packageDocument.version}`)
      : null;
  if (
    release === null ||
    typeof release !== "object" ||
    Array.isArray(release) ||
    Object.keys(release).sort().join(",") !== "buildVersion,updateChannel" ||
    typeof release.buildVersion !== "string" ||
    !/^[1-9][0-9]{0,8}$/u.test(release.buildVersion) ||
    !tag ||
    release.updateChannel !== (tag[1] ? "github-owner-beta" : "github-stable")
  )
    throw new Error("RELEASE_BUILD_FIELDS_INVALID");
  return {
    updateChannel: release.updateChannel,
    buildVersion: release.buildVersion,
  };
}
