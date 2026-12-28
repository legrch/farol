import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  choices,
  failed,
  hex,
  holding,
  named,
  noRelease,
  ok,
  outcome,
  pipe,
  ready,
  replaced,
  settle,
} from "../../../../tests/support/update-pipe";

describe("the update package the driver keeps", () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it.each(Object.keys(named))(
    "answers lost, without asking the port, a package of another %s",
    async (field) => {
      const wire = await holding();
      const other = field === "version" ? "3.0.0" : hex("d");
      await wire.effect({
        effect: "3",
        kind: "restart",
        package: { ...named, [field]: other },
      });
      expect(await wire.answered("3")).toStrictEqual({ result: "lost" });
      expect(wire.ports.restart).not.toHaveBeenCalled();
    },
  );

  // The facts go as they are: a skipped release, a declined build and a record
  // that cannot be read are Go's to judge.
  it.each([
    [noRelease, { available: false, choices: { read: true } }],
    [
      {
        ...noRelease,
        release: { version: "2.0.0", buildId: hex("a"), notes: "New" },
        declinedBuildId: hex("d"),
        choices: { skippedVersion: "2.0.0", deferredVersion: "1.9.0" },
      },
      {
        available: true,
        version: "2.0.0",
        buildId: hex("a"),
        notes: "New",
        declinedBuildId: hex("d"),
        choices: {
          read: true,
          skippedVersion: "2.0.0",
          deferredVersion: "1.9.0",
        },
      },
    ],
    [
      { ...noRelease, choices: null },
      { available: false, choices: { read: false } },
    ],
  ])("gives Go what a search found, undecided: %#", async (given, found) => {
    const wire = pipe({ discover: vi.fn(async () => given) });
    await wire.ready(choices);
    await wire.effect({ effect: "1", kind: "discover" });
    expect(await wire.answered("1")).toStrictEqual({ result: "found", found });
  });

  it.each([
    ["discover", 1_900_000_600_000, { retryAt: "1900000600000" }],
    ["download", 1_900_000_600_000, { retryAt: "1900000600000" }],
    // The refusal is known; only a time no clock can hold is left out.
    ["discover", 0.5, {}],
    ["download", -1, {}],
  ])("says when a refused %s may be asked again, %d", async (kind, at, end) => {
    const wire = pipe({
      [kind]: vi.fn(async () => ({
        ok: false,
        code: "UPDATE_RATE_LIMITED",
        retryAt: at,
      })),
    });
    await wire.ready(choices);
    await wire.effect({ effect: "1", kind });
    expect(await wire.answered("1")).toStrictEqual({
      result: "refused",
      code: "UPDATE_RATE_LIMITED",
      recovery: "unstated",
      ...end,
    });
  });

  it("keeps one progress request out, sends the newest and then answers", async () => {
    let report!: (value: unknown) => void;
    let finish!: (value: unknown) => void;
    const download = vi.fn(
      (_build: string, progress: (value: unknown) => void) =>
        new Promise((resolve) => {
          report = progress;
          finish = resolve;
        }),
    );
    const wire = pipe({ download });
    await wire.ready(choices);
    await wire.effect({ effect: "1", kind: "download" });
    const bytes = (receivedBytes: number) =>
      report({ stage: "transferring", receivedBytes, totalBytes: 10 });
    bytes(1);
    bytes(2);
    bytes(3);
    expect(wire.sent("progress")).toHaveLength(1);
    (await wire.take("progress")).reply(ok());
    const newest = await wire.take("progress");
    expect(newest.body.receivedBytes).toBe("3");
    bytes(4);
    // Neither a count that goes back nor another total is sent.
    bytes(2);
    report({ stage: "transferring", receivedBytes: 5, totalBytes: 11 });
    finish({ ok: false, code: "UPDATE_DOWNLOAD_INTERRUPTED" });
    await settle();
    expect(wire.sent("answer")).toHaveLength(0);
    newest.reply(ok());
    const last = await wire.take("progress");
    expect(last.body.receivedBytes).toBe("4");
    expect(wire.sent("answer")).toHaveLength(0);
    last.reply(ok());
    await wire.answered("1");
    bytes(6);
    expect(wire.sent("progress")).toHaveLength(3);
  });

  it("says why a kept update is still here though its restart was asked for", async () => {
    const wire = pipe({
      recover: vi.fn(async () => ({
        ok: true,
        update: ready,
        blockedBy: "UPDATE_HELPER_NOT_STARTED",
      })),
    });
    await wire.ready(choices);
    await wire.effect({ effect: "1", kind: "recover" });
    expect(await wire.answered("1")).toMatchObject({
      result: "restored",
      restored: { package: named, blockedBy: "UPDATE_HELPER_NOT_STARTED" },
    });
  });

  // Go held the limit in memory, so the next core learns it from the refusal
  // GitHub gave, not from another request.
  it("asks nothing before the end of a limit the lost core knew", async () => {
    const refusal = {
      ok: false,
      code: "UPDATE_RATE_LIMITED",
      retryAt: 5_000,
    };
    const wire = pipe({ discover: vi.fn(async () => refusal) });
    await wire.ready(choices);
    await wire.effect({ effect: "1", kind: "discover" });
    const said = await wire.answered("1");
    expect(said).toMatchObject({ retryAt: "5000" });
    await wire.publish("2", {
      ...failed("UPDATE_RATE_LIMITED", false),
      retryAt: "5000",
    });
    await wire.lose();

    const next = replaced(wire)!;
    await next.ready(choices);
    wire.ports.now!.mockReturnValue(4_999);
    await next.effect({ effect: "1", kind: "discover" });
    expect(await next.answered("1")).toStrictEqual(said);
    expect(wire.ports.discover).toHaveBeenCalledTimes(1);
    wire.ports.now!.mockReturnValue(5_000);
    await next.effect({ effect: "2", kind: "discover" });
    await next.answered("2");
    expect(wire.ports.discover).toHaveBeenCalledTimes(2);
  });

  it("drops the progress that waits behind a refused one, not the download or a later report", async () => {
    let report!: (value: unknown) => void;
    let finish!: (value: unknown) => void;
    const wire = pipe({
      download: vi.fn((_build: string, progress: typeof report) => {
        report = progress;
        return new Promise((resolve) => (finish = resolve));
      }),
    });
    await wire.ready(choices);
    await wire.effect({ effect: "1", kind: "download", buildId: hex("a") });
    report({ stage: "transferring", receivedBytes: 1, totalBytes: 10 });
    report({ stage: "transferring", receivedBytes: 2, totalBytes: 10 });
    (await wire.take("progress")).reply(
      outcome({ status: "refused", code: "update_effect_not_outstanding" }),
    );
    await settle();
    expect(wire.sent("progress")).toHaveLength(1);
    report({ stage: "transferring", receivedBytes: 3, totalBytes: 10 });
    const later = await wire.take("progress");
    expect(later.body).toMatchObject({ receivedBytes: "3" });
    later.reply(
      outcome({ status: "refused", code: "update_effect_not_outstanding" }),
    );
    await settle();
    expect(wire.sent("progress")).toHaveLength(2);
    finish({ ok: true, update: ready });
    expect(await wire.answered("1")).toStrictEqual({
      result: "staged",
      package: named,
    });
  });
});
