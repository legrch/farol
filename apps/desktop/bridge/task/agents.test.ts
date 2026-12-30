import { expect, it, vi } from "vitest";
import type { Client } from "../client";
import { AgentBridge } from "./agents";
const context = { profileId: "profile", backendGeneration: "generation" };
const taskId = "t-" + "1".repeat(24);
const target = {
  taskId,
  operationId: "op",
  binding: "a".repeat(64),
  revision: "2",
};
const released = { releasedAt: "2026-12-30T12:00:00.000Z" };
function bridge(change: Record<string, unknown> = {}) {
  const request = vi.fn(
    async (
      _method: string,
      _body: unknown,
      options: { id: string; operationId?: string },
    ) => ({
      requestId: options.id,
      context,
      status: "ok",
      data: released,
      ...(options.operationId ? { operationId: options.operationId } : {}),
      ...change,
    }),
  );
  return {
    request,
    agents: new AgentBridge({
      request,
      verifiedContext: context,
    } as unknown as Client),
  };
}
it("sends the exact owner release once and checks the answer", async () => {
  const { agents, request } = bridge();
  expect(await agents.ask({ kind: "release", target })).toEqual(released);
  expect(request).toHaveBeenCalledExactlyOnceWith(
    "task.owner.release",
    target,
    expect.objectContaining({ operationId: "op" }),
  );
  for (const change of [
    { requestId: "other" },
    { operationId: "other" },
    { status: "unknown" },
    { data: {} },
    { context: { ...context, backendGeneration: "next" } },
  ]) {
    const other = bridge(change);
    expect(await other.agents.ask({ kind: "release", target })).toBeNull();
    expect(other.request).toHaveBeenCalledTimes(1);
  }
});
it("keeps the host pipe closed to arbitrary methods and supplies Stop's own ID", async () => {
  const { agents, request } = bridge({ data: { rows: [] } });
  expect(await agents.ask({ kind: "create" })).toBeNull();
  expect(request).not.toHaveBeenCalled();
  expect(await agents.ask({ kind: "list" })).toEqual({ rows: [] });
  await agents.ask({ kind: "stop", taskId, dispatchId: "live" });
  expect(request).toHaveBeenLastCalledWith(
    "task.owner.stop",
    expect.objectContaining({ taskId, dispatchId: "live" }),
    expect.objectContaining({ operationId: expect.any(String) }),
  );
});
