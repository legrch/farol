import fs from "node:fs";
import path from "node:path";
import type { DesktopEnvironment } from "./profile/channel.ts";
import { freshReviewAppData } from "./profile/review.ts";

export {
  DEV_DISPLAY_NAME,
  desktopIdentity,
  desktopEnvironment,
  desktopProfileEnvironment,
  type DesktopIdentity,
  type DesktopEnvironment,
} from "./profile/channel.ts";
export {
  OWNER_PREVIEW_IDENTITY,
  ownerPreviewIdentity,
  assertOwnerPreviewProfileSeparation,
  prepareOwnerPreviewProfile,
} from "./profile/preview.ts";
export { desktopUserDataPath } from "./profile/data.ts";
export {
  codexChildHomePath,
  desktopCodexConfigPath,
  desktopCodexChildHomes,
} from "./profile/child.ts";

export function desktopAppDataPath(
  environment: DesktopEnvironment,
  nativeAppData: string,
  options: Readonly<{
    enabled: boolean;
    override: string | undefined;
    acceptanceProfile?: string | undefined;
    testRoot?: string | undefined;
    testHome?: string | undefined;
    testProof?: string | undefined;
  }>,
): string {
  if (options.acceptanceProfile?.startsWith("review:") === true) {
    if (
      environment !== "dev" ||
      options.enabled ||
      options.override !== undefined ||
      options.testRoot !== undefined ||
      options.testProof !== undefined
    ) {
      throw new Error("DESKTOP_ACCEPTANCE_PROFILE_CONFLICT");
    }
    return freshReviewAppData(nativeAppData, options.acceptanceProfile);
  }
  if (
    options.acceptanceProfile !== undefined &&
    options.acceptanceProfile !== "1"
  ) {
    throw new Error("DESKTOP_ACCEPTANCE_PROFILE_INVALID");
  }
  if (options.acceptanceProfile === "1") {
    if (environment !== "dev" || options.enabled) {
      throw new Error("DESKTOP_ACCEPTANCE_PROFILE_CONFLICT");
    }
    // A real, persistent first-run profile. No E2E seams and no mutation of
    // the ordinary DEV directory. The launcher owns the marker.
    return path.join(nativeAppData, "Farol Dev Acceptance");
  }
  if (!options.enabled) return nativeAppData;
  // Validate before Electron selects userData/sessionData or opens a lock. A
  // missing override must never fall back to either ordinary owner profile.
  return isolatedE2EAppData(
    options.override,
    options.testRoot,
    options.testHome,
    options.testProof,
  );
}

const E2E_ROOT_MARKER = ".farol-e2e-root";
const E2E_ROOT_NAME =
  /^(?:farol-e2e-home|farol-dev-onboarding-startup|onboarding-visual)-[A-Za-z0-9]{6,}$/u;
const E2E_APP_DATA_NAMES = new Set([
  "farol-e2e-app-data",
  "app-data",
  "legacy-app-data",
  "failed-app-data",
]);
const E2E_HOME_NAMES = new Set(["home", "failed-home"]);

function isolatedE2EAppData(
  override: string | undefined,
  testRoot: string | undefined,
  testHome: string | undefined,
  testProof: string | undefined,
): string {
  const invalid = () => new Error("DESKTOP_E2E_APP_DATA_INVALID");
  // The live Go helper resolves this fixed native layout from its disposable
  // home. This is an E2E-only shape, never a caller-selected ordinary profile.
  const nativeAppData =
    testHome !== undefined &&
    override === path.join(testHome, "Library", "Application Support");
  if (
    override === undefined ||
    testRoot === undefined ||
    testHome === undefined ||
    testProof === undefined ||
    ![override, testRoot, testHome].every(
      (value) => path.isAbsolute(value) && !value.includes("\0"),
    ) ||
    !/^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/u.test(testProof) ||
    !E2E_ROOT_NAME.test(path.basename(testRoot)) ||
    (!nativeAppData &&
      (path.dirname(override) !== testRoot ||
        !E2E_APP_DATA_NAMES.has(path.basename(override)))) ||
    (nativeAppData &&
      !/^farol-e2e-home-[A-Za-z0-9]{6,}$/u.test(path.basename(testRoot))) ||
    !(
      testHome === testRoot ||
      (path.dirname(testHome) === testRoot &&
        E2E_HOME_NAMES.has(path.basename(testHome)))
    )
  ) {
    throw invalid();
  }
  try {
    const parent = fs.realpathSync(path.dirname(testRoot));
    // Test homes are minted beneath the OS temporary directory, never beneath
    // an owner profile or a repository. TMPDIR itself may point at testRoot.
    if (
      parent !== "/tmp" &&
      parent !== "/private/tmp" &&
      !/^\/private\/var\/folders\/[^/]+\/[^/]+\/T$/u.test(parent)
    )
      throw invalid();
    if (nativeAppData) {
      assertNativeE2EAppData(override, testRoot, testHome, testProof);
      return override;
    }
    const rootInfo = fs.lstatSync(testRoot);
    const homeInfo = fs.lstatSync(testHome);
    const appDataInfo = fs.lstatSync(override);
    for (const info of [rootInfo, homeInfo, appDataInfo]) {
      if (
        !info.isDirectory() ||
        info.isSymbolicLink() ||
        (info.mode & 0o077) !== 0
      ) {
        throw invalid();
      }
    }
    const realRoot = fs.realpathSync(testRoot);
    if (realRoot !== path.join(parent, path.basename(testRoot)))
      throw invalid();
    const realHome = fs.realpathSync(testHome);
    if (
      realHome !==
      (testHome === testRoot
        ? realRoot
        : path.join(realRoot, path.basename(testHome)))
    ) {
      throw invalid();
    }
    if (
      fs.realpathSync(override) !== path.join(realRoot, path.basename(override))
    ) {
      throw invalid();
    }
    const marker = path.join(realRoot, E2E_ROOT_MARKER);
    const markerInfo = fs.lstatSync(marker);
    if (
      !markerInfo.isFile() ||
      markerInfo.isSymbolicLink() ||
      (markerInfo.mode & 0o077) !== 0 ||
      markerInfo.size > 64 ||
      fs.readFileSync(marker, "utf8") !== testProof
    ) {
      throw invalid();
    }
  } catch {
    throw invalid();
  }
  return override;
}

/** Read-only admission of the fixed native E2E layout. Every component and
 * the UUID proof are pinned across the bounded read, before Electron opens it.
 * Never repair permissions, follow aliases, or create profile state here.
 */
function assertNativeE2EAppData(
  appData: string,
  root: string,
  home: string,
  proof: string,
): void {
  const invalid = () => new Error("DESKTOP_E2E_APP_DATA_INVALID");
  const uid = process.getuid?.();
  const directories = [
    ...new Set([root, home, path.join(home, "Library"), appData]),
  ];
  const before = directories.map((directory) => {
    const info = fs.lstatSync(directory);
    if (
      uid === undefined ||
      !info.isDirectory() ||
      info.isSymbolicLink() ||
      info.uid !== uid ||
      (info.mode & 0o7777) !== 0o700 ||
      fs.realpathSync.native(directory) !== directory
    )
      throw invalid();
    return info;
  });
  const same = (a: fs.Stats, b: fs.Stats): boolean =>
    a.dev === b.dev &&
    a.ino === b.ino &&
    a.mode === b.mode &&
    a.uid === b.uid &&
    a.nlink === b.nlink &&
    a.size === b.size &&
    a.mtimeMs === b.mtimeMs &&
    a.ctimeMs === b.ctimeMs;
  const marker = path.join(root, E2E_ROOT_MARKER);
  const named = fs.lstatSync(marker);
  if (
    !named.isFile() ||
    named.isSymbolicLink() ||
    named.uid !== uid ||
    named.nlink !== 1 ||
    (named.mode & 0o7777) !== 0o600 ||
    named.size !== proof.length
  )
    throw invalid();
  const fd = fs.openSync(
    marker,
    fs.constants.O_RDONLY | fs.constants.O_NOFOLLOW | fs.constants.O_NONBLOCK,
  );
  try {
    if (!same(named, fs.fstatSync(fd))) throw invalid();
    const bytes = Buffer.alloc(proof.length + 1);
    const count = fs.readSync(fd, bytes, 0, bytes.length, 0);
    if (
      count !== proof.length ||
      bytes.subarray(0, count).toString("utf8") !== proof ||
      !same(named, fs.fstatSync(fd)) ||
      !same(named, fs.lstatSync(marker))
    )
      throw invalid();
    directories.forEach((directory, index) => {
      const prior = before[index];
      if (
        prior === undefined ||
        !same(prior, fs.lstatSync(directory)) ||
        fs.realpathSync.native(directory) !== directory
      )
        throw invalid();
    });
  } finally {
    fs.closeSync(fd);
  }
}
