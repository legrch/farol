// The embedded page that ChatGPT is shown in: where it is, its own history and
// what main says above it. What the host reports of it moves no destination.
import {
  BrowserHistoryReplySchema,
  BrowserHistoryStateSchema,
  BrowserRouteStatusSchema,
  PageNoticeSchema,
} from "../../../../src/pkg/ipc/runtime";
import {
  ProductConfigurationResultSchema,
  type ProductConfigurationCommand,
} from "../../../../src/pkg/product-settings/contract";
import type { Intent } from "../contract/intent";
import type { PreloadApi } from "../contract/preload";
import type { WindowSnapshot } from "../contract/snapshot";
import type { Change } from "../kit/change";
import type { SignIn } from "../chat/session/observation";
import {
  browserPresentationDue,
  presentBrowserEarly,
  presentBrowserReply,
} from "./present";

export type BrowserPorts = Readonly<{
  api: Pick<PreloadApi, "browserHistory" | "configure" | "pageNotice">;
  snapshot: () => WindowSnapshot;
  patch: (change: Change) => void;
  disposed: () => boolean;
  booting: () => boolean;
  /** Sends one presentation under the window's latch. */
  send: (
    key: string,
    payload: unknown,
    run: () => Promise<Intent>,
    manner: { presentation: true },
  ) => Promise<Intent>;
  configure: (
    command: ProductConfigurationCommand,
    intention: string,
  ) => Promise<Intent>;
  navigationRevision: () => number;
  signin: Pick<
    SignIn,
    "resetReads" | "invalidate" | "observe" | "scheduleReads"
  >;
}>;

export type Browser = Readonly<{
  /** What fences an older read of the page's route, and of its history. */
  routeRevision: () => number;
  historyRevision: () => number;
  adoptRoute: (value: unknown) => void;
  adoptHistory: (value: unknown) => void;
  /** Shows the page, once: the owner asked for it. */
  present: () => Promise<Intent>;
  /** Shows it where the window has just gone to it and it has to be. */
  presentOnNavigation: () => void;
  /**
   * Steps the page's own history; `unhandled` where it had no step to take.
   * False where the window shows no page, and nothing was asked.
   */
  travel: (direction: -1 | 1, unhandled: () => void) => boolean;
  adoptNotice: (value: unknown) => void;
  readNotice: () => void;
  answerNotice: (action: "open" | "again" | "dismiss", id: number) => void;
}>;

export function createBrowser(ports: BrowserPorts): Browser {
  const intention = "settings:chatgpt.present-browser:";
  const command = { kind: "chatgpt.present-browser" } as const;
  let routeRevision = 0;
  let historyRevision = 0;

  function adoptNotice(value: unknown): void {
    const parsed = PageNoticeSchema.nullable().safeParse(value);
    if (parsed.success && !ports.disposed())
      ports.patch({ pageNotice: parsed.data });
  }

  return {
    routeRevision: () => routeRevision,
    historyRevision: () => historyRevision,
    adoptRoute(value) {
      const parsed = BrowserRouteStatusSchema.safeParse(value);
      if (
        !parsed.success ||
        parsed.data.state !== "loaded" ||
        ports.snapshot().route !== "loaded"
      )
        ports.signin.resetReads();
      ports.signin.invalidate();
      if (!parsed.success) return;
      routeRevision++;
      ports.patch({ route: parsed.data.state });
      // Page load retires the old sample. Read the newly loaded document
      // while this step is open; the event itself is never sign-in proof.
      if (parsed.data.state === "loaded") {
        ports.signin.observe();
        ports.signin.scheduleReads();
      }
    },
    adoptHistory(value) {
      const parsed = BrowserHistoryStateSchema.safeParse(value);
      if (
        parsed.success &&
        parsed.data.taskId === ports.snapshot().destination.taskId
      ) {
        historyRevision++;
        ports.patch({ browserHistory: parsed.data });
      }
    },
    present: () =>
      ports.send(
        intention,
        command,
        async () =>
          presentBrowserEarly(ports.snapshot(), intention) ??
          presentBrowserReply(
            intention,
            ProductConfigurationResultSchema.safeParse(
              await ports.api.configure(command),
            ),
          ),
        { presentation: true },
      ),
    presentOnNavigation() {
      if (
        !browserPresentationDue(
          ports.snapshot(),
          ports.disposed(),
          ports.booting(),
        )
      )
        return;
      // Loading is not absence: only the host may decide whether open() needs
      // to create a surface, join an open, or retain the existing document.
      void ports.configure(command, intention);
    },
    travel(direction, unhandled) {
      const { destination } = ports.snapshot();
      if (destination.area !== "chatgpt" || !ports.api.browserHistory)
        return false;
      const revision = ports.navigationRevision();
      const asked = historyRevision;
      void ports.api
        .browserHistory({ taskId: destination.taskId, direction })
        .then((value) => {
          if (
            ports.disposed() ||
            revision !== ports.navigationRevision() ||
            ports.snapshot().destination !== destination
          )
            return;
          const result = BrowserHistoryReplySchema.safeParse(value);
          if (!result.success) return;
          if (
            result.data.taskId === destination.taskId &&
            historyRevision === asked
          )
            ports.patch({ browserHistory: result.data });
          if (!result.data.handled) unhandled();
        })
        .catch(() => {
          // An uncertain native navigation never triggers a second navigation.
        });
      return true;
    },
    adoptNotice,
    readNotice() {
      void ports.api
        .pageNotice?.({ action: "read" })
        .then(adoptNotice)
        .catch(() => {});
    },
    answerNotice(action, id) {
      void ports.api.pageNotice?.({ action, id }).catch(() => {});
    },
  };
}
