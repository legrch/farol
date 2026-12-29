import { describe, expect, it, vi } from "vitest";
import type { Intent } from "../../contract/intent";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { WindowController } from "../../window/controller";
import { fixture as windowFixture } from "../../../../../tests/renderer/fixture";
import { idle, pingOwner, runExplicitConnectionTest } from "./ping";

const ready = {
  status: "current",
  runtime: "ready",
  buildId: "build",
  destination: { area: "chatgpt", taskId: "task" },

  intents: {},
  configuration: null,
} as unknown as WindowSnapshot;

function fixture(snapshot: WindowSnapshot, answer: Partial<Intent>) {
  const configure = vi.fn(async () => answer as Intent);
  const facade = {
    getSnapshot: () => snapshot,
    configure,
    navigate: vi.fn(),
  } as unknown as RendererFacade;
  return { facade, configure };
}

describe("the Ping", () => {
  it("sends nothing where the window does not allow it, and says so", async () => {
    const f = fixture({ ...ready, status: "unavailable" }, {});
    expect(await runExplicitConnectionTest(f.facade)).toEqual({
      id: "connection-test",
      state: "refused",
      code: null,
    });
    expect(f.configure).not.toHaveBeenCalled();
    expect(f.facade.navigate).not.toHaveBeenCalled();
    expect(pingOwner(f.facade).state).toEqual({
      phase: "refused",
      code: null,
      operationId: null,
    });
  });

  it("is sent by an ok answer that carries no evidence", async () => {
    const window = windowFixture();
    const controller = new WindowController(window.api);
    await controller.start();
    const f = fixture(controller.getSnapshot(), {
      state: "applied",
      code: null,
    });
    controller.dispose();
    await runExplicitConnectionTest(f.facade);
    expect(pingOwner(f.facade).state.phase).toBe("done");
  });

  it("keeps a failed bridge as unconfirmed and lets go", async () => {
    const window = windowFixture();
    const controller = new WindowController(window.api);
    await controller.start();
    const f = fixture(controller.getSnapshot(), {});
    controller.dispose();
    expect(pingOwner(f.facade).state).toBe(idle);
    f.configure.mockRejectedValueOnce(new Error("bridge"));
    expect(await runExplicitConnectionTest(f.facade)).toMatchObject({
      state: "unknown",
      code: "CONNECTION_CHECK_OUTCOME_UNKNOWN",
    });
    expect(f.configure).toHaveBeenCalledTimes(1);
    expect(pingOwner(f.facade)).toMatchObject({
      running: false,
      state: { phase: "unknown" },
    });
  });
});
