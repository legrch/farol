import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  atRest,
  choices,
  commandPending,
  holding,
  named,
  noticeLost,
  offered,
  ok,
  outcome,
  pipe,
  ready,
} from "../../../../tests/support/update-pipe";

describe("the owner's commands to the update driver", () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  // The package stays offered beside its lost notice, so the view alone would
  // settle the command as applied.
  it("refuses a command that was under way when only a notice was lost", async () => {
    const wire = pipe();
    await wire.ready({ ...choices, view: offered });
    await wire.effect({ effect: "1", kind: "noticeSeen", key: "k" });
    const download = wire.driver.download("legacy");
    const scheduled = wire.driver.scheduledCheck();
    const refused = expect(download).rejects.toMatchObject({
      code: "UPDATE_RESTART_REQUIRED",
    });
    // What became of the mark is shown, so this one is not refused.
    const seen = wire.driver.acknowledgeNotice("k");
    await wire.lose();
    await refused;
    await scheduled;
    await seen;
    expect(wire.driver.snapshot()).toMatchObject({ ...offered, ...noticeLost });
  });

  it("watches a pending command and never sends it again", async () => {
    const wire = pipe();
    await wire.ready(choices);
    let ended = false;
    void wire.driver.download("legacy").then(() => {
      ended = true;
    });
    const request = await wire.take("download");
    wire.state = atRest({ view: { phase: "downloading" } });
    request.reply(commandPending);
    await vi.advanceTimersByTimeAsync(60_000);
    expect(ended).toBe(false);
    wire.state = atRest({ view: { phase: "ready", version: "2.0.0" } });
    await vi.advanceTimersByTimeAsync(2_000);
    expect(ended).toBe(true);
    expect(wire.sent("download")).toHaveLength(1);
    expect(wire.driver.snapshot()).toMatchObject({ phase: "ready" });
  });

  it.each(["download", "skip", "later"] as const)(
    "carries the displayed offer through %s even after replacement",
    async (kind) => {
      const wire = pipe();
      const shown = {
        phase: "available",
        version: "2.0.0",
        deferred: false,
        offer: "owner.1",
      };
      await wire.ready({ ...choices, view: shown });
      const first = wire.driver.snapshot();
      if (first.phase !== "available" || !first.offer)
        throw new Error("missing offer");
      await wire.publish("1", { ...shown, offer: "owner.2" });
      expect(wire.driver.snapshot()).toMatchObject({ offer: "owner.2" });
      const sent = wire.driver[kind](first.offer);
      const request = await wire.take(kind);
      expect(request.body.offer).toBe("owner.1");
      request.reply(ok());
      await sent;
      expect(wire.sent(kind)).toHaveLength(1);
    },
  );

  it("ends a pending command once closing, whatever the view shows", async () => {
    const wire = pipe();
    await wire.ready(choices);
    let ended = false;
    void wire.driver.check(true).then(() => {
      ended = true;
    });
    const request = await wire.take("check");
    wire.state = atRest({ view: { phase: "checking" } });
    request.reply(commandPending);
    void wire.driver.close();
    (await wire.take("close")).reply(ok());
    await vi.advanceTimersByTimeAsync(2_000);
    expect(ended).toBe(true);
    expect(wire.sent("check")).toHaveLength(1);
  });

  it("sends ordered commands one after another's reply", async () => {
    const wire = pipe();
    await wire.ready(choices);
    void wire.driver.download("legacy");
    void wire.driver.later("legacy");
    void wire.driver.check(true);
    const first = await wire.take("download");
    await wire.take("check");
    expect(wire.sent("later")).toHaveLength(0);
    first.reply(ok());
    await wire.take("later");
  });

  it("does not send a command the wire cannot carry", async () => {
    const wire = pipe();
    await wire.ready(choices);
    await wire.driver.restartConfirmed("");
    expect(wire.sent("confirm")).toHaveLength(0);
  });

  it("sends the confirmed version, and restarts for the one Go names", async () => {
    const wire = await holding({
      restart: vi.fn(async () => ({ status: "accepted" })),
    });
    void wire.driver.restartConfirmed("2.0.0");
    expect((await wire.take("confirm")).body.version).toBe("2.0.0");
    await wire.effect({
      effect: "3",
      kind: "restart",
      package: named,
      confirmedVersion: "2.0.0",
    });
    expect(wire.ports.restart!.mock.calls).toStrictEqual([
      [ready, { kind: "interrupt-browser", version: "2.0.0" }],
    ]);
  });

  it("rejects a command whose outcome Go does not know, and sends it once", async () => {
    const wire = pipe();
    await wire.ready(choices);
    const rejected = expect(wire.driver.check(true)).rejects.toMatchObject({
      state: "unknown",
      code: "update_outcome_unknown",
    });
    (await wire.take("check")).reply(
      outcome({ status: "unknown", code: "update_outcome_unknown" }),
    );
    await rejected;
    await vi.advanceTimersByTimeAsync(60_000);
    expect(wire.sent("check")).toHaveLength(1);
  });
});
