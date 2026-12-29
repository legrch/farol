import { describe, expect, it, vi } from "vitest";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import type { Receipts } from "../admission/permitted";
import { refresh, type RefreshPage } from "./refresh";

function page(setupStep: RefreshPage["setupStep"]) {
  const snapshot = {
    destination: { area: "setup", setupStep },
    intents: {},
  } as unknown as WindowSnapshot;
  const facade = {
    getSnapshot: () => snapshot,
    refresh: vi.fn(async () => undefined),
    refreshSignInStatus: vi.fn(),
  } as unknown as RendererFacade;
  const port = {
    facade,
    feedback: { changed: vi.fn() } as unknown as Receipts,
    setupStep,
    superseded: () => false,
    allowed: vi.fn(() => true),
    run: vi.fn(async () => null),
  };
  return port;
}

describe("refresh", () => {
  it("reads and does nothing more for a settings page", async () => {
    const port = page(undefined);
    expect(await refresh(port)).toBeNull();
    expect(port.facade.refresh).toHaveBeenCalledOnce();
    expect(port.run).not.toHaveBeenCalled();
  });
  it("reads the sign-in status on its step", async () => {
    const port = page("signin");
    await refresh(port);
    expect(port.facade.refreshSignInStatus).toHaveBeenCalledOnce();
    expect(port.run).not.toHaveBeenCalled();
  });
  it("reads the attachment receipt on its step, where allowed", async () => {
    const port = page("attachment");
    await refresh(port);
    expect(port.run).toHaveBeenCalledExactlyOnceWith({
      kind: "connector.check-attachment",
    });
    port.allowed.mockReturnValue(false);
    await refresh(port);
    expect(port.run).toHaveBeenCalledOnce();
  });
});
