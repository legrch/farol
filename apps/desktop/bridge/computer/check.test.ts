import { createHash } from "node:crypto";
import { describe, expect, it, vi } from "vitest";
import { ConnectionCheckBridge } from "./check.ts";
import type { Client } from "../client.ts";
import type { Json, Outcome } from "../wire.ts";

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
  const bridge = new ConnectionCheckBridge({
    request,
    verifiedContext: context,
  });
  return { bridge, request };
}

const claim = { operationId: "check", fingerprint: digest };
const claimed = { operationId: "check", phase: "claimed", first: true };
const prepare = {
  operationId: "check",
  mode: "bootstrap",
  appName: "Farol",
  model: "temporary-instant",
  tunnelId: "tunnel",
  challengeDigest: digest,
  computerGeneration: "1",
  documentDigest: digest,
} as const;
const prepared = {
  operationId: "check",
  phase: "prepared",
  mode: "bootstrap",
  prompt: "check this",
  promptDigest: createHash("sha256").update("check this").digest("hex"),
  scopeDigest: digest,
  documentDigest: digest,
};
const observed = {
  operationId: "check",
  phase: "verified",
  mode: "bootstrap",
  receiptDigest: digest,
  delivery: "not_recorded",
  receiptAvailable: true,
};

describe("connection check replies", () => {
  it("claims under the caller's operation ID and observes without one", async () => {
    const f = fixture(claimed);
    await expect(f.bridge.claim(claim)).resolves.toEqual(claimed);
    expect(f.request.mock.calls[0]![2]).toMatchObject({
      operationId: "check",
      timeoutMs: 8_000,
    });
    const o = fixture(observed);
    await expect(o.bridge.observe("check")).resolves.toEqual(observed);
    expect(o.request.mock.calls[0]![2]).not.toHaveProperty("operationId");
    expect(o.request.mock.calls[0]![2]?.timeoutMs).toBe(15_000);
  });

  it.each([
    ["request", (o: Outcome) => ({ ...o, requestId: "other" })],
    ["operation", (o: Outcome) => ({ ...o, operationId: "other" })],
    [
      "backend",
      (o: Outcome) => ({
        ...o,
        context: { ...o.context, backendGeneration: "other" },
      }),
    ],
    [
      "profile",
      (o: Outcome) => ({
        ...o,
        context: { ...o.context, profileId: "other" },
      }),
    ],
  ])("keeps a crossed %s reply unknown", async (_name, mutate) => {
    const f = fixture(claimed, mutate);
    await expect(f.bridge.claim(claim)).rejects.toMatchObject({
      state: "unknown",
      code: "connection_check_crossed_reply",
    });
    expect(f.request).toHaveBeenCalledTimes(1);
  });

  it("passes on a refusal and keeps a coded or malformed ok reply unknown", async () => {
    const refused = fixture(claimed, (o) => ({
      ...o,
      status: "refused",
      code: "busy",
    }));
    await expect(refused.bridge.claim(claim)).rejects.toMatchObject({
      state: "refused",
      code: "busy",
    });
    for (const f of [
      fixture(claimed, (o) => ({ ...o, code: "extra" })),
      fixture({ ...claimed, phase: "nonsense" }),
    ])
      await expect(f.bridge.claim(claim)).rejects.toMatchObject({
        state: "unknown",
        code: "connection_check_invalid_reply",
      });
  });

  it("refuses malformed input before any request", async () => {
    const f = fixture(claimed);
    await expect(
      f.bridge.claim({ ...claim, fingerprint: "short" }),
    ).rejects.toMatchObject({ state: "refused" });
    await expect(f.bridge.observe("")).rejects.toMatchObject({
      state: "refused",
    });
    expect(f.request).not.toHaveBeenCalled();
  });

  it("rejects a first claim that is already past claimed", async () => {
    const f = fixture({ ...claimed, phase: "verified" });
    await expect(f.bridge.claim(claim)).rejects.toMatchObject({
      state: "unknown",
      code: "connection_check_claim_crossed",
    });
  });

  it("accepts a prepared prompt only with its own digest, scope and check ID", async () => {
    await expect(
      fixture(prepared).bridge.prepare(prepare),
    ).resolves.toMatchObject({ prompt: "check this" });
    for (const wrong of [
      { prompt: "another prompt" },
      { documentDigest: "b".repeat(64) },
      { checkId: "unexpected" },
      { mode: "status", checkId: "id" },
    ])
      await expect(
        fixture({ ...prepared, ...wrong }).bridge.prepare(prepare),
      ).rejects.toMatchObject({
        state: "unknown",
        code: "connection_check_prepared_crossed",
      });
  });

  it.each([
    ["dispatch", "dispatch_intent", true, undefined, true],
    ["dispatch", "dispatch_intent", false, undefined, false],
    ["sent", "send_acknowledged", false, undefined, true],
    ["sent", "send_acknowledged", true, undefined, false],
    ["confirm", "verified", false, digest, true, "recorded"],
    ["confirm", "verified", false, digest, true, "unverified"],
    ["confirm", "verified", false, digest, true, "changed"],
    ["confirm", "verified", false, digest, true, "unsaved"],
    ["confirm", "verified", false, digest, false],
    ["confirm", "verified", false, undefined, false, "recorded"],
    ["dispatch", "dispatch_intent", true, undefined, false, "recorded"],
    ["sent", "send_acknowledged", false, undefined, false, "recorded"],
    ["refuse", "refused_before_send", false, undefined, false, "recorded"],
    ["unknown", "outcome_unknown", false, undefined, false, "recorded"],
    ["refuse", "refused_before_send", false, undefined, true],
    ["refuse", "outcome_unknown", false, undefined, false],
    ["unknown", "outcome_unknown", false, undefined, true],
    ["unknown", "send_acknowledged", false, undefined, false],
  ] as const)(
    "correlates stage %s with phase %s (authorized %s)",
    async (
      stage,
      phase,
      sendAuthorized,
      receiptDigest,
      accepted,
      attachment?: string,
    ) => {
      const f = fixture({
        operationId: "check",
        phase,
        sendAuthorized,
        ...(receiptDigest ? { receiptDigest } : {}),
        ...(attachment ? { attachment } : {}),
      });
      const result = f.bridge.advance({ operationId: "check", stage });
      if (accepted) await expect(result).resolves.toMatchObject({ phase });
      else
        await expect(result).rejects.toMatchObject({
          state: "unknown",
          code: "connection_check_phase_crossed",
        });
      expect(f.request).toHaveBeenCalledTimes(1);
      // Only a confirm waits for Go's record of the attachment.
      expect(f.request.mock.calls[0]![2]?.timeoutMs).toBe(
        stage === "confirm" ? 23_000 : 8_000,
      );
    },
  );

  it.each([
    { operationId: "other" },
    { receiptDigest: undefined },
    { receiptAvailable: false },
    { mode: undefined },
    { phase: "claimed", receiptDigest: undefined, receiptAvailable: false },
    { phase: "prepared", receiptDigest: undefined },
  ])("keeps the inconsistent observation %o unknown", async (wrong) => {
    const data = JSON.parse(
      JSON.stringify({ ...observed, ...wrong }),
    ) as unknown;
    await expect(fixture(data).bridge.observe("check")).rejects.toMatchObject({
      state: "unknown",
      code: "connection_check_observation_crossed",
    });
  });
});
