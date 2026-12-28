import type { BrowserWindow, WebContents } from "electron";
import {
  createUpdateAdmission,
  type UpdateAdmission,
  type UpdateClosing,
} from "../../../../apps/desktop/chat/admission";
import type { LiveRoute } from "./live";
import type { ChatGptRouteSurface } from "./surface";

export type ClosingPorts = Readonly<{
  live: LiveRoute;
  popups: () => Iterable<BrowserWindow>;
  // The update holds the route: nothing opens and no turn begins.
  reserved: () => boolean;
  setReserved: (reserved: boolean) => void;
  opening: () => boolean;
  taskInFlight: () => boolean;
  signInMode: () => boolean;
  hasOpenSurface: () => boolean;
  setDisposing: (disposing: boolean) => void;
  stopActivity: () => void;
  // Remembers the conversation shown, so that it is what opens next.
  keepConversation: (contents: WebContents) => void;
  forget: () => void;
}>;

/** What an update asks of a route: that it is idle, or that it closes. */
export function createUpdateClosing(ports: ClosingPorts): UpdateAdmission {
  const { live } = ports;
  return createUpdateAdmission<ChatGptRouteSurface>({
    homeUrl: live.options.homeUrl,
    route: {
      reserved: ports.reserved,
      setReserved: ports.setReserved,
      opening: ports.opening,
      taskInFlight: ports.taskInFlight,
      signInMode: ports.signInMode,
      hasLivePopup: () =>
        [...ports.popups()].some((popup) => !popup.isDestroyed()),
      hasOpenSurface: ports.hasOpenSurface,
      surface: live.surface,
      loaded: live.loaded,
      documentGeneration: live.documentGeneration,
      beginClose: () => beginClose(ports),
      endClose: () => ports.setDisposing(false),
    },
    clock: {
      now: () => Date.now(),
      after: (callback, ms) => {
        const timer = setTimeout(callback, ms);
        return () => clearTimeout(timer);
      },
    },
    report: (diagnostic) => {
      try {
        live.options.onUpdateAdmissionDiagnostic?.(
          Object.freeze({ ...diagnostic }),
        );
      } catch {
        // Observers cannot change admission, cleanup, or public error behavior.
      }
    },
  });
}

// The route's half of closing for an update. Admission owns the sequence, the
// confirmation and the reservation.
function beginClose(ports: ClosingPorts): UpdateClosing {
  const surface = ports.live.surface();
  const popups = [...ports.popups()];
  ports.stopActivity();
  if (surface && !surface.isDestroyed())
    ports.keepConversation(surface.webContents);
  const contents = [
    ...(surface ? [surface.webContents] : []),
    ...popups.map((popup) => popup.webContents),
  ];
  // Suppress ordinary window-close navigation while the update owns input.
  ports.setDisposing(true);
  for (const popup of popups) if (!popup.isDestroyed()) popup.destroy();
  if (surface && !surface.isDestroyed()) surface.destroy();
  return {
    contents,
    settled: () =>
      !(
        (surface && !surface.isDestroyed()) ||
        popups.some((popup) => !popup.isDestroyed())
      ),
    forget: ports.forget,
  };
}
