import { describe, expect, it, vi } from "vitest";
import type { Client } from "./client.ts";
import { OriginalStopBridge } from "./stop.ts";
import type { ComputerStopAdmitRequest, Json, Outcome } from "./wire.ts";

const context = { profileId: "profile", backendGeneration: "backend" };
const digest = "a".repeat(64);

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

const admit: ComputerStopAdmitRequest = {
  operationId: "parent",
  requestDigest: digest,
  commandKind: "computer.update-access",
  commandDigest: digest,
  purpose: "workspace-change",
  consentDigest: digest,
  expectedRevision: "1",
  computerGeneration: "1",
  connectorGeneration: "1",
  settingsDigest: digest,
  stopEffectId: "stop",
  settingsEffectId: "settings",
  cleanupEffectId: "cleanup",
};
const admitted = {
  parentOperationId: "parent",
  phase: "stop_intent",
  first: true,
  stopEffectId: "stop",
  runtimeId: "runtime",
  backendGeneration: "backend",
  buildId: digest,
};
const status = {
  present: true,
  restricted: false,
  entryCount: 1,
  delivery: "not_recorded",
};

describe("original Stop replies", () => {
  it("admits under the original operation ID", async () => {
    const f = fixture(admitted);
    await expect(f.bridge.begin(admit)).resolves.toEqual(admitted);
    expect(f.request.mock.calls[0]![2]).toMatchObject({
      operationId: "parent",
      timeoutMs: 8_000,
    });
  });

  it.each([
    { first: false },
    { parentOperationId: "other" },
    { stopEffectId: "other" },
  ])("keeps the crossed admission %o unknown", async (wrong) => {
    const f = fixture({ ...admitted, ...wrong });
    await expect(f.bridge.begin(admit)).rejects.toMatchObject({
      state: "unknown",
      code: "computer_original_stop_admission_crossed",
    });
    expect(f.request).toHaveBeenCalledTimes(1);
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
        fixture(admitted, mutate).bridge.begin(admit),
      ).rejects.toMatchObject({ state: "unknown", code });
    await expect(
      fixture(admitted, (o) => ({ ...o, status: "unavailable" })).bridge.begin(
        admit,
      ),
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

  it("requires the advanced phase and parent it asked for", async () => {
    const input = { parentOperationId: "parent", phase: "stop_ack" } as const;
    const reply = { ...input, delivery: "not_recorded" };
    await expect(fixture(reply).bridge.advance(input)).resolves.toEqual(reply);
    for (const wrong of [
      { phase: "cleanup_ack" },
      { parentOperationId: "other" },
    ])
      await expect(
        fixture({ ...reply, ...wrong }).bridge.advance(input),
      ).rejects.toMatchObject({
        state: "unknown",
        code: "computer_original_stop_phase_crossed",
      });
  });

  it("requires a refusal for the parent it refused", async () => {
    const reply = {
      parentOperationId: "parent",
      phase: "refused_before_stop",
    };
    await expect(fixture(reply).bridge.refuse("parent")).resolves.toEqual(
      reply,
    );
    await expect(fixture(reply).bridge.refuse("another")).rejects.toMatchObject(
      {
        state: "unknown",
        code: "computer_original_stop_refusal_crossed",
      },
    );
  });

  it("refuses malformed input before any request", async () => {
    const f = fixture(admitted);
    await expect(
      f.bridge.begin({ ...admit, settingsDigest: "short" }),
    ).rejects.toMatchObject({ state: "refused" });
    await expect(f.bridge.refuse("")).rejects.toMatchObject({
      state: "refused",
    });
    expect(f.request).not.toHaveBeenCalled();
  });
});
