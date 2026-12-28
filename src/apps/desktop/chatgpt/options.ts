import type { BrowserWindow, WebPreferences } from "electron";
import type { ChatGptUpdateAdmissionDiagnostic } from "../../../../apps/desktop/chat/admission";
import type { ChatGptProfilePreparationDiagnostic } from "../../../../apps/desktop/chat/instant";
import type { ChatGptWindowPresentation } from "../../../../apps/desktop/chat/policy";
import type {
  ChatGptSignInBlockedDiagnostic,
  ChatGptSignInOutcomeDiagnostic,
} from "../../../../apps/desktop/chat/signin";
import type { PhysicalPageContentProfile } from "./page";
import {
  CHATGPT_PARTITION,
  allowedChatGptPageUrl,
  type ChatGptPageObservation,
} from "./policy";
import type { ChatGptRouteSurfaceFactory } from "./surface";

// A dedicated sign-in surface (see `openForSignIn`) is distinct from the
// same route being reused to run a task: it carries a title of its own, a
// "Return to Farol" banner, and a truthful signed-in/not/unknown status
// reported once on return. DEV embeds the surface in its main window;
// Preview retains the separate-window presentation (UX34-08).
export type ChatGptSignInStatus =
  "authenticated" | "not_authenticated" | "unknown";

export type ChatGptRouteOptions = Readonly<{
  homeUrl: string;
  initialUrl: string;
  e2eOrigin: string | null;
  parent: () => BrowserWindow | null;
  partition?:
    | "persist:farol-app-chatgpt"
    | "persist:farol-dev-chatgpt"
    | "persist:farol-owner-preview-chatgpt";
  requiredAppName?: string;
  // Ordinary manual ChatGPT messages remain under the owner's control.
  // Automated app-bound tasks still check requiredAppName before submission.
  // Production must not enable this until the route keeps every surface and
  // popup in custody until confirmed destruction (Brain decision 31; backlog
  // item 7). tests/architecture/protected-route-option.test.ts enforces it.
  requireAppForManualMessages?: boolean;
  collapseSidebarByDefault?: boolean;
  windowPresentation?: ChatGptWindowPresentation;
  surfaceFactory?: ChatGptRouteSurfaceFactory;
  title?: string;
  onClosed?: (conversationUrl: string | null, taskRunning: boolean) => void;
  onConversationChanged?: (conversationUrl: string | null) => void;
  onTaskActivityChanged?: (
    state: "idle" | "running" | "outcome_unknown",
  ) => void;
  onLoadStateChanged?: (state: "loading" | "loaded" | "failed") => void;
  // An address the page was refused, and whether the owner's press asked for it.
  // The address is for the notice only and is never logged.
  onAddressRefused?: (url: string, byOwner: boolean) => void;
  onSignInPageFailed?: () => void;
  onDocumentCommitted?: () => void;
  onNavigationHistoryChanged?: (
    state: Readonly<{ back: boolean; forward: boolean }>,
  ) => void;
  onDisposed?: () => void;
  // One best-effort notification per refused acquisition/recheck or failed release.
  // Cleanup failures supersede an earlier probe refusal; repeated release shares
  // its original promise and does not notify again. Successful operations are quiet.
  onUpdateAdmissionDiagnostic?: (
    diagnostic: ChatGptUpdateAdmissionDiagnostic,
  ) => void;
  onProfilePreparationDiagnostic?: (
    diagnostic: ChatGptProfilePreparationDiagnostic,
  ) => void;
  // Candidate source profile. Production composition must opt in only after
  // native DOM qualification; callbacks alone never enable unproved selectors.
  publicOutputProfile?: "message-anchors-v1";
  // Independent session snapshot profile; it never grants Go account authority.
  accountObservationProfile?: "provider-session-v1";
  // Synthetic settled units require a separately selected loopback fixture.
  physicalContentProfile?: PhysicalPageContentProfile;
  taskTimeoutMs?: number;
  taskPollMs?: number;
  // Waits between task polls. Defaults to a real timer; tests drive it with a
  // fake clock so no ordering depends on host load.
  taskPollDelay?: (ms: number) => Promise<void>;
  // Reported exactly once per `openForSignIn` call, when its window closes
  // (native close, the in-page "Return to Farol" control, or programmatic
  // shutdown) — never while it stays open, so a caller cannot race the
  // owner's own manual "Check connection".
  onSignInOutcome?: (
    status: ChatGptSignInStatus,
    diagnostic: ChatGptSignInOutcomeDiagnostic,
  ) => void;
  // Content-free diagnostics for the sign-in surface only (see
  // `ChatGptSignInBlockedDiagnostic`): never a body, a query string, or a
  // full URL.
  onSignInBlocked?: (diagnostic: ChatGptSignInBlockedDiagnostic) => void;
  // Dev-only, content-free page-read diagnostics; never sign-in evidence.
  onSignInStatusDiagnostic?: (
    value: Readonly<{
      reason:
        "admission" | "document-not-current" | "unconfirmed" | "exception";
      opening: boolean;
      taskInFlight: boolean;
      loading: boolean;
      pageState: ChatGptPageObservation["state"] | null;
    }>,
  ) => void;
}>;

/** Refuses options no route can be built from. */
export function checkRouteOptions(options: ChatGptRouteOptions): void {
  if (
    !allowedChatGptPageUrl(options.homeUrl, options.e2eOrigin) ||
    !allowedChatGptPageUrl(options.initialUrl, options.e2eOrigin) ||
    (options.e2eOrigin !== null &&
      (new URL(options.initialUrl).origin !== options.e2eOrigin ||
        new URL(options.homeUrl).origin !== options.e2eOrigin))
  ) {
    throw new Error("CHATGPT_INITIAL_URL_INVALID");
  }
  if (
    options.requiredAppName !== undefined &&
    !/^[A-Za-z0-9][A-Za-z0-9 ._-]{0,63}$/u.test(options.requiredAppName)
  ) {
    throw new Error("CHATGPT_REQUIRED_APP_NAME_INVALID");
  }
}

/** A protected surface: the owner's own messages must name the app too. */
export function protectsManualMessages(options: ChatGptRouteOptions): boolean {
  return options.requireAppForManualMessages === true;
}

export function routePartition(
  options: ChatGptRouteOptions,
): NonNullable<ChatGptRouteOptions["partition"]> {
  return options.partition ?? CHATGPT_PARTITION;
}

/** What every ChatGPT page, a popup's included, may do. */
export function remoteWebPreferences(
  options: ChatGptRouteOptions,
): WebPreferences {
  return {
    partition: routePartition(options),
    sandbox: true,
    contextIsolation: true,
    nodeIntegration: false,
    webSecurity: true,
    allowRunningInsecureContent: false,
    webviewTag: false,
    spellcheck: true,
  };
}
