import { describe, expect, it, vi } from "vitest";
import { channels } from "../../../src/pkg/ipc/channels";
import { configurationNotice } from "./notify";

describe("configuration notice", () => {
  it("sends only to a window that exists and is not destroyed", () => {
    const send = vi.fn();
    let destroyed = false;
    let window: unknown = null;
    const notify = configurationNotice(() => window as never);
    notify();
    window = { isDestroyed: () => destroyed, webContents: { send } };
    notify();
    destroyed = true;
    notify();
    expect(send.mock.calls).toEqual([[channels.configurationChanged]]);
  });
});
