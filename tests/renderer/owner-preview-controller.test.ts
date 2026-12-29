import { describe, expect, it, vi } from "vitest";
import { WindowController } from "../../apps/desktop/renderer/window/controller";
import { bootstrap, fixture } from "./fixture";

describe("owner Preview renderer boundary", () => {
  it("retains its distinct environment", async () => {
    const f = fixture();
    vi.mocked(f.api.bootstrap).mockResolvedValue({
      ...bootstrap(),
      environment: "owner-preview",
    });
    const controller = new WindowController(f.api);
    try {
      await controller.start();
      const current = controller.getSnapshot();
      expect(current.status).toBe("current");
      expect(current.environment).toBe("owner-preview");
      expect(f.api.configure).not.toHaveBeenCalled();
      expect(f.api.task).not.toHaveBeenCalled();
    } finally {
      controller.dispose();
    }
  });
});
