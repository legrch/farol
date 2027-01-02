import lastUnsigned from "./last-unsigned-release.json" with { type: "json" };

// Who signs Farol, what is signed and with which rights. The reasons are in
// docs/reference/modules/release/signed-package.md.

// The owner's Developer ID team. Nothing is signed for another team, and no
// other team's signature passes as signed.
export const SIGNING_TEAM_ID = "86WTRL7VG2";
export const BUNDLE_ID = "io.github.legrch.farol";
// What every signed package carries for its updates: the public half of the
// update key, which is no secret, and the address that installed copies read.
export const UPDATE_PUBLIC_ED25519 =
  "vPEAeym3YD7xpwNWB6rrQp6I+WpHmwLs3vnZAIz0jZ4=";
export const UPDATE_FEED_URL =
  "https://github.com/legrch/farol/releases/latest/download/appcast.xml";

const TEAM = /^[A-Z0-9]{10}$/u;
const JIT = "com.apple.security.cs.allow-jit";
const MICROPHONE = "com.apple.security.device.audio-input";

export const RUNTIME = "Contents/Frameworks/Electron Runtime.app";
export const RESOURCES = "Contents/Resources/app";
export const LAUNCHER = "Contents/MacOS/Farol";
const frameworks = `${RUNTIME}/Contents/Frameworks`;
const chromium = `${frameworks}/Electron Framework.framework`;

const electron = (path, executable, identifier, entitlements = []) => ({
  path,
  role: "electron-code",
  executable,
  identifier,
  entitlements,
});
const loose = (path, identifier) => electron(path, path, identifier);
const framework = (name, identifier) =>
  electron(
    `${frameworks}/${name}.framework`,
    `${frameworks}/${name}.framework/Versions/A/${name}`,
    identifier,
  );
const helper = (kind, entitlements) =>
  electron(
    `${frameworks}/Electron Helper${kind}.app`,
    `${frameworks}/Electron Helper${kind}.app/Contents/MacOS/Electron Helper${kind}`,
    "com.github.Electron.helper",
    entitlements,
  );
const program = (name, role, identifier) => ({
  path: `${RESOURCES}/${name}`,
  role,
  executable: `${RESOURCES}/${name}`,
  identifier: `${BUNDLE_ID}.${identifier}`,
  entitlements: [],
});

const sparkle = (name, executable, identifier) => ({
  path: name,
  role: "sparkle-code",
  executable,
  identifier,
  entitlements: [],
});
export const frameworkPath = "Contents/Frameworks/Sparkle.framework";
const current = frameworkPath + "/Versions/B";
const updater = current + "/Updater.app";

/** Everything inside the app that is signed, in the order of signing. */
export const INNER_COMPONENTS = Object.freeze([
  loose(`${chromium}/Versions/A/Libraries/libffmpeg.dylib`, "libffmpeg"),
  loose(
    `${chromium}/Versions/A/Libraries/libvk_swiftshader.dylib`,
    "libvk_swiftshader",
  ),
  loose(
    `${chromium}/Versions/A/Helpers/chrome_crashpad_handler`,
    "chrome_crashpad_handler",
  ),
  loose(
    `${frameworks}/Squirrel.framework/Versions/A/Resources/ShipIt`,
    "ShipIt",
  ),
  framework("Electron Framework", "com.github.Electron.framework"),
  framework("Mantle", "com.electron.mantle"),
  framework("ReactiveObjC", "com.electron.reactive"),
  framework("Squirrel", "com.github.Squirrel"),
  helper("", [JIT]),
  helper(" (Renderer)", [JIT]),
  helper(" (GPU)", [JIT]),
  helper(" (Plugin)", []),
  electron(
    RUNTIME,
    `${RUNTIME}/Contents/MacOS/Electron`,
    "com.github.Electron",
    [JIT, MICROPHONE],
  ),
  program("farol-backend", "backend", "backend"),
  program("tunnel-client", "tunnel-client", "tunnel"),
  sparkle(current + "/Autoupdate", current + "/Autoupdate", "Autoupdate"),
  sparkle(
    updater,
    updater + "/Contents/MacOS/Updater",
    "org.sparkle-project.Sparkle.Updater",
  ),
  sparkle(frameworkPath, current + "/Sparkle", "org.sparkle-project.Sparkle"),
]);

/** The app itself. Its signature is also the signature of the launcher. */
export const OUTER_COMPONENT = Object.freeze({
  path: LAUNCHER,
  role: "bootstrap",
  executable: LAUNCHER,
  identifier: BUNDLE_ID,
  entitlements: [],
});

/** The pair that every signed release is above, in both numbers. */
export const LAST_UNSIGNED_RELEASE = Object.freeze({ ...lastUnsigned });

// One version and build number name one set of bytes, and the signed form of a
// build differs from the unsigned form.
export function assertAboveLastUnsigned(
  { version, buildVersion },
  unsigned = LAST_UNSIGNED_RELEASE,
) {
  const numbers = (value) =>
    /^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$/u
      .exec(value ?? "")
      ?.slice(1)
      .map(BigInt);
  const candidate = numbers(version);
  const last = numbers(unsigned.version);
  const differs = candidate?.findIndex((value, index) => value !== last[index]);
  if (
    candidate === undefined ||
    differs === -1 ||
    candidate[differs] < last[differs] ||
    !/^[1-9][0-9]{0,8}$/u.test(buildVersion ?? "") ||
    Number(buildVersion) <= Number(unsigned.buildVersion)
  )
    throw new Error("SIGNED_VERSION_NOT_ABOVE_UNSIGNED");
}

export function pinnedTeam(team) {
  if (!TEAM.test(team)) throw new Error("SIGNING_TEAM_UNPINNED");
  return team;
}

/** The identity has to say Developer ID and the pinned team. */
export function signingIdentity(name, team) {
  const named = /^Developer ID Application: [^\n]+ \(([A-Z0-9]{10})\)$/u.exec(
    name ?? "",
  );
  if (named?.[1] !== pinnedTeam(team))
    throw new Error("SIGNING_IDENTITY_REFUSED");
  return name;
}

export function designatedRequirement(identifier, team) {
  return (
    `identifier "${identifier}" and anchor apple generic` +
    " and certificate 1[field.1.2.840.113635.100.6.2.6]" +
    " and certificate leaf[field.1.2.840.113635.100.6.1.13]" +
    ` and certificate leaf[subject.OU] = "${pinnedTeam(team)}"`
  );
}

/** What a component's signature has to be, in the declaration's words. */
export function expectedSignature({ identifier, entitlements }, team) {
  return {
    teamId: pinnedTeam(team),
    identifier,
    designatedRequirement: designatedRequirement(identifier, team),
    hardenedRuntime: true,
    entitlements: Object.fromEntries(
      [...entitlements].sort().map((key) => [key, true]),
    ),
  };
}

export function entitlementsPlist(entitlements) {
  return `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
${entitlements.map((key) => `  <key>${key}</key>\n  <true/>\n`).join("")}</dict>
</plist>
`;
}
