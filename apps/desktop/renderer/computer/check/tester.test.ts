import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, expect, it, vi } from "vitest";
import { published } from "../../../../../tests/fixtures/steps";
import { fixture } from "../../../../../tests/renderer/fixture";
import { readySettings } from "../../../../../tests/renderer/setup-fixture";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { WindowController } from "../../window/controller";
import { runExplicitConnectionTest } from "./ping";
import { useConnectionTest } from "./tester";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
const cleanups: (() => Promise<void>)[] = [];
afterEach(async () => {
  for (const cleanup of cleanups.splice(0)) await cleanup();
});

it("follows the window's test, and withdraws a success with its connection", async () => {
  const settings = readySettings(true);
  settings.setup.journey.dismissed = true;
  settings.connectors.secureMcp.chatgptApp = {
    name: "Farol",
    tunnelId: settings.connectors.secureMcp.tunnelId!,
    connectorGeneration: settings.connectors.secureMcp.generation,
  };
  const controller = new WindowController(fixture().api);
  await controller.start();
  cleanups.push(async () => controller.dispose());
  let snapshot: WindowSnapshot = {
    ...controller.getSnapshot(),
    configuration: published(settings),
  };
  const facade = {
    getSnapshot: () => snapshot,
    configure: vi.fn<RendererFacade["configure"]>(async (_command, id) => ({
      id,
      state: "applied",
      code: null,
    })),
    navigate: vi.fn(),
  } as unknown as RendererFacade;
  let seen!: ReturnType<typeof useConnectionTest>;
  function Probe() {
    seen = useConnectionTest(facade);
    return null;
  }
  const root = createRoot(document.createElement("div"));
  cleanups.push(async () => act(async () => root.unmount()));
  const render = () => act(async () => root.render(createElement(Probe)));
  await render();
  expect(seen).toMatchObject({
    busy: false,
    message: "",
  });
  await act(async () => void (await runExplicitConnectionTest(facade)));
  expect(seen.message).toBe("Sent. Look at the answer in ChatGPT.");
  const next = structuredClone(settings);
  next.computer.generation += 1;
  snapshot = { ...snapshot, configuration: published(next) };
  await render();
  expect(seen.message).toBe("");
});
