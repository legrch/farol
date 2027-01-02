import { expect, it, vi } from "vitest";
import type { Client } from "../client";
import { ClaudeBridge } from "./claude";

const context = { profileId: "profile", backendGeneration: "generation" };
const ready = {
  generation: "42",
  state: "ready",
  commands: true,
  commandsUnconfirmed: false,
};

function bridge(data: unknown, change: Record<string, unknown> = {}) {
  const client = {
    verifiedContext: context,
    request: vi.fn(
      async (_method: string, _body: unknown, options: { id: string }) => ({
        requestId: options.id,
        context,
        status: "ok",
        data,
        ...change,
      }),
    ),
  };
  return { client, claude: new ClaudeBridge(client as unknown as Client) };
}

it("reads each local state after the caller's generation", async () => {
  for (const state of ["off", "starting", "ready", "stopping", "unavailable"]) {
    const data = { ...ready, state, code: "held" };
    const { client, claude } = bridge(data);
    expect(await claude.observe("41")).toEqual(data);
    expect(client.request).toHaveBeenCalledExactlyOnceWith(
      "computer.claude.observe",
      { after: "41", deadlineMillis: expect.stringMatching(/^[0-9]+$/u) },
      { id: expect.any(String), timeoutMs: 15000 },
    );
  }
});

it("rejects malformed, crossed and stale observations", async () => {
  for (const change of [
    { state: "other" },
    { state: "" },
    { state: null },
    { generation: "-1" },
    { generation: 42 },
    { generation: "18446744073709551616" },
    { commands: 1 },
    { commandsUnconfirmed: undefined },
    { code: 1 },
    { extra: true },
  ]) {
    expect(
      await bridge({ ...ready, ...change }).claude.observe("0"),
    ).toBeNull();
  }
  for (const change of [
    { requestId: "other" },
    { operationId: "other" },
    { status: "unknown" },
    { context: { ...context, profileId: "next" } },
  ]) {
    expect(await bridge(ready, change).claude.observe("0")).toBeNull();
  }
  const { client, claude } = bridge(ready);
  expect(await claude.observe("-1")).toBeNull();
  expect(client.request).not.toHaveBeenCalled();
  const reading = claude.observe("0");
  client.verifiedContext = { ...context, backendGeneration: "next" };
  expect(await reading).toBeNull();
});
