import { EventEmitter } from "node:events";
import { describe, expect, it, vi } from "vitest";

vi.mock("electron", () => ({
  BrowserWindow: class {},
  session: { fromPartition: () => ({}) },
}));

import type { LiveRoute } from "./live";
import { openRouteWindow, type OpeningPorts } from "./opening";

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

function opening(load: () => Promise<void>, reveal = true) {
  const steps: string[] = [];
  const step = (name: string) => () => void steps.push(name);
  const webContents = Object.assign(new EventEmitter(), {
    getURL: () => HOME,
    isDestroyed: () => false,
  });
  const candidate = {
    kind: "embedded",
    webContents,
    isDestroyed: () => false,
    loadURL: (url: string) => (steps.push(`load ${url}`), load()),
    hide: step("hide"),
    reveal: step("reveal"),
    focus: step("focus"),
    onPageTitleUpdated: () => {},
    onClosing: () => {},
    onClosed: () => {},
  };
  const ports = {
    live: liveRoute(
      { surface: () => candidate },
      { surfaceFactory: () => candidate },
    ),
    entryUrl: () => HOME,
    title: () => "ChatGPT",
    useSession: step("session"),
    adopt: step("adopt"),
    awaitStep: (_: unknown, work: Promise<unknown>) => work,
    opened: step("opened"),
    failed: step("failed"),
  } as unknown as OpeningPorts;
  return { steps, result: openRouteWindow(ports, reveal) };
}

describe("opening the route's window", () => {
  it("adopts the surface before it shows or loads anything", async () => {
    const h = opening(async () => {});
    await expect(h.result).resolves.toEqual({ status: "opened" });
    expect(h.steps).toEqual([
      ...["session", "adopt", "reveal", "focus"],
      ...[`load ${HOME}`, "opened"],
    ]);
  });

  it("stays hidden when nobody asked to see it", async () => {
    const h = opening(async () => {}, false);
    await h.result;
    expect(h.steps).toEqual(["session", "adopt", `load ${HOME}`, "opened"]);
  });

  it("answers a load that throws as unreachable", async () => {
    const h = opening(async () => Promise.reject(new Error("net")));
    await expect(h.result).resolves.toEqual({ status: "unreachable" });
    expect(h.steps).toContain("failed");
    expect(h.steps).not.toContain("opened");
  });
});
