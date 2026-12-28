import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { UpdateNoticeTimeoutError } from "../../../../src/modules/release/app/installed";
import {
  choices,
  failed,
  type Fields,
  given,
  hex,
  holding,
  lostAt,
  lostChannel,
  named,
  noRelease,
  offered,
  ok,
  outcome,
  pipe,
  ready,
  retained,
  settle,
  unknownHandoff,
} from "../../../../tests/support/update-pipe";
import { BridgeError } from "../../bridge/errors.ts";

const applying = { phase: "applying", version: "2.0.0" };

// The helper accepted, and the channel is lost before or after Go took that.
const handoffs: [string, Fields, Fields][] = [
  ["restart", { package: named }, applying],
  ["applyOnQuit", { package: named, deadlineAt: "5000" }, retained],
];

async function accepting(kind: string, fields: Fields, shown: Fields) {
  const wire = await holding({
    [kind]: vi.fn(async () => ({ status: "accepted" })),
  });
  if (shown !== retained) await wire.publish("3", shown);
  const receipt =
    kind === "applyOnQuit"
      ? wire.driver.applyOnNormalQuit({
          kind: "ordinary-quit",
          deadlineAt: 5_000,
        })
      : null;
  await wire.effect({ effect: "4", kind, ...fields });
  const answer = await wire.take("answer");
  expect(answer.body.body).toStrictEqual({ result: "accepted" });
  return { wire, answer, receipt };
}

describe("the effects the engine asks the update driver for", () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it.each(lostAt)(
    "performs %s once when the reply to its answer is lost",
    async (kind, port, fields) => {
      const wire = pipe();
      wire.ports.recover!.mockImplementationOnce(async () => ({
        ok: true,
        update: ready,
      }));
      await wire.ready(choices);
      await wire.effect({ effect: "1", kind: "recover" });
      await wire.answered("1");
      const before = wire.ports[port]!.mock.calls.length;
      wire.ports[port]!.mockImplementation(async () => given[port]);
      const effect = {
        effect: "3",
        kind,
        ...(kind === "notice" ? { view: offered } : {}),
        ...(kind.startsWith("write") ? { enabled: true } : {}),
        ...fields,
      };
      await wire.effect(effect);
      const answer = await wire.take("answer");
      expect(answer.body.body).not.toStrictEqual({ result: "lost" });
      const next = await wire.take("next");
      answer.fail(new BridgeError("unknown", "response_timeout"));
      await settle();
      const requests = wire.log.length;
      // Go may still have the effect: it is not performed or answered again.
      next.reply(ok({ effect }));
      await vi.advanceTimersByTimeAsync(60_000);
      expect(wire.ports[port]!.mock.calls).toHaveLength(before + 1);
      expect(wire.sent("answer")).toHaveLength(2);
      expect(wire.log).toHaveLength(requests);
    },
  );

  it.each(handoffs)(
    "leaves an accepted %s unknown when Go has not taken it",
    async (kind, fields, shown) => {
      const { wire, receipt } = await accepting(kind, fields, shown);
      await wire.lose();
      expect(wire.driver.snapshot()).toMatchObject(unknownHandoff);
      if (receipt)
        await expect(receipt).resolves.toStrictEqual({
          status: "unknown",
          code: "UPDATE_QUIT_OUTCOME_UNKNOWN",
        });
    },
  );

  it.each(handoffs)(
    "keeps an accepted %s applying once Go took it",
    async (kind, fields, shown) => {
      const { wire, answer } = await accepting(kind, fields, shown);
      // Lost before anything Go shows after the answer arrives.
      wire.silent = true;
      answer.reply(ok());
      await settle();
      await wire.lose();
      expect(wire.driver.snapshot()).toMatchObject(applying);
    },
  );

  it("does not take an answer acknowledged in the turn the channel was lost", async () => {
    const { wire, answer } = await accepting(
      "applyOnQuit",
      { package: named, deadlineAt: "5000" },
      retained,
    );
    (await wire.take("next")).reply(lostChannel);
    answer.reply(ok());
    await settle();
    expect(wire.driver.snapshot()).toMatchObject(unknownHandoff);
  });

  it("goes on when Go no longer awaits an answered effect", async () => {
    const skip = vi.fn(async () => ({ ok: true }));
    const wire = pipe({ skip });
    await wire.ready(choices);
    await wire.effect({ effect: "1", kind: "skip", buildId: hex("a") });
    (await wire.take("answer")).reply(
      outcome({ status: "refused", code: "update_effect_not_outstanding" }),
    );
    await settle();
    await wire.effect({ effect: "2", kind: "skip", buildId: hex("a") });
    await wire.answered("2");
    expect(skip).toHaveBeenCalledTimes(2);
    expect(wire.ports.cancelPending).not.toHaveBeenCalled();
  });

  it("ends when an answer is refused, and sends it once", async () => {
    const skip = vi.fn(async () => ({ ok: true }));
    const wire = pipe({ skip });
    await wire.ready(choices);
    await wire.effect({ effect: "1", kind: "skip", buildId: hex("a") });
    (await wire.take("answer")).reply(
      outcome({ status: "refused", code: "update_answer_mismatched" }),
    );
    await settle();
    expect(wire.driver.snapshot()).toMatchObject(
      failed("UPDATE_SKIP_OUTCOME_UNKNOWN"),
    );
    expect(wire.ports.cancelPending).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(60_000);
    expect(wire.sent("answer")).toHaveLength(1);
  });

  it("answers lost for a port that throws or gives what the wire refuses", async () => {
    const wire = pipe({
      skip: vi.fn(async () => {
        throw new Error("disk");
      }),
      defer: vi.fn(async () => ({ ok: false, code: "not a code" })),
      discover: vi.fn(async () => ({
        ...noRelease,
        release: { version: "2.0.0", buildId: "short" },
      })),
    });
    await wire.ready(choices);
    for (const [effect, kind] of [
      ["1", "skip"],
      ["2", "defer"],
      ["3", "discover"],
    ]) {
      await wire.effect({ effect, kind, buildId: hex("a") });
      expect(await wire.answered(effect!)).toStrictEqual({ result: "lost" });
    }
  });

  it("confirms nothing after a notice write it abandoned", async () => {
    const wire = pipe({
      noticeSeen: vi.fn(async () => {
        throw new UpdateNoticeTimeoutError();
      }),
    });
    await wire.ready(choices);
    expect(wire.driver.ownerHandoffSafe()).toBe(true);
    await wire.effect({ effect: "1", kind: "noticeSeen", key: "k" });
    expect(await wire.answered("1")).toStrictEqual({ result: "lost" });
    expect(wire.driver.ownerHandoffSafe()).toBe(false);
    const closing = wire.driver.close();
    const rejected = expect(closing).rejects.toThrow(
      "UPDATE_NOTICE_OUTCOME_UNKNOWN",
    );
    (await wire.take("close")).reply(ok());
    await rejected;
  });
});
