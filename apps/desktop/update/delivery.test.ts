import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { RetainedUpdateManifest } from "../../../src/modules/release/contract/updater";
import { BridgeError, RequestNotSentError } from "../bridge/errors.ts";
import { validate, type Json, type Outcome } from "../bridge/wire.ts";
import { UpdateDelivery } from "./delivery";

const digest = "a".repeat(64);
const id = "c".repeat(32);
const manifest = { version: "0.5.35" } as unknown as RetainedUpdateManifest;
const image = { extractor: "/x", verifier: "/v", node: "/n" };

type Answer = Outcome | Error;
const ok = (data: unknown): Outcome => ({ status: "ok", data }) as Outcome;
const state = (fields: object) => ok(fields);
const done = (result: unknown) => state({ state: "done", result });

const start = {
  slot: "/Applications/Farol.app",
  version: "0.5.34",
  buildVersion: "89",
  buildId: "a".repeat(64),
  sourceCommit: "b".repeat(40),
  sourceTreeDigest: "c".repeat(64),
  channel: "stable",
  source: {
    digest: "d".repeat(64),
    image: { extractor: "/x", verifier: "/v", node: "/n" },
  },
} as const;

/** A core whose waits answer one after another; every request is kept. */
function core(waits: Answer[], begins: Answer[] = []) {
  const requests: { method: string; body: Json; operationId?: string }[] = [];
  const request = vi.fn(
    async (
      method: string,
      body: Json,
      options: { operationId?: string } = {},
    ) => {
      requests.push({
        method: method.replace("release.delivery.", ""),
        body,
        ...options,
      });
      const next =
        method === "release.delivery.wait"
          ? waits.shift()
          : method === "release.delivery.begin"
            ? (begins.shift() ?? ok({ work: "w1" }))
            : ok({});
      if (!next) throw new BridgeError("unavailable", "backend_unavailable");
      if (next instanceof Error) throw next;
      return next;
    },
  );
  return {
    request,
    requests,
    begun: () => requests.filter(({ method }) => method === "begin"),
  };
}

const over = (served: ReturnType<typeof core>) =>
  new UpdateDelivery(served, "/p/installed-updates", async () => image);

beforeEach(() => void vi.useFakeTimers({ shouldAdvanceTime: true }));
afterEach(() => void vi.useRealTimers());

describe("the update that Go brings in", () => {
  it("sends every kind of work in its own shape", async () => {
    const shapes: Record<string, string> = {
      find: "ReleaseDeliveryFind",
      download: "ReleaseDeliveryDownload",
      retain: "ReleaseDeliveryHandle",
      discard: "ReleaseDeliveryHandle",
      verify: "ReleaseDeliveryPackage",
      reclaim: "ReleaseDeliveryPackage",
      prepare: "ReleaseDeliveryPrepare",
      dispatchIntent: "ReleaseDeliveryDispatchIntent",
      recordSpawn: "ReleaseDeliveryRecordSpawn",
      withdrawRefusal: "ReleaseDeliveryWithdrawRefusal",
      unprepare: "ReleaseDeliveryUnprepare",
      settle: "ReleaseDeliverySettle",
      sweep: "ReleaseDeliverySweep",
    };
    const served = core([
      done({ outcome: "settled", phase: "completed" }),
      done({ manifest, notes: "notes" }),
      done({ handle: "/h", downloadId: id }),
      done({ record: digest }),
      done({}),
      done({}),
      done({}),
      done({ record: digest }),
      done({ record: digest }),
      done({ record: digest }),
      done({ record: digest }),
      done({ record: digest }),
      done({ more: true, digest: false, kept: ["why"] }),
    ]);
    const delivery = over(served);
    expect(await delivery.settle(start)).toEqual({
      ok: true,
      value: { outcome: "settled", phase: "completed" },
    });
    expect(
      await delivery.find({ version: "0.5.34", buildVersion: "89" }, "stable"),
    ).toEqual({ ok: true, value: { manifest, notes: "notes" } });
    expect(await delivery.download(digest)).toEqual({
      ok: true,
      value: { handle: "/h", downloadId: id },
    });
    expect(await delivery.retain("/h")).toEqual({
      ok: true,
      value: { record: digest },
    });
    const archive = { handle: "/h", downloadId: id, manifest };
    expect(await delivery.verify(archive)).toEqual({
      ok: true,
      value: {},
    });
    await delivery.discard("/h");
    await delivery.reclaim({ handle: "/h", manifest });
    expect(
      await delivery.prepare({
        slot: start.slot,
        version: start.version,
        buildVersion: start.buildVersion,
        buildId: start.buildId,
        digest: start.source.digest,
        operationId: id,
        record: digest,
      }),
    ).toEqual({ ok: true, value: { record: digest } });
    expect(
      await delivery.dispatchIntent({
        slot: start.slot,
        version: start.version,
        buildId: start.buildId,
        operationId: id,
        record: digest,
      }),
    ).toEqual({ ok: true, value: { record: digest } });
    expect(
      await delivery.recordSpawn({
        slot: start.slot,
        version: start.version,
        buildId: start.buildId,
        operationId: id,
        record: digest,
        pid: "123",
        processStart: "start",
      }),
    ).toEqual({ ok: true, value: { record: digest } });
    expect(
      await delivery.withdrawRefusal({
        slot: start.slot,
        version: start.version,
        buildId: start.buildId,
        operationId: id,
        record: digest,
        reason: "helper_spawn_failed",
        status: "not_started",
      }),
    ).toEqual({ ok: true, value: { record: digest } });
    expect(
      await delivery.unprepare({
        slot: start.slot,
        version: start.version,
        buildId: start.buildId,
        operationId: id,
        record: digest,
      }),
    ).toEqual({ ok: true, value: { record: digest } });
    expect(
      await delivery.sweep({ codexConfig: "/c", buildId: digest, digest }),
    ).toEqual({
      ok: true,
      value: { more: true, digest: false, kept: ["why"] },
    });
    expect(served.begun().map(({ body }) => (body as { kind: string }).kind))
      // Each kind once, in the order asked for.
      .toEqual([
        "settle",
        "find",
        "download",
        "retain",
        "verify",
        "discard",
        "reclaim",
        "prepare",
        "dispatchIntent",
        "recordSpawn",
        "withdrawRefusal",
        "unprepare",
        "sweep",
      ]);
    for (const { body, operationId } of served.begun()) {
      const { kind, body: inner } = body as { kind: string; body: unknown };
      expect(operationId).toBeTruthy();
      expect(validate("ReleaseDeliveryBegin", body), kind).toBe(true);
      expect(validate(shapes[kind]!, inner), kind).toBe(true);
    }
  });

  it("says that there is no update", async () => {
    expect(
      await over(core([done({})])).find(
        { version: "0.5.34", buildVersion: "89" },
        "owner-beta",
      ),
    ).toEqual({ ok: true, value: null });
  });

  it("follows a download to its end", async () => {
    const running = (stage: string, receivedBytes: string) =>
      state({ state: "running", stage, receivedBytes });
    const progress = vi.fn();
    await over(
      core([
        state({ state: "running" }),
        running("transferring", "1"),
        running("transferring", "9"),
        running("verifying", "9"),
        running("verifying", "9"),
        done({ handle: "/h", downloadId: id }),
      ]),
    ).download(digest, progress);
    expect(progress.mock.calls.map(([told]) => told)).toEqual([
      { stage: "transferring", receivedBytes: 1 },
      { stage: "transferring", receivedBytes: 9 },
      { stage: "verifying" },
    ]);
  });

  it("keeps what Go says of a failure", async () => {
    const failed = (fields: object) =>
      over(core([state({ state: "failed", ...fields })])).discard("/h");
    expect(
      await failed({
        code: "UPDATE_RATE_LIMITED",
        unknown: false,
        reason: "http_status",
        retryAt: "1700",
      }),
    ).toEqual({
      ok: false,
      code: "UPDATE_RATE_LIMITED",
      unknown: false,
      reason: "http_status",
      retryAt: 1700,
    });
    // A failure that does not say it is known is not.
    expect(await failed({ code: "UPDATE_DISK_FULL" })).toMatchObject({
      unknown: true,
    });
    expect(await failed({ unknown: false })).toEqual({
      ok: false,
      code: "UPDATE_STAGING_OUTCOME_UNKNOWN",
      unknown: true,
    });
  });

  it("asks again where nothing ran or only the answer was late", async () => {
    const busy = {
      status: "unavailable",
      code: "handler_backpressure",
    } as Outcome;
    const served = core(
      [
        busy,
        new RequestNotSentError(),
        new BridgeError("unknown", "response_timeout"),
        { status: "refused", code: "invalid_ingress_request" } as Outcome,
        done({}),
      ],
      [busy, new RequestNotSentError(), ok({ work: "w2" })],
    );
    expect(await over(served).discard("/h")).toMatchObject({ ok: true });
    // One work, whatever it took to ask for it.
    expect(
      new Set(served.begun().map(({ operationId }) => operationId)).size,
    ).toBe(1);
    expect(served.requests.at(-1)?.body).toMatchObject({ work: "w2" });
  });

  it("distinguishes a refused Verify from a refusal to wait for it", async () => {
    const busy = {
      status: "unavailable",
      code: "handler_backpressure",
    } as Outcome;
    const archive = { handle: "/h", manifest };
    const refusal = {
      ok: false,
      unknown: false,
      code: "UPDATE_PREPARE_FAILED",
      reason: "not_started",
    };
    for (const obstacle of [busy, new RequestNotSentError()]) {
      const before = core([], Array<Answer>(5).fill(obstacle));
      expect(await over(before).verify(archive)).toEqual(refusal);
      expect(before.begun()).toHaveLength(5);
      expect(before.requests).toHaveLength(5);
      expect(new Set(before.begun().map((r) => r.operationId)).size).toBe(1);

      // A wait can be repeated until a real answer or a lost transport.
      const after = core([
        ...Array<Answer>(5).fill(obstacle),
        new BridgeError("unknown", "invalid_response"),
      ]);
      await expect(over(after).verify(archive)).rejects.toThrow(
        "invalid_response",
      );
      expect(after.begun()).toHaveLength(1);
      expect(after.requests).toHaveLength(7);
    }
    for (const obstacle of [
      new RequestNotSentError("request_deadline_expired"),
      { status: "refused", code: "update_delivery_busy" } as Outcome,
      { status: "refused", code: "update_delivery_unavailable" } as Outcome,
    ]) {
      const before = core([], [obstacle]);
      expect(await over(before).verify(archive)).toEqual(refusal);
      expect(before.requests).toHaveLength(1);
    }
    const lost = core([], [new BridgeError("unknown", "response_timeout")]);
    await expect(over(lost).verify(archive)).rejects.toThrow(BridgeError);
    expect(lost.requests).toHaveLength(1);
  });

  it("never begins twice after an answer was lost", async () => {
    const served = core([], [new BridgeError("unknown", "response_timeout")]);
    await expect(over(served).discard("/h")).rejects.toThrow(
      "response_timeout",
    );
    expect(served.begun()).toHaveLength(1);
  });

  it.each([
    ["a core that is gone", []],
    [
      "a work Go does not know",
      Array<Answer>(9).fill({ status: "refused", code: "x" } as Outcome),
    ],
    ["a result of another kind", [done({ app: 7 })]],
    ["a legacy extraction path", [done({ app: "/verified/Farol.app" })]],
  ])("throws for %s", async (_name, waits) => {
    await expect(
      over(core(waits as Answer[])).verify({ handle: "/h", manifest }),
    ).rejects.toThrow(BridgeError);
  });

  it("asks nothing of Go without the tools that judge a package", async () => {
    const served = core([]);
    const delivery = new UpdateDelivery(served, "/p", async () => {
      throw new Error("UPDATE_EXECUTION_RESOURCES_UNCONFIRMED");
    });
    const refused = {
      ok: false,
      code: "UPDATE_PACKAGE_MISMATCH",
      unknown: false,
      reason: "verification",
    };
    expect(await delivery.download(digest)).toEqual(refused);
    expect(await delivery.verify({ handle: "/h", manifest })).toEqual(refused);
    expect(served.requests).toEqual([]);
  });

  it("works over the core that replaced a lost one", async () => {
    const lost = core([]);
    const next = core([done({})]);
    const delivery = over(lost);
    await expect(delivery.discard("/h")).rejects.toThrow();
    delivery.over(next);
    expect(await delivery.discard("/h")).toMatchObject({ ok: true });
    expect(lost.begun()).toHaveLength(1);
  });

  it("cancels without waiting, whether or not a core hears it", async () => {
    const served = core([]);
    over(served).cancel();
    expect(served.requests).toEqual([
      expect.objectContaining({
        method: "cancel",
        operationId: expect.any(String),
      }),
    ]);
    // One refused for want of room is told again, or the download would go on.
    served.request.mockRejectedValueOnce(new RequestNotSentError());
    over(served).cancel();
    await vi.advanceTimersByTimeAsync(100);
    expect(served.requests).toHaveLength(2);
    served.request.mockRejectedValueOnce(
      new BridgeError("unavailable", "backend_unavailable"),
    );
    over(served).cancel();
    await vi.advanceTimersByTimeAsync(100);
    expect(served.requests).toHaveLength(2);
  });

  it("ends a sweep only where the core says that it did", async () => {
    const served = core([]);
    expect(await over(served).endSweep()).toBe(true);
    expect(served.request).toHaveBeenCalledWith(
      "release.delivery.cancel",
      { kind: "sweep" },
      expect.anything(),
    );
    expect(validate("ReleaseDeliveryCancel", { kind: "sweep" })).toBe(true);
    expect(validate("ReleaseDeliveryCancel", { kind: "find" })).toBe(false);
    served.request.mockResolvedValueOnce({
      status: "refused",
      code: "update_delivery_busy",
    } as Outcome);
    expect(await over(served).endSweep()).toBe(false);
    served.request.mockRejectedValueOnce(
      new BridgeError("unknown", "response_timeout"),
    );
    expect(await over(served).endSweep()).toBe(false);
    expect(served.request).toHaveBeenCalledTimes(3);
  });

  it("cancels until a core without room for it hears it", async () => {
    const served = core([]);
    const busy = {
      status: "unavailable",
      code: "handler_backpressure",
    } as Outcome;
    for (let refused = 0; refused < 3; refused++)
      served.request
        .mockRejectedValueOnce(new RequestNotSentError())
        .mockResolvedValueOnce(busy);
    served.request.mockRejectedValueOnce(
      new BridgeError("unknown", "response_timeout"),
    );
    const timers = vi.spyOn(globalThis, "setTimeout");
    over(served).cancel();
    await vi.advanceTimersByTimeAsync(5_000);
    // Refused seven times, then heard, and never sent again.
    expect(served.request).toHaveBeenCalledTimes(8);
    expect(served.requests).toHaveLength(1);
    // A Quit does not wait for a pause between two of them.
    expect(timers).toHaveBeenCalledTimes(7);
    for (const { value } of timers.mock.results)
      expect((value as NodeJS.Timeout).hasRef()).toBe(false);
    timers.mockRestore();
  });
});
