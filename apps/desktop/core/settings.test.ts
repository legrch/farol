import { describe, expect, it, vi } from "vitest";
import {
  connectGoSettings,
  type SettingsCore,
  type SettingsOwner,
  type SettingsWindow,
} from "./settings";

function harness() {
  let announced: (() => void) | undefined;
  const owner = {
    attachDocuments: vi.fn((_link: unknown, changed?: () => void) => {
      announced = changed;
    }),
  };
  const documents = {};
  const core = { documents };
  const send = vi.fn();
  const win = { isDestroyed: () => false, webContents: { send } };
  const state = {
    configuration: owner as unknown as SettingsOwner | null,
    core: core as unknown as SettingsCore | null,
    window: win as SettingsWindow | null,
    closed: false,
  };
  connectGoSettings({
    configuration: () => state.configuration,
    core: () => state.core,
    window: () => state.window,
    admissionClosed: () => state.closed,
    configurationChanged: "configuration:changed",
  });
  return { owner, documents, send, state, announced: () => announced!() };
}

describe("go settings boundary", () => {
  it("attaches the core's document to the settings owner", () => {
    const h = harness();
    expect(h.owner.attachDocuments).toHaveBeenCalledExactlyOnceWith(
      h.documents,
      expect.any(Function),
    );
  });

  it("tells the renderer of a write Go made while everything is current", () => {
    const h = harness();
    h.announced();
    expect(h.send).toHaveBeenCalledExactlyOnceWith("configuration:changed");
  });

  it.each([
    [
      "admission closed",
      (s: ReturnType<typeof harness>) => (s.state.closed = true),
    ],
    [
      "configuration replaced",
      (s: ReturnType<typeof harness>) =>
        (s.state.configuration = {} as SettingsOwner),
    ],
    [
      "core replaced",
      (s: ReturnType<typeof harness>) => (s.state.core = {} as SettingsCore),
    ],
    ["window gone", (s: ReturnType<typeof harness>) => (s.state.window = null)],
    [
      "window destroyed",
      (s: ReturnType<typeof harness>) =>
        (s.state.window = {
          isDestroyed: () => true,
          webContents: { send: s.send },
        }),
    ],
  ])("stays silent when %s", (_name, change) => {
    const h = harness();
    change(h);
    h.announced();
    expect(h.send).not.toHaveBeenCalled();
  });

  it("never lets a failed renderer delivery reach the wait", () => {
    const h = harness();
    h.send.mockImplementation(() => {
      throw new Error("destroyed");
    });
    expect(() => h.announced()).not.toThrow();
  });
});
