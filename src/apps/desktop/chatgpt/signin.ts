import {
  createBoundedSignInObservation,
  unreadSignInOutcome,
  type ChatGptSignInBlockedDiagnostic,
  type ChatGptSignInOutcomeDiagnostic,
  type SignInObservation,
  type SignInRead,
} from "../../../../apps/desktop/chat/signin";
import { routeTitle } from "../../../../apps/desktop/chat/conversation";
import {
  decideSignInExit,
  decideSignInReturn,
  shouldReportUnopenedSignIn,
  signInReturnStillCurrent,
  signInStatusFromObservation,
} from "../../../../apps/desktop/chat/open";
import type { LiveRoute } from "./live";
import type { ChatGptSignInStatus } from "./options";
import { signInBannerRemovalScript } from "./scripts";
import type { ChatGptOpenResult } from "./surface";

// The sign-in close read is bounded by the real clock and a real timer.
const boundedSignInObservation = createBoundedSignInObservation({
  now: () => Date.now(),
  after: (callback, ms) => {
    setTimeout(callback, ms);
  },
});

// All ChatGPT routes share one Electron session (CHATGPT_PARTITION), so its
// permission handler is hardened once, by whichever route opens first (see
// `hardenRouteSession`'s WeakSet guard) and would stay bound to that first
// route forever. This ambient pointer is read at request time instead, so a
// permission denial is always attributed to whichever route is currently acting
// as the sign-in surface, if any.
let activeSignIn: SignIn | null = null;

/** Tells the sign-in under way, if any, what the session has just denied. */
export function reportPermissionDenied(permission: string): void {
  activeSignIn?.blocked({ kind: "permission-denied", permission });
}

export type SignInPorts = Readonly<{
  live: LiveRoute;
  // Whether the route is acting as the sign-in surface; the route keeps it.
  mode: () => boolean;
  setMode: (mode: boolean) => void;
  setTitle: (title: string) => void;
  // A diagnostic page snapshot. `observe()` adds current identity and order
  // checks; a pre-close diagnostic is never Send authority.
  readPage: () => Promise<SignInRead>;
}>;

export type SignIn = Readonly<{
  begin: (title: string) => number;
  opened: (attempt: number, status: ChatGptOpenResult["status"]) => void;
  // Ends the mode without a word: the caller reports, or nobody has to.
  drop: () => void;
  exit: () => void;
  blocked: (diagnostic: ChatGptSignInBlockedDiagnostic) => void;
  // The owner's "Return to Farol".
  requestReturn: () => void;
  // The route's window is about to close, and then has closed.
  closing: () => void;
  closed: () => void;
  // Under way and not yet reported.
  pending: () => boolean;
}>;

/** The sign-in attempts of one route, each with one truthful outcome. */
export function createSignIn(ports: SignInPorts): SignIn {
  const { live } = ports;
  const { options } = live;
  let latestAttempt = 0;
  let reported = false;
  let observation: Promise<SignInObservation> | null = null;

  const report = (
    status: ChatGptSignInStatus,
    diagnostic: ChatGptSignInOutcomeDiagnostic,
  ): void => {
    if (reported) return;
    reported = true;
    options.onSignInOutcome?.(status, diagnostic);
  };

  const signIn: SignIn = {
    begin: (title) => {
      const attempt = ++latestAttempt;
      observation = null;
      ports.setTitle(title);
      ports.setMode(true);
      reported = false;
      activeSignIn = signIn;
      return attempt;
    },
    opened: (attempt, status) => {
      // No window opened, so no page was ever read: the owner's own action is
      // what produced this outcome, and there is nothing to time.
      if (shouldReportUnopenedSignIn(attempt, latestAttempt, status))
        report("unknown", unreadSignInOutcome("return"));
    },
    drop: () => {
      ports.setMode(false);
      if (activeSignIn === signIn) activeSignIn = null;
    },
    exit: () => {
      const plan = decideSignInExit(ports.mode(), activeSignIn === signIn);
      if (!plan.exit) return;
      ports.setMode(false);
      if (plan.releaseActive) activeSignIn = null;
      ports.setTitle(routeTitle(options.title));
      const candidate = live.surface();
      if (candidate && !candidate.isDestroyed()) {
        void candidate.webContents
          .executeJavaScript(signInBannerRemovalScript(), true)
          .catch(() => undefined);
      }
    },
    blocked: (diagnostic) => {
      if (!ports.mode()) return;
      options.onSignInBlocked?.(diagnostic);
    },
    requestReturn: () => {
      const candidate = live.surface();
      // Defensive only: the console-message handler that calls this has already
      // proven the route owns a live window (`owns`). A sign-in attempt that
      // never got a window reports its own outcome in `opened`, with the
      // `no-window` reason.
      if (!candidate || candidate.isDestroyed()) return;
      const attempt = latestAttempt;
      const close = () => {
        if (attempt !== latestAttempt || candidate.isDestroyed()) return;
        if (candidate.close) candidate.close();
        else candidate.destroy();
      };
      const plan = decideSignInReturn(ports.mode(), candidate.kind);
      if (plan === "close") {
        close();
        return;
      }
      // Return is Farol's own control, so the page is read while it is still
      // open and the window closes afterwards. A read begun inside the close
      // itself races the teardown and usually ends as "unknown".
      observation ??= boundedSignInObservation(ports.readPage(), "return");
      if (plan !== "exit-after-read") {
        // A repeated Return joins the read the first one started instead of
        // closing at once: closing now would tear the page down under that read
        // and turn an answer the page was about to give into "unknown". The
        // close is idempotent, so however many clicks join, it happens once.
        void observation.then(close, close);
        return;
      }
      void observation.then((read) => {
        if (
          !signInReturnStillCurrent({
            attempt,
            latestAttempt,
            signInMode: ports.mode(),
            sameSurface: live.surface() === candidate,
          })
        )
          return;
        observation = null;
        // The shell owns visibility. A bounded return read can settle after
        // explicit navigation has already revealed this retained document again.
        // Retain failed documents too; only an explicit retry may replace one.
        signIn.exit();
        report(
          signInStatusFromObservation(read.observation?.state),
          read.diagnostic,
        );
      });
    },
    closing: () => {
      // The page is still alive here (this fires before teardown); a
      // `destroy()` skips it entirely, which is exactly why `requestReturn`
      // prefers a real `close()`. Reading it now is the only way to report a
      // truthful status rather than "unknown".
      if (ports.mode())
        observation ??= boundedSignInObservation(ports.readPage(), "closing");
    },
    closed: () => {
      if (!ports.mode()) return;
      const attempt = latestAttempt;
      const pending = observation;
      observation = null;
      signIn.drop();
      void (async () => {
        let status: ChatGptSignInStatus = "unknown";
        // No read at all (a `destroy()` that skipped the closing turn) is
        // itself the explanation, and never a claim about the page.
        let diagnostic = unreadSignInOutcome("closing");
        try {
          // Every read taken around closing is bounded (see
          // boundedSignInObservation); a null observation means it did not
          // answer, and its diagnostic says which bound won.
          if (pending) {
            const read = await pending;
            diagnostic = read.diagnostic;
            status = signInStatusFromObservation(read.observation?.state);
          }
        } catch {
          // Stays "unknown" — a page that could not be read is not the same
          // claim as a page that was read and found signed out.
        }
        if (attempt === latestAttempt) report(status, diagnostic);
      })();
    },
    pending: () => ports.mode() && !reported,
  };
  return signIn;
}
