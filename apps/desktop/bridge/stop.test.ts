import { describe, expect, it, vi } from "vitest";
import type { Client } from "./client.ts";
import { OriginalStopBridge } from "./stop.ts";
import type { Json, Outcome } from "./wire.ts";

const context = { profileId: "profile", backendGeneration: "backend" };

function fixture(data: unknown, mutate: (out: Outcome) => object = (o) => o) {
  const request = vi.fn<Client["request"]>(
    async (_method, _body, options = {}) =>
      mutate({
        status: "ok",
        requestId: options.id!,
        ...(options.operationId === undefined
          ? {}
          : { operationId: options.operationId }),
        context: { ...context },
        data: data as Json,
      }) as Outcome,
  );
  const bridge = new OriginalStopBridge({ request, verifiedContext: context });
  return { bridge, request };
}

const status = {
  present: true,
  restricted: false,
  entryCount: 1,
  delivery: "not_recorded",
};

describe("original Stop replies", () => {
  it("reads without an operation of its own", async () => {
    const f = fixture(status);
    await expect(f.bridge.status()).resolves.toEqual(status);
    expect(f.request).toHaveBeenCalledExactlyOnceWith(
      "computer.stop.status",
      {},
      { id: expect.any(String), timeoutMs: 5_000 },
    );
  });

  it("keeps a crossed, coded or malformed common reply unknown", async () => {
    for (const [mutate, code] of [
      [
        (o: Outcome) => ({ ...o, requestId: "other" }),
        "computer_original_stop_crossed",
      ],
      [
        (o: Outcome) => ({ ...o, code: "extra" }),
        "computer_original_stop_invalid",
      ],
    ] as const)
      await expect(
        fixture(status, mutate).bridge.status(),
      ).rejects.toMatchObject({ state: "unknown", code });
    await expect(
      fixture(status, (o) => ({ ...o, status: "unavailable" })).bridge.status(),
    ).rejects.toMatchObject({
      state: "unavailable",
      code: "computer_original_stop_unavailable",
    });
  });

  it.each([
    [{}, true],
    [
      {
        restricted: true,
        pendingOperationId: "parent",
        pendingPhase: "stop_ack",
      },
      true,
    ],
    [{ present: false, entryCount: 0 }, true],
    [{ pendingOperationId: "parent" }, false],
    [{ pendingOperationId: "parent", pendingPhase: "stop_ack" }, false],
    [{ restricted: true }, false],
    [{ present: false }, false],
  ] as const)("reads status %o as consistent=%s", async (change, accepted) => {
    const result = fixture({ ...status, ...change }).bridge.status();
    if (accepted) await expect(result).resolves.toMatchObject(change);
    else
      await expect(result).rejects.toMatchObject({
        state: "unknown",
        code: "computer_original_stop_status_crossed",
      });
  });
});
