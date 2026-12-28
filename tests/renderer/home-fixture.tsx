// A mounted Home over a real controller, for the tests beside its cards.
import { StrictMode, act, useSyncExternalStore } from "react";
import { createRoot } from "react-dom/client";
import { expect, vi } from "vitest";
import { Home } from "../../apps/desktop/renderer/pages/homepage/home";
import { WindowController } from "../../apps/desktop/renderer/window/controller";
import type { ActivityEntry } from "../../apps/desktop/renderer/computer/activity/entry";
import type { WindowSnapshot } from "../../apps/desktop/renderer/contract/snapshot";
import { bootstrap, fixture } from "./fixture";
import { readySettings } from "./setup-fixture";
import { unavailableConnectionStatus } from "../../apps/desktop/ipc/computer/status";

const mounted: (() => Promise<void>)[] = [];
/** Takes down what `mount` put up; each test file calls it after each test. */
export async function unmount() {
  for (const cleanup of mounted.splice(0)) await cleanup();
  document.body.replaceChildren();
}
export function working(): Partial<WindowSnapshot> {
  const buildId = bootstrap().build.buildId;
  const settings = readySettings(true);
  settings.setup.journey.dismissed = true;
  return {
    configuration: { status: "ready", settings },
    connectionStatus: {
      ...unavailableConnectionStatus,
      revision: 1,
      state: "recent_transport",
      validUntilMillis: Date.now() + 30_000,
      attention: false,
    },
    signInObservation: {
      observationId: "fixture",
      buildId,
      counter: 1,
      pending: false,
      state: "authenticated",
      binding: { documentGeneration: 0, sequence: 1 },
    },
    setupSignInCheck: {
      buildId,
      binding: { documentGeneration: 0, sequence: 1 },
    },
  };
}
export const event = (id: string, at: number): ActivityEntry => ({
  id,
  at,
  taskId: "task-1",
  turnId: "task-1",
  generation: 1,
  label: `Event ${id}`,
  kind: "task.phase",
  phase: "completed",
  operation: null,
  code: null,
});
export async function mount(
  initial: Partial<WindowSnapshot> = {},
  selfTest = vi.fn(async () => undefined),
) {
  const f = fixture();
  const c = new WindowController({ ...f.api, selfTest });
  await c.start();
  let patch = initial;
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  function View() {
    const value = useSyncExternalStore(c.subscribe, c.getSnapshot);
    return <Home snapshot={{ ...value, ...patch }} facade={c} />;
  }
  const render = () =>
    act(async () =>
      root.render(
        <StrictMode>
          <View />
        </StrictMode>,
      ),
    );
  await render();
  mounted.push(async () => {
    await act(async () => root.unmount());
    c.dispose();
  });
  return {
    f,
    c,
    host,
    selfTest,
    set: async (value: Partial<WindowSnapshot>) => {
      patch = value;
      await render();
    },
    click: async (label: string) => {
      const b = [...host.querySelectorAll("button")].find(
        (b) => b.textContent?.trim() === label,
      );
      expect(b, label).toBeTruthy();
      await act(async () => b!.click());
    },
  };
}
// Model the ordinary restart/update boundary: saved onboarding remains, while
// the old runtime's attachment is deliberately not current authority.
export function restoredSetup() {
  const value: Partial<WindowSnapshot> = {
    ...working(),
    connectionStatus: {
      ...unavailableConnectionStatus,
      revision: 1,
      state: "recent_transport",
      validUntilMillis: Date.now() + 30_000,
      attention: false,
    },
  };
  if (value.configuration?.status !== "ready")
    throw Error("fixture settings missing");
  const settings = value.configuration.settings;
  const connector = settings.connectors.secureMcp;
  connector.lastVerifiedAttachment = connector.attachment;
  connector.attachment = null;
  connector.challenge = null;
  connector.generation += 1;
  connector.runtime!.connectorGeneration = connector.generation;
  connector.runtime!.runtimeGeneration = "e".repeat(64);
  connector.chatgptApp!.connectorGeneration = connector.generation;
  settings.setup.connect.verified = null;
  settings.setup.connect.needsAction = "Verify the current attachment.";
  return { value, settings, connector };
}
