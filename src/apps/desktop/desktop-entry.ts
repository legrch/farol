import { app, dialog } from "electron";
import {
  startupNoticeAllowed,
  terminateDesktopStartup,
} from "../../../apps/desktop/host/reason";

// Keep main.ts behind a handled dynamic import. A synchronous failure while
// its build/configuration contracts are evaluated is therefore a classified
// rejected startup, not Electron's native uncaught-exception dialog.
void import("./main").catch((error: unknown) => {
  terminateDesktopStartup(
    error,
    process.env.FAROL_ENVIRONMENT === "dev" ? "dev" : "preview",
    {
      write: (message) => process.stderr.write(message),
      exit: (code) => app.exit(code),
      // The existing startup failure dialog; no userData is touched to show it.
      ...(startupNoticeAllowed(process.env, process.argv)
        ? {
            notify: (title: string, message: string) =>
              dialog.showErrorBox(title, message),
          }
        : {}),
    },
  );
});
