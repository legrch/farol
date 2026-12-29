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
  settling: false,
  attachment: "recorded",
  outcome: "verified",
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
    ["dispatch", "dispatch_intent", true, true],
    ["dispatch", "dispatch_intent", false, false],
    ["dispatch", "prepared", true, false],
    ["sent", "send_acknowledged", false, true],
    ["sent", "send_acknowledged", true, false],
    ["sent", "verified", false, true],
    ["sent", "verified", true, false],
    ["sent", "dispatch_intent", false, false],
    ["refuse", "refused_before_send", false, true],
    ["refuse", "outcome_unknown", false, false],
  ] as const)(
    "correlates stage %s with phase %s (authorized %s)",
    async (stage, phase, sendAuthorized, accepted) => {
      const f = fixture({ operationId: "check", phase, sendAuthorized });
      const result = f.bridge.advance({ operationId: "check", stage });
      if (accepted) await expect(result).resolves.toMatchObject({ phase });
      else
        await expect(result).rejects.toMatchObject({
          state: "unknown",
          code: "connection_check_phase_crossed",
        });
      expect(f.request).toHaveBeenCalledTimes(1);
      expect(f.request.mock.calls[0]![2]?.timeoutMs).toBe(8_000);
    },
  );

  it.each([
    { settling: true, attachment: undefined, outcome: "observe" },
    { attachment: "recorded" },
    { attachment: "unverified" },
    {
      attachment: "unsaved",
      outcome: "unknown",
      code: "SETTINGS_WRITE_FAILED",
    },
    {
      attachment: "changed",
      outcome: "unknown",
      code: "CONNECTION_CHECK_OUTCOME_UNKNOWN",
    },
    {
      phase: "outcome_unknown",
      receiptDigest: undefined,
      attachment: undefined,
      outcome: "unknown",
      code: "CONNECTION_CHECK_OUTCOME_UNKNOWN",
    },
    {
      phase: "dispatch_intent",
      receiptDigest: undefined,
      attachment: undefined,
      settling: true,
      outcome: "observe",
    },
  ])("accepts the observation %o", async (part) => {
    const data = JSON.parse(
      JSON.stringify({ ...observed, ...part }),
    ) as unknown;
    await expect(fixture(data).bridge.observe("check")).resolves.toEqual(data);
  });

  it.each([
    { operationId: "other" },
    { outcome: "refused", code: "CONNECTION_CHECK_BLOCKED" },
    { outcome: "unknown" },
    { outcome: "observe" },
    { outcome: "verified", attachment: "unsaved" },
    { outcome: "verified", attachment: "changed" },
    {
      outcome: "unknown",
      attachment: "changed",
      code: "SETTINGS_WRITE_FAILED",
    },
    {
      outcome: "unknown",
      attachment: "unsaved",
      code: "CONNECTION_CHECK_OUTCOME_UNKNOWN",
    },
    { outcome: "verified", attachment: undefined },
    { receiptDigest: undefined },
    { mode: undefined },
    { phase: "outcome_unknown" },
    { phase: "claimed", receiptDigest: undefined },
    { settling: true, attachment: "recorded" },
    {
      phase: "outcome_unknown",
      receiptDigest: undefined,
      attachment: "recorded",
    },
    {
      phase: "claimed",
      mode: undefined,
      receiptDigest: undefined,
      settling: true,
    },
    { phase: "prepared", receiptDigest: undefined, settling: true },
    { phase: "refused_before_send", receiptDigest: undefined, settling: true },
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
