import { expect, it, vi } from "vitest";
import type { LiveRoute } from "./live";
import type { ChatGptOpenResult } from "./surface";
import { SurfaceAccess } from "./access";

const homeUrl = "https://chatgpt.com/";
const live: LiveRoute = {
  options: {
    homeUrl,
    initialUrl: homeUrl,
    e2eOrigin: null,
    parent: () => null,
  },
  surface: () => null,
  owns: () => false,
  loaded: () => false,
  loadFailed: () => false,
  awaitingCommit: () => false,
  documentGeneration: () => 1,
  physicalGeneration: () => 1,
  disposing: () => false,
};
it("shares an outstanding preload and releases it after failure", async () => {
  let opening: Promise<ChatGptOpenResult> | null = null;
  const openRouteWindow = vi.fn(async (_reveal?: boolean) => ({
    status: "unreachable" as const,
  }));
  const access = new SurfaceAccess(live, {
    opening: () => opening,
    setOpening: (value) => {
      opening = value;
    },
    taskInFlight: () => false,
    updateAdmitted: () => false,
    document: { publish: vi.fn(), blockUnsafe: vi.fn() },
    openRouteWindow,
  });
  const first = access.preload();
  const second = access.preload();
  expect(openRouteWindow).toHaveBeenCalledExactlyOnceWith(false);
  expect(await first).toEqual({ status: "unreachable" });
  expect(await second).toEqual({ status: "unreachable" });
  expect(opening).toBeNull();
});
