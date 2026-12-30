import { describe, expect, it, vi } from "vitest";
import type { RendererFacade } from "../../contract/facade";
import { refresh } from "./refresh";

const window_ = () =>
  ({
    refresh: vi.fn(async () => undefined),
    refreshSignInStatus: vi.fn(),
    configure: vi.fn(),
  }) as unknown as RendererFacade;

describe("refresh", () => {
  it.each([undefined, "attachment"] as const)(
    "reads and does nothing more on %s",
    async (step) => {
      const facade = window_();
      await refresh(facade, step);
      expect(facade.refresh).toHaveBeenCalledOnce();
      expect(facade.refreshSignInStatus).not.toHaveBeenCalled();
      expect(facade.configure).not.toHaveBeenCalled();
    },
  );
  it("reads the sign-in status on its step", async () => {
    const facade = window_();
    await refresh(facade, "signin");
    expect(facade.refreshSignInStatus).toHaveBeenCalledOnce();
  });
});
