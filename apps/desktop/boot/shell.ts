import { app, Menu } from "electron";
import { randomUUID } from "node:crypto";
import os from "node:os";
import { containWindowOpenFailure } from "../window/policy";
import { PrimaryStartup } from "../host/instance/single";
import { openStartupSplash } from "../window/splash";
import { refuseProfileNewerThanBuild } from "../bridge/release/storage";
import { nameDesktopApplication } from "../host/boot/environment";
import { createStartupStage } from "../runtime/stage";
import { createShellChrome, type ShellChromePorts } from "../shell/chrome";
import type { DesktopBase } from "./base";

// The profile refusal, the startup marker, the application's names and the
// window chrome: what stands before any owner that can hold state.

export type ShellStepPorts = Pick<
  ShellChromePorts,
  | "brandImage"
  | "closed"
  | "updater"
  | "requestUpdateCheck"
  | "ensureWindow"
  | "placement"
  | "publisher"
  | "requestSidebarToggle"
  | "requestQuickSwitcher"
> &
  Readonly<{ recoverWindowOpenFailure: (error: unknown) => void }>;

export function composeShell(base: DesktopBase, later: ShellStepPorts) {
  const {
    buildIdentity,
    buildEnvironment,
    activeDesktopIdentity,
    displayProductName,
    displayEdition,
    displayWindowTitle,
    statePaths,
    ownerBackgroundOnly,
    windowMode,
    initialWindowSize,
  } = base.environment;
  // Read-only, and before the single-instance lock, the E2E stage marker and any
  // other userData write. A profile written by a newer build (or a marker larger
  // than the full check accepts) throws here: boot/run.ts is imported behind a handled
  // dynamic import, so main.ts reports it and exits, and nothing is written.
  refuseProfileNewerThanBuild(statePaths().state);
  const startupStage = createStartupStage({
    env: process.env,
    writeStderr: (line) => process.stderr.write(line),
    pid: process.pid,
    uid: () => process.getuid?.(),
    tmpdir: () => os.tmpdir(),
    hrtime: () => process.hrtime.bigint(),
    uuid: randomUUID,
  });
  const primaryStartup = new PrimaryStartup();

  nameDesktopApplication({
    app,
    process,
    buildEnvironment,
    activeDesktopIdentity,
    displayProductName,
    displayEdition,
    version: buildIdentity.version,
  });

  // The window chrome: brand image, About and Updates panels, application menu,
  // startup splash. It reads each later declaration when a call runs.
  const chrome = createShellChrome({
    app,
    menu: Menu,
    env: process.env,
    platform: process.platform,
    buildEnvironment,
    productName: displayProductName,
    windowTitle: displayWindowTitle,
    version: buildIdentity.version,
    builtAt: buildIdentity.builtAt,
    windowMode,
    ownerBackgroundOnly,
    initialWindowSize,
    brandImage: later.brandImage,
    closed: later.closed,
    updater: later.updater,
    requestUpdateCheck: later.requestUpdateCheck,
    contain: (work) =>
      containWindowOpenFailure(work, later.recoverWindowOpenFailure),
    ensureWindow: later.ensureWindow,
    window: base.cells.view.window.get,
    windowPresented: base.cells.view.presentationReady.get,
    placement: later.placement,
    openSplash: openStartupSplash,
    navigationShortcuts: base.cells.surface.navigationShortcuts.get,
    publisher: later.publisher,
    requestSidebarToggle: later.requestSidebarToggle,
    requestQuickSwitcher: later.requestQuickSwitcher,
  });

  return { startupStage, primaryStartup, ...chrome };
}

export type ShellStep = ReturnType<typeof composeShell>;
