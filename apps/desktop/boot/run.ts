import "../window/bootstrap.ts";
import { composeDesktopHost } from "./host";
import {
  readCompiledDeclarations,
  readDesktopEnvironment,
} from "../host/boot/environment";
import { announceQuit } from "../host/quit/lifetime";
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
    announceQuit: (drained, restart) =>
      announceQuit(drained, undefined, restart),
  },
});

host.run(app.requestSingleInstanceLock(environment.instanceRequest));
