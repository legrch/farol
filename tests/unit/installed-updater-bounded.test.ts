import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createNoticeLane } from "../../src/apps/desktop/installed-update-runtime";
import {
  InstalledUpdater,
  UPDATE_NOTICE_TIMEOUT_MS,
  UPDATE_RECHECK_MS,
  type InstalledUpdaterPorts,
  type UpdateView,
} from "../../src/modules/release/app/installed-updater";

// A promise that never settles models the field defect: an update.* journal
// that went silent for two days while the renderer stayed on "checking".
const never = <T>(): Promise<T> => new Promise<T>(() => undefined);

function fixture(overrides: Partial<InstalledUpdaterPorts> = {}) {
  let now = 1_000;
  const published: UpdateView[] = [];
  const ports = {
    now: () => now,
    cancelPending: vi.fn(),
    recover: vi
      .fn<InstalledUpdaterPorts["recover"]>()
      .mockResolvedValue({ ok: true, update: null }),
    discover: vi
      .fn<InstalledUpdaterPorts["discover"]>()
      .mockResolvedValue({ ok: true, available: false }),
    download: vi.fn<InstalledUpdaterPorts["download"]>(),
    skip: vi.fn<InstalledUpdaterPorts["skip"]>(),
    defer: vi.fn<InstalledUpdaterPorts["defer"]>(),
    retain: vi.fn<InstalledUpdaterPorts["retain"]>().mockResolvedValue(),
    restart: vi.fn<InstalledUpdaterPorts["restart"]>(),
    restore: vi.fn().mockResolvedValue({ status: "accepted" }),
    publish: vi.fn<InstalledUpdaterPorts["publish"]>((view) => {
      published.push(view);
    }),
    ...overrides,
  } satisfies InstalledUpdaterPorts;
  return {
    ports,
    published,
    updater: new InstalledUpdater(ports),
    advance: (ms: number) => {
      now += ms;
    },
  };
}

type NoticeResult =
  Readonly<{ ok: true }> | Readonly<{ ok: false; code: string }>;
const unknown: NoticeResult = {
  ok: false,
  code: "UPDATE_NOTICE_OUTCOME_UNKNOWN",
};

// Ports wired like the installed runtime: the notice operations go through the
// release owner's bounded lane, so a stalled write rejects at the bound.
function laneFixture(overrides: Partial<InstalledUpdaterPorts> = {}) {
  const lane = createNoticeLane(UPDATE_NOTICE_TIMEOUT_MS);
  const writes = vi.fn(() => never<NoticeResult>());
  return {
    lane,
    writes,
    ...fixture({
      noticeFailureResolved: () => lane.serialize(writes, unknown),
      ...overrides,
    }),
  };
}

describe("an update check never leaves the updater stuck", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it("settles a check whose failure-notice write stalls and runs the next scheduled check", async () => {
    const f = laneFixture();
    await f.updater.initialize();

    const first = f.updater.scheduledCheck();
    await vi.advanceTimersByTimeAsync(UPDATE_NOTICE_TIMEOUT_MS + 1);
    await first;

    expect(f.published.at(-1)).toMatchObject({
      phase: "idle",
      checkedAt: 1_000,
    });
    expect(f.ports.discover).toHaveBeenCalledTimes(1);

    // busy was cleared: the next scheduled check runs discovery again. The
    // stalled write is fenced, so it is not attempted a second time.
    f.advance(UPDATE_RECHECK_MS);
    const second = f.updater.scheduledCheck();
    await vi.advanceTimersByTimeAsync(0);
    await second;
    expect(f.ports.discover).toHaveBeenCalledTimes(2);
    expect(f.published.at(-1)).toMatchObject({ phase: "idle" });
    expect(f.writes).toHaveBeenCalledTimes(1);
  });

  it("does not dispatch the notice projection once the failure-notice write timed out", async () => {
    const notice = vi.fn(async (..._args: unknown[]) => ({
      key: "k",
      seen: false,
      blockedBy: null as string | null,
    }));
    const lane = createNoticeLane(UPDATE_NOTICE_TIMEOUT_MS);
    const stalled = vi.fn(() => never<NoticeResult>());
    const f = fixture({
      noticeFailureResolved: () => lane.serialize(stalled, unknown),
      notice: (...args) =>
        lane.serialize(() => notice(...args), {
          key: "unconfirmed",
          seen: false,
          blockedBy: "UPDATE_NOTICE_OUTCOME_UNKNOWN",
        }),
      discover: vi.fn().mockResolvedValue({
        ok: true,
        available: true,
        version: "9.9.9",
        buildId: "f".repeat(64),
        deferred: false,
      }),
    });
    await f.updater.initialize();
    const check = f.updater.scheduledCheck();
    await vi.advanceTimersByTimeAsync(UPDATE_NOTICE_TIMEOUT_MS * 3);
    await check;
    expect(stalled).toHaveBeenCalledTimes(1);
    expect(notice).not.toHaveBeenCalled();
    expect(f.published.at(-1)).toMatchObject({
      phase: "available",
      notice: { blockedBy: "UPDATE_NOTICE_OUTCOME_UNKNOWN" },
    });
  });

  it("settles an acknowledgement whose write stalls", async () => {
    const lane = createNoticeLane(UPDATE_NOTICE_TIMEOUT_MS);
    const noticeSeen = vi.fn(() => never<NoticeResult>());
    const f = fixture({
      notice: vi
        .fn()
        .mockResolvedValue({ key: "k1", seen: false, blockedBy: null }),
      noticeSeen: () => lane.serialize(noticeSeen, unknown),
      discover: vi.fn().mockResolvedValue({
        ok: true,
        available: true,
        version: "9.9.9",
        buildId: "f".repeat(64),
        deferred: false,
      }),
    });
    await f.updater.initialize();
    await f.updater.check(true);
    const ack = f.updater.acknowledgeNotice("k1");
    await vi.advanceTimersByTimeAsync(UPDATE_NOTICE_TIMEOUT_MS + 1);
    await ack;
    expect(noticeSeen).toHaveBeenCalledTimes(1);
    expect(f.updater.snapshot()).toMatchObject({
      notice: {
        key: "k1",
        seen: false,
        blockedBy: "UPDATE_NOTICE_OUTCOME_UNKNOWN",
      },
    });
  });

  it("refuses the owner handoff once a notice write timed out in this lifetime", async () => {
    const f = laneFixture();
    await f.updater.initialize();
    expect(f.updater.ownerHandoffSafe()).toBe(true);
    const check = f.updater.scheduledCheck();
    await vi.advanceTimersByTimeAsync(UPDATE_NOTICE_TIMEOUT_MS + 1);
    await check;
    // The updater is idle and every other gate is quiet, but a notice write is
    // still outstanding.
    expect(f.published.at(-1)).toMatchObject({ phase: "idle" });
    expect(f.updater.ownerHandoffSafe()).toBe(false);
  });

  it("reports the closer unconfirmed after a notice timeout instead of a clean drain", async () => {
    const f = laneFixture();
    await f.updater.initialize();
    const check = f.updater.scheduledCheck();
    await vi.advanceTimersByTimeAsync(UPDATE_NOTICE_TIMEOUT_MS + 1);
    await check;
    await expect(f.updater.close()).rejects.toThrow(
      "UPDATE_NOTICE_OUTCOME_UNKNOWN",
    );
  });

  it("still closes cleanly when no notice outcome is unknown", async () => {
    const f = fixture();
    await f.updater.initialize();
    await f.updater.check(true);
    await expect(f.updater.close()).resolves.toBeUndefined();
  });
});
