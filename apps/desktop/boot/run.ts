import "../window/bootstrap.ts";
import { composeDesktopHost } from "./host";
import {
  readCompiledDeclarations,
  readDesktopEnvironment,
} from "../host/boot/environment";
import { UPDATE_IDLE_CHECK_MS } from "../../../src/modules/release/contract/updater";
import {
  announceDrainedQuit,
  desktopLifetimePipes,
} from "../../../src/modules/release/infra/native/lifetime";
import { app, dialog } from "electron";
import { guardDiagnosticPipes } from "../host/startup/pipes";

// The process entry: the pipes are guarded, the build identity and profile are
// read, the host is composed with the module classes application code does not
// import, and the single-instance lock decides what runs. A failure thrown here
// reaches main.ts, which reports it and exits.

guardDiagnosticPipes([process.stdout, process.stderr]);
const directory = __dirname;
const declarations = readCompiledDeclarations();
const environment = readDesktopEnvironment({
  directory,
  app,
  dialog,
  process,
});

const host = composeDesktopHost({
  directory,
  declarations,
  environment,
  parts: {
    desktopLifetimePipes,
    announceDrainedQuit: () => announceDrainedQuit(),
    updateIdleCheckMs: UPDATE_IDLE_CHECK_MS,
  },
});

host.run(app.requestSingleInstanceLock(environment.instanceRequest));
