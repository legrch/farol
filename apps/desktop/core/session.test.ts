import { expect, it, vi } from "vitest";
import type { Client } from "../bridge/client.ts";
import { DesktopGoCore } from "./session.ts";

it("withdraws session access synchronously while the updater is still draining", async () => {
  const client = {
    verifiedContext: {
      profileId: "00000000-0000-4000-8000-00000000000a",
      backendGeneration: "backend-one",
    },
    close: vi.fn(async () => {}),
  } as unknown as Client;
  const core = new DesktopGoCore(client, () => {
    throw new Error("unexpected settings read");
  });
  expect(core.backendAvailable).toBe(true);
  expect(core.historyContext).toBe(client.verifiedContext);
  const closing = core.close();
  expect(core.backendAvailable).toBe(false);
  expect(core.historyContext).toBeNull();
  expect(() => core.readonlyTask).toThrow("host_readonly_task_unavailable");
  expect(client.close).not.toHaveBeenCalled();
  await closing;
  expect(client.close).toHaveBeenCalledOnce();
});
