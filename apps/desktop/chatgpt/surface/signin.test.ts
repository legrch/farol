import { expect, it, vi } from "vitest";
import type { LiveRoute } from "./live";
import { createSignIn, reportPermissionDenied } from "./signin";

const HOME = "https://chatgpt.com/";
const liveRoute = (over: object = {}, options: object = {}) =>
  ({
    options: {
      homeUrl: HOME,
      initialUrl: HOME,
      e2eOrigin: null,
      parent: () => null,
      ...options,
    },
    surface: () => null,
    owns: () => true,
    loaded: () => true,
    loadFailed: () => false,
    awaitingCommit: () => false,
    documentGeneration: () => 1,
    physicalGeneration: () => 1,
    disposing: () => false,
    ...over,
  }) as unknown as LiveRoute;

function signingIn() {
  let mode = false;
  const outcome = vi.fn();
  const blocked = vi.fn();
  const signIn = createSignIn({
    live: liveRoute({}, { onSignInOutcome: outcome, onSignInBlocked: blocked }),
    mode: () => mode,
    setMode: (next) => (mode = next),
    setTitle: () => {},
    readPage: async () => ({}) as never,
  });
  return { signIn, outcome, blocked, mode: () => mode };
}

it("reports one outcome for an attempt that got no window", () => {
  const h = signingIn();
  const attempt = h.signIn.begin("Sign in");
  expect(h.signIn.pending()).toBe(true);
  h.signIn.opened(attempt, "unreachable");
  h.signIn.opened(attempt, "unreachable");
  expect(h.outcome).toHaveBeenCalledOnce();
  expect(h.outcome.mock.calls[0]![0]).toBe("unknown");
  expect(h.signIn.pending()).toBe(false);
});

it("says nothing for an attempt a later one has replaced", () => {
  const h = signingIn();
  const first = h.signIn.begin("Sign in");
  h.signIn.begin("Sign in");
  h.signIn.opened(first, "unreachable");
  expect(h.outcome).not.toHaveBeenCalled();
});

it("tells a denied permission to the route that is signing in, if any", () => {
  const earlier = signingIn();
  const current = signingIn();
  earlier.signIn.begin("Sign in");
  current.signIn.begin("Sign in");
  reportPermissionDenied("geolocation");
  expect(earlier.blocked).not.toHaveBeenCalled();
  expect(current.blocked).toHaveBeenCalledExactlyOnceWith({
    kind: "permission-denied",
    permission: "geolocation",
  });
  current.signIn.exit();
  expect(current.mode()).toBe(false);
  reportPermissionDenied("geolocation");
  expect(current.blocked).toHaveBeenCalledOnce();
});
