import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { UpdateNoticeTimeoutError } from "../../../../src/modules/release/app/installed";
import {
  atRest,
  choices,
  failed,
  type Fields,
  hex,
  holding,
  lostAt,
  lostChannel,
  noticeLost,
  offered,
  ok,
  pipe,
  quit,
  ready,
  readyView,
  replaced,
  restart,
  settle,
} from "../../../../tests/support/update-pipe";
import { UpdateDriver } from "./driver.ts";

const reads = [
  "discover",
  "readAutomaticUpdatePreference",
  "readInstallOnQuitPreference",
];

// What Go publishes before it asks for an effect.
const announcements: Record<string, Fields> = {
  discover: { phase: "checking" },
  download: { phase: "downloading" },
  prepareLocal: { phase: "downloading" },
  retain: { phase: "downloading" },
  restart: { phase: "applying", version: "2.0.0" },
  notice: offered,
  noticeSeen: offered,
  noticeFailureResolved: offered,
};

// Every command of the owner, and what it must meet once nothing takes it.
async function refusesTheOwner(driver: UpdateDriver) {
  const commands: Record<string, () => Promise<void>> = {
    check: () => driver.check(true),
    manualCheck: () => driver.manualCheck(),
    download: () => driver.download("legacy"),
    skip: () => driver.skip("legacy"),
    later: () => driver.later("legacy"),
    prepareLocal: () => driver.prepareLocal(),
    restart: () => driver.restart(),
    restartConfirmed: () => driver.restartConfirmed("2.0.0"),
    acknowledgeNotice: () => driver.acknowledgeNotice("version:2.0.0"),
  };
  for (const [name, command] of Object.entries(commands))
    await expect(command(), name).rejects.toMatchObject({
      state: "refused",
      code: "UPDATE_RESTART_REQUIRED",
    });
  const refused = { status: "refused", code: "UPDATE_RESTART_REQUIRED" };
  expect(await driver.setAutomaticUpdatePreference(true)).toEqual(refused);
  expect(await driver.setInstallOnQuitPreference(true)).toEqual(refused);
  // The timer asks for nobody.
  await driver.scheduledCheck();
}

type Wire = ReturnType<typeof pipe>;

const nothing = async () => undefined;

const unanswered: [string, Fields, (wire: Wire) => Promise<void>, Fields][] = [
  [
    "a command without its reply",
    {},
    async (wire) => {
      void wire.driver.download("legacy");
      await wire.take("download");
    },
    {},
  ],
  [
    "a publication without its reply",
    {},
    async (wire) => {
      await wire.effect({ effect: "1", kind: "publish", view: offered });
      await wire.take("answer");
    },
    {},
  ],
  [
    "an answer that no view shows yet",
    { skip: vi.fn(async () => ({ ok: true })) },
    async (wire) => {
      await wire.effect({ effect: "1", kind: "skip", buildId: hex("a") });
      wire.silent = true;
      await wire.answered("1");
    },
    {},
  ],
  [
    "a notice write that was abandoned",
    {
      noticeSeen: vi.fn(async () => {
        throw new UpdateNoticeTimeoutError();
      }),
    },
    async (wire) => {
      await wire.effect({ effect: "1", kind: "noticeSeen", key: "k" });
      await wire.answered("1");
    },
    {},
  ],
  [
    "a choice whose outcome is unknown",
    {},
    nothing,
    {
      heldAutomaticUpdatePreference: {
        status: "unknown",
        enabled: false,
        code: "UPDATE_AUTOMATIC_PREFERENCE_OUTCOME_UNKNOWN",
      },
    },
  ],
  [
    "an outcome to reconcile",
    {},
    nothing,
    { view: failed("UPDATE_VERIFICATION_RECOVERY_REQUIRED") },
  ],
  // No record holds the block, so the timer or a Quit would hand the
  // package over once more, unasked.
  ...[
    "UPDATE_HELPER_REFUSED",
    "UPDATE_HELPER_NOT_STARTED",
    "UPDATE_PREPARE_FAILED",
  ].map((blockedBy): (typeof unanswered)[number] => [
    `a final block, ${blockedBy}`,
    {},
    nothing,
    { view: { ...readyView, blockedBy } },
  ]),
  [
    // No record holds it, so the timer would install after all.
    "Later on a ready package",
    {},
    async (wire) => {
      void wire.driver.later("legacy");
      (await wire.take("later")).reply(ok());
      await settle();
    },
    { view: { ...readyView, offer: "legacy" } },
  ],
  [
    "a Quit",
    {},
    async (wire) => {
      void wire.driver.applyOnNormalQuit(quit);
      await wire.take("quit");
    },
    {},
  ],
  [
    "a close",
    {},
    async (wire) => {
      void wire.driver.close().catch(() => undefined);
      await wire.take("close");
    },
    {},
  ],
];

describe("a channel the update driver lost", () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] });
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it.each(lostAt)(
    "says what a channel lost during %s left, refuses the owner and sends nothing again",
    async (kind, port, fields, expected) => {
      let finish!: (value: unknown) => void;
      const wire = pipe();
      wire.ports[port]!.mockImplementation(
        () =>
          new Promise((resolve) => {
            finish = resolve;
          }),
      );
      wire.ports.recover!.mockImplementationOnce(async () => ({
        ok: true,
        update: ready,
      }));
      await wire.ready(choices);
      // The driver learns the package Go later names.
      await wire.effect({ effect: "1", kind: "recover" });
      await wire.answered("1");
      const announced = announcements[kind];
      if (announced) {
        wire.state = atRest({ ...choices, view: announced });
        await wire.effect({ effect: "2", kind: "publish", view: announced });
        await wire.answered("2");
      }
      await wire.effect({ effect: "3", kind, ...fields });
      expect(wire.ports[port]).toHaveBeenCalled();

      await wire.lose();
      const view = wire.driver.snapshot() as Fields;
      expect(view).toMatchObject(expected);
      expect(wire.ports.publish).toHaveBeenLastCalledWith(view);
      expect(wire.driver.ownerHandoffSafe()).toBe(reads.includes(kind));
      expect(wire.ports.cancelPending).toHaveBeenCalledTimes(1);

      const requests = wire.log.length;
      finish?.({ ok: true });
      await refusesTheOwner(wire.driver);
      await settle();
      await vi.advanceTimersByTimeAsync(60_000);
      expect(wire.log).toHaveLength(requests);
      expect(wire.driver.snapshot()).toStrictEqual(view);
      const quitting = wire.driver.close();
      if (reads.includes(kind)) await quitting;
      else
        await expect(quitting).rejects.toThrow("UPDATE_NOTICE_OUTCOME_UNKNOWN");
      expect(wire.ports.cancelPending).toHaveBeenCalledTimes(1);
    },
  );

  // No view of this phase can hold the notice; the Quit still says it.
  it("confirms no Quit after a notice lost at rest", async () => {
    let finish!: (value: unknown) => void;
    const wire = pipe({
      noticeFailureResolved: vi.fn(
        () => new Promise((resolve) => (finish = resolve)),
      ),
    });
    await wire.ready(choices);
    await wire.effect({ effect: "1", kind: "noticeFailureResolved" });
    await wire.lose();
    expect(wire.driver.snapshot()).toMatchObject(restart);
    expect(wire.driver.ownerHandoffSafe()).toBe(false);
    const rejected = expect(wire.driver.close()).rejects.toThrow(
      "UPDATE_NOTICE_OUTCOME_UNKNOWN",
    );
    finish({ ok: true });
    await rejected;
  });

  // No core, a refused open, or an engine that died before it asked anything.
  it("asks only for a restart where Go never asked for an effect", async () => {
    const wire = pipe();
    const initialized = wire.driver.initialize();
    (await wire.take("open")).reply(lostChannel);
    await initialized;
    await settle();
    expect(wire.driver.snapshot()).toMatchObject({
      phase: "unavailable",
      code: "UPDATE_RESTART_REQUIRED",
    });
    expect(wire.ports.publish).toHaveBeenLastCalledWith(wire.driver.snapshot());
    expect(wire.ports.recover).not.toHaveBeenCalled();
    // A window opened now binds to that view, and a Quit waits for nothing.
    expect(wire.driver.ownerHandoffSafe()).toBe(true);
    await refusesTheOwner(wire.driver);
    expect(wire.sent("check")).toHaveLength(0);
    await wire.driver.close();
  });

  it("no longer says that a ready package installs by itself once Go is lost", async () => {
    const wire = pipe();
    await wire.ready(choices);
    await wire.publish("1", { ...readyView, installsByItself: true });
    expect(wire.driver.snapshot()).toMatchObject({ installsByItself: true });
    // The notice is out, so the package stays shown.
    await wire.effect({ effect: "2", kind: "noticeSeen", key: "k" });
    await wire.lose();
    expect(wire.driver.snapshot()).toMatchObject({
      ...readyView,
      ...noticeLost,
    });
    expect(wire.driver.snapshot()).not.toHaveProperty("installsByItself");
  });

  // Nothing was under way, so nothing is unknown; but nothing can be asked for
  // either, and a button that does nothing would settle as applied.
  it.each([
    ["idle", { phase: "idle" }],
    ["available", offered],
    ["ready", readyView],
    ["failed", failed("UPDATE_CHECK_FAILED", false)],
  ])("asks for a restart when the core is lost at %s", async (_name, view) => {
    const wire = pipe();
    await wire.ready({ ...choices, view });
    expect(wire.driver.ownerHandoffSafe()).toBe(true);
    await wire.lose();
    expect(wire.driver.snapshot()).toMatchObject(restart);
    expect(wire.ports.publish).toHaveBeenLastCalledWith(wire.driver.snapshot());
    // A window opened now binds to that view.
    expect(wire.driver.ownerHandoffSafe()).toBe(true);
    const requests = wire.log.length;
    await refusesTheOwner(wire.driver);
    expect(wire.driver.snapshot()).toMatchObject(restart);
    expect(wire.log).toHaveLength(requests);
  });

  it.each([
    ["a recovery", failed("UPDATE_VERIFICATION_RECOVERY_REQUIRED")],
    ["an unknown outcome", failed("UPDATE_SKIP_OUTCOME_UNKNOWN", false)],
    [
      "an unknown handoff",
      { ...readyView, blockedBy: "UPDATE_HANDOFF_UNKNOWN" },
    ],
    ["an unknown notice", { ...offered, ...noticeLost }],
  ])("keeps %s that was shown when the core is lost", async (_name, view) => {
    const wire = pipe();
    await wire.ready({ ...choices, view });
    await wire.lose();
    expect(wire.driver.snapshot()).toMatchObject(view);
    expect(wire.driver.ownerHandoffSafe()).toBe(false);
    await refusesTheOwner(wire.driver);
    expect(wire.driver.snapshot()).toMatchObject(view);
  });

  it.each(lostAt)(
    "does not begin again after a core lost during %s",
    async (kind, _port, fields) => {
      const wire = await holding();
      const announced = announcements[kind];
      if (announced) await wire.publish("3", announced);
      await wire.effect({ effect: "4", kind, ...fields });
      await wire.lose();
      const view = wire.driver.snapshot();
      expect(replaced(wire)).toBeNull();
      expect(wire.driver.snapshot()).toStrictEqual(view);
      expect(wire.ports.cancelPending).toHaveBeenCalledTimes(1);
    },
  );

  it.each(unanswered)(
    "does not begin again after %s",
    async (_name, chosen, act, state) => {
      const wire = pipe(chosen);
      await wire.ready({ ...choices, ...state });
      await act(wire);
      await wire.lose();
      expect(replaced(wire)).toBeNull();
      expect(wire.ports.cancelPending).toHaveBeenCalledTimes(1);
    },
  );
});
