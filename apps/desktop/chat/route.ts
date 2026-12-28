import type { PageNoticeOwner } from "./notice";
import type { BrowserWindow } from "electron";
import type { ChatGptRouteOptions } from "../../../src/apps/desktop/chatgpt/options";
import { channels } from "../../../src/pkg/ipc/channels";

type Presentation = Partial<ChatGptRouteOptions>;

export type StartupRoutePorts = Readonly<{
  homeUrl: string;
  initialUrl: string;
  e2eOrigin: string | null;
  e2eLane: boolean;
  environment: string;
  window: () => BrowserWindow | null;
  presentation: () => Presentation;
  embedded: () => boolean;
  signInSurfaceFactory: () => NonNullable<
    ChatGptRouteOptions["surfaceFactory"]
  >;
  signInOutcome: Readonly<{ set: (value: SignInDiagnostic) => void }>;
  openGeneration: Readonly<{ take: () => number | null }>;
  recordSignInOutcome: (
    generation: number | null,
    status: SignInStatus,
  ) => unknown;
  blocked: Readonly<{ record: (value: BlockedDiagnostic) => void }>;
  applyLayout: () => void;
  notice: Pick<PageNoticeOwner, "refused" | "signInFailed" | "left">;
  writeError: (line: string) => void;
}>;

type SignInOutcome = NonNullable<ChatGptRouteOptions["onSignInOutcome"]>;
type SignInStatus = Parameters<SignInOutcome>[0];
type SignInDiagnostic = Parameters<SignInOutcome>[1];
type BlockedDiagnostic = Parameters<
  NonNullable<ChatGptRouteOptions["onSignInBlocked"]>
>[0];

/** The options of the one retained ChatGPT route startup opens. */
export function startupRouteOptions(
  ports: StartupRoutePorts,
): ChatGptRouteOptions {
  return {
    homeUrl: ports.homeUrl,
    initialUrl: ports.initialUrl,
    onNavigationHistoryChanged: (state) =>
      ports.window()?.webContents.send(channels.browserHistoryState, {
        taskId: "",
        ...state,
      }),
    e2eOrigin: ports.e2eOrigin,
    parent: () => ports.window(),
    ...ports.presentation(),
    ...(ports.embedded()
      ? { surfaceFactory: ports.signInSurfaceFactory() }
      : {}),
    ...(ports.e2eLane && ports.e2eOrigin !== null
      ? { taskTimeoutMs: 5_000, taskPollMs: 50 }
      : {}),
    onSignInOutcome: (status, diagnostic) => {
      ports.signInOutcome.set(diagnostic);
      const closing = ports.openGeneration.take();
      void ports.recordSignInOutcome(closing, status);
    },
    onAddressRefused: (url, byOwner) => ports.notice.refused(url, byOwner),
    onSignInPageFailed: () => ports.notice.signInFailed(),
    onDocumentCommitted: () => ports.notice.left(),
    onSignInBlocked: (diagnostic) => {
      ports.blocked.record(diagnostic);
    },
    ...(ports.environment === "dev"
      ? {
          onSignInStatusDiagnostic: (
            value: Readonly<{
              reason: string;
              opening: boolean;
              taskInFlight: boolean;
              loading: boolean;
              pageState: string | null;
            }>,
          ) =>
            ports.writeError(
              "FAROL_SIGN_IN_OBSERVATION:" + JSON.stringify(value),
            ),
        }
      : {}),
    onLoadStateChanged: (state) => {
      if (!ports.embedded()) return;
      // Retained document readiness survives concealment and sign-in. Current
      // layout alone decides whether its native surface is visible or focused.
      ports.applyLayout();
      ports.window()?.webContents.send(channels.browserRouteState, { state });
    },
  };
}
