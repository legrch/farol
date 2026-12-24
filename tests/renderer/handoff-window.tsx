import { StrictMode, act } from "react";
import { createRoot } from "react-dom/client";
import { vi } from "vitest";
import {
  noHandoff,
  runHandoffCommand,
} from "../../apps/desktop/window/handoff";
import type { HandoffPort } from "../../apps/desktop/window/handoff";
import type { Destination } from "../../src/ui/renderer/contract";
import { WindowController } from "../../src/ui/renderer/controller";
import { Services } from "../../src/ui/renderer/services";
import { Shell } from "../../src/ui/renderer/shell";
import { bootstrap, fixture } from "./fixture";
import { readySettings, workspaceId } from "./setup-fixture";

// The whole window over the main process's own command runner.
(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;

// jsdom has no modal dialogs.
HTMLDialogElement.prototype.showModal = function () {
  this.open = true;
};
HTMLDialogElement.prototype.close = function () {
  this.open = false;
};

export const folders = { area: "setup", setupStep: "folders" } as const;
export const activity = { area: "activity" } as const;
export const connection = { area: "setup", setupStep: "connection" } as const;

export const cleanups: (() => Promise<void>)[] = [];
export async function cleanup(): Promise<void> {
  for (const done of cleanups.splice(0)) await done();
  document.body.replaceChildren();
  localStorage.clear();
}

export async function handoffWindow({
  port = null,
  access = "write",
  send,
}: {
  port?: HandoffPort | null;
  access?: "read" | "write";
  send?: (command: unknown) => Promise<unknown>;
} = {}) {
  const f = fixture();
  const value = readySettings(true);
  value.setup.journey.dismissed = true;
  value.computer.workspaces[0]!.access = access;
  const payload = (engine: "running" | "stopped") => ({
    ...bootstrap(),
    engine,
    engineRestarts: 0,
    configuration: { status: "ready" as const, settings: value },
  });
  vi.mocked(f.api.bootstrap).mockResolvedValue(payload("running"));
  const handoff = vi.fn(
    send ??
      ((command: unknown) =>
        runHandoffCommand(port ? () => port : noHandoff, () => true, command)),
  );
  const c = new WindowController({ ...f.api, handoff });
  await c.start();
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  await act(async () =>
    root.render(
      <StrictMode>
        <Services value={c}>
          <Shell />
        </Services>
      </StrictMode>,
    ),
  );
  cleanups.push(async () => {
    await act(async () => root.unmount());
    c.dispose();
  });
  const main = () => host.querySelector("main")!;
  const button = (name: string) =>
    [...host.querySelectorAll("button")].find(
      (item) => item.textContent === name,
    );
  return {
    c,
    host,
    handoff,
    main,
    button,
    go: (place: Partial<Destination>) => act(async () => c.navigate(place)),
    press: (name: string) => act(async () => button(name)!.click()),
    /** The folder's control. */
    switch_: () =>
      host.querySelector<HTMLInputElement>(".handoff-switch input"),
    rows: () =>
      [...host.querySelectorAll(".handoff-tasks li")].map(
        (row) => row.textContent ?? "",
      ),
    stopEngine: async () => {
      vi.mocked(f.api.bootstrap).mockResolvedValue(payload("stopped"));
      await act(async () => {
        await c.refresh();
      });
    },
  };
}
export { workspaceId };
