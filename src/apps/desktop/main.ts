import "../../../apps/desktop/bridge/bootstrap.ts";
import { composeDesktopHost } from "../../../apps/desktop/boot/host";
import {
  readCompiledDeclarations,
  readDesktopEnvironment,
} from "../../../apps/desktop/host/environment";
import { UPDATE_IDLE_CHECK_MS } from "../../modules/release/contract/updater";
import {
  announceDrainedQuit,
  createDesktopHelperLifetime,
} from "../../modules/release/infra/native/lifetime";
import { app, dialog } from "electron";
import { guardDiagnosticPipes } from "../../../apps/desktop/host/pipes";

// The process entry: the pipes are guarded, the build identity and profile are
// read, the host is composed with the module classes application code does not
// import, and the single-instance lock decides what runs. A failure thrown here
// reaches desktop-entry, which reports it and exits.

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
    createDesktopHelperLifetime,
    announceDrainedQuit: () => announceDrainedQuit(),
    updateIdleCheckMs: UPDATE_IDLE_CHECK_MS,
  },
});

host.run(app.requestSingleInstanceLock(environment.instanceRequest));
