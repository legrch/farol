import os from "node:os";
import type { Dialog } from "electron";
import { readRuntimeBuildIdentity } from "./build";
import type { DesktopIdentity } from "./settings";
import { createInstanceRequest, readBuildLaunchIdentity } from "./peer";
import { selectBootIdentity, type BootIdentityApp } from "./identity";
import { readLaunchArguments } from "./launch";
import { desktopStatePaths } from "./paths";

// What the builder compiled into this process and what it was started as: the
// Go declarations, the build and boot identity, the profile layout, the launch
// arguments and the names the OS shows. Importing this does nothing; main
// calls each step where it used to run it inline, so their order stays there.

declare const __FAROL_GO_CORE__: unknown;
declare const __FAROL_GO_RESOURCES__: unknown;
declare const __FAROL_GO_SHELL__: {
  readonly support: unknown;
  readonly watchdogSourceBase64: string;
} | null;

// A legacy build has no Go declaration; a Go build never falls back after a
// failed launch, publication or operation. The builder supplies these
// constants; `typeof` keeps an unbundled import from throwing.
export function readCompiledDeclarations() {
  return {
    compiledGoCore:
      typeof __FAROL_GO_CORE__ === "undefined" ? null : __FAROL_GO_CORE__,
    compiledGoResources:
      typeof __FAROL_GO_RESOURCES__ === "undefined"
        ? null
        : __FAROL_GO_RESOURCES__,
    compiledGoShell:
      typeof __FAROL_GO_SHELL__ === "undefined" || __FAROL_GO_SHELL__ === null
        ? undefined
        : {
            support: __FAROL_GO_SHELL__.support,
            watchdogSource: Buffer.from(
              __FAROL_GO_SHELL__.watchdogSourceBase64,
              "base64",
            ),
          },
  };
}

export type DesktopEnvironmentPorts = Readonly<{
  /** The directory of the running bundle, which holds its build records. */
  directory: string;
  app: BootIdentityApp;
  dialog: Pick<Dialog, "showErrorBox">;
  process: Readonly<{
    env: NodeJS.ProcessEnv;
    argv: string[];
    stderr: Readonly<{ write: (message: string) => unknown }>;
    exit: (code: number) => never;
  }>;
}>;

/** Runs once at import time. It redirects Electron's profile paths, so nothing
 * may read `app.getPath` before it. */
export function readDesktopEnvironment(ports: DesktopEnvironmentPorts) {
  const { directory, app, dialog } = ports;
  const { env, argv, stderr } = ports.process;
  const buildIdentity = readRuntimeBuildIdentity(directory);
  const identity = selectBootIdentity({
    app,
    env,
    argv,
    stderr,
    exit: (code) => ports.process.exit(code),
    notify: (title, message) => dialog.showErrorBox(title, message),
  });
  // The profile's state layout, read at call time because the identity setup
  // above redirects `userData` before any state path is used.
  const statePaths = () =>
    desktopStatePaths({
      userData: app.getPath("userData"),
      tmpdir: os.tmpdir(),
    });
  // UX34-08: a dedicated, clearly-Farol-owned sign-in surface. DEV embeds it
  // in the main window; Preview keeps its existing window presentation.
  const signInWindowTitle = `Sign in to ChatGPT — ${identity.displayProductName}`;
  const launchIdentity = readBuildLaunchIdentity(
    directory,
    identity.buildEnvironment,
    buildIdentity,
  );
  const launch = readLaunchArguments(argv, env, identity.buildEnvironment);
  const instanceRequest = createInstanceRequest(
    launchIdentity,
    launch.ownerBackgroundOnly,
  );
  return {
    ...identity,
    ...launch,
    buildIdentity,
    statePaths,
    signInWindowTitle,
    launchIdentity,
    instanceRequest,
  };
}

export type DesktopNamingPorts = Readonly<{
  app: Readonly<{
    setName: (name: string) => void;
    setAppUserModelId: (id: string) => void;
    setAboutPanelOptions: (options: {
      applicationName: string;
      applicationVersion: string;
      version: string;
    }) => void;
  }>;
  process: { title: string; readonly platform: NodeJS.Platform };
  buildEnvironment: string;
  activeDesktopIdentity: Pick<
    DesktopIdentity,
    "applicationName" | "applicationId"
  >;
  displayProductName: string;
  displayEdition: string;
  version: string;
}>;

/** Names the running app to the OS. Display only: storage was already chosen. */
export function nameDesktopApplication(ports: DesktopNamingPorts) {
  const {
    app,
    process,
    buildEnvironment,
    activeDesktopIdentity,
    displayProductName,
    displayEdition,
    version,
  } = ports;
  app.setName(activeDesktopIdentity.applicationName);
  // Darwin process.title erases argv. Dev stop authorization needs its original
  // entrypoint and explicit profile assertion; the Dev-only bundle owns display
  // naming.
  if (buildEnvironment !== "dev")
    process.title = activeDesktopIdentity.applicationName;
  if (process.platform === "win32")
    app.setAppUserModelId(activeDesktopIdentity.applicationId);
  if (process.platform === "darwin") {
    // macOS's default About panel otherwise reads the raw release identity
    // (app.getName()); this is display-only and does not touch that
    // identity or the bundle ID.
    app.setAboutPanelOptions({
      applicationName: displayProductName,
      applicationVersion: displayEdition
        ? `${version} (${displayEdition})`
        : version,
      version: "",
    });
  }
}
