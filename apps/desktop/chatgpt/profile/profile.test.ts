import { expect, it, vi } from "vitest";
import { ROUTE_OPEN_DEADLINE_MS } from "../navigation/open";
import { monotonicNow } from "../clock";
import type { LiveRoute } from "../surface/live";
import { profilePorts } from "./profile";
import type { ChatGptRouteSurface } from "../surface/surface";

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

const candidate = {
  isDestroyed: () => false,
  webContents: { getURL: () => HOME },
} as unknown as ChatGptRouteSurface;

function ports(live: LiveRoute) {
  const runScript = vi.fn(async () => null);
  const navigate = vi.fn(
    async (_: ChatGptRouteSurface, _url: string, _deadline: number) => {},
  );
  const route = { observationGeneration: () => 3, runScript, navigate };
  return {
    runScript,
    navigate,
    ports: profilePorts(live, route, candidate, 3),
  };
}

it("reads the route live, not as it was when the preparation began", () => {
  let surface: ChatGptRouteSurface | null = candidate;
  const h = ports(liveRoute({ surface: () => surface }));
  expect(h.ports.snapshot().surfaceCurrent).toBe(true);
  surface = null;
  expect(h.ports.snapshot().surfaceCurrent).toBe(false);
});

it("fences each script with the turn's generation", async () => {
  const h = ports(liveRoute());
  await h.ports.execute("script", false, 10);
  expect(h.runScript).toHaveBeenCalledWith(
    candidate.webContents,
    "script",
    false,
    10,
    3,
  );
});

it("gives one navigation no more than the time of one opening", async () => {
  const h = ports(liveRoute());
  await h.ports.navigate(HOME, Infinity);
  await h.ports.navigate(HOME, 5);
  const [long, short] = h.navigate.mock.calls.map((call) => call[2]);
  expect(long).toBeLessThanOrEqual(monotonicNow() + ROUTE_OPEN_DEADLINE_MS);
  expect(short).toBe(5);
});
