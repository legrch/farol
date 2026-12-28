import { systemPreferences, type Session, type WebContents } from "electron";
import {
  hardenRouteContents,
  hardenRouteSession,
} from "../../../../apps/desktop/chat/harden";
import { createRoutePermissions } from "../../../../apps/desktop/chat/policy";
import type { BrowserWindow } from "electron";
import type { LiveRoute } from "./live";
import { navigationHistory } from "./navigation";
import { remoteWebPreferences } from "./options";
import { allowedChatGptPageUrl } from "./policy";
import { reportPermissionDenied, type SignIn } from "./signin";

// All ChatGPT routes share one Electron session. What it permits, and to which
// page, is kept here for all of them.

const hardenedSessions = new WeakSet<Session>();
// The document generation of each page a route owns.
const permissionOwners = new WeakMap<WebContents, () => number | null>();
const permissions = createRoutePermissions(permissionOwners);

/** Hardens a session once, whichever route opens in it first. */
export function hardenSession(routeSession: Session): void {
  hardenRouteSession(routeSession, {
    permissions,
    hardened: hardenedSessions,
    askForMicrophoneAccess: () =>
      systemPreferences.askForMediaAccess("microphone"),
    microphoneAccessStatus: () =>
      systemPreferences.getMediaAccessStatus("microphone"),
    permissionDenied: reportPermissionDenied,
  });
}

/** Limits one page, the route's own or a popup's, to ChatGPT and its sign-in.
 * `track` follows the route's own page; a popup has none. */
export function hardenPage(
  live: LiveRoute,
  contents: WebContents,
  ports: Readonly<{
    title: () => string;
    signIn: Pick<SignIn, "blocked">;
    adoptPopup: (popup: BrowserWindow) => void;
    track: ((allowed: (url: string) => boolean) => void) | null;
  }>,
): void {
  const { options } = live;
  const { track } = ports;
  const allowed = (url: string) =>
    allowedChatGptPageUrl(url, options.e2eOrigin);
  hardenRouteContents(contents, {
    allowedUrl: allowed,
    blocked: ports.signIn.blocked,
    ...(options.onAddressRefused ? { refused: options.onAddressRefused } : {}),
    tracking: track && {
      owns: live.owns,
      publishHistory: () =>
        options.onNavigationHistoryChanged?.(navigationHistory(live)),
      homeUrl: () => options.homeUrl,
      documentGeneration: live.documentGeneration,
      owners: permissionOwners,
      trackReadiness: () => track(allowed),
    },
    popups: {
      presentation: () => options.windowPresentation,
      requiredAppName: () => options.requiredAppName,
      title: ports.title,
      webPreferences: () => remoteWebPreferences(options),
      adopt: ports.adoptPopup,
    },
  });
}
