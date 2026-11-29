import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  InstalledUpdater,
  UPDATE_DISCOVER_TIMEOUT_MS,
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

describe("an update check never leaves the updater stuck", () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it("settles a check whose failure-notice write never returns and runs the next scheduled check", async () => {
    const f = fixture({
      noticeFailureResolved: vi.fn(() => never<{ ok: true }>()),
    });
    await f.updater.initialize();

    const first = f.updater.scheduledCheck();
    await vi.advanceTimersByTimeAsync(UPDATE_NOTICE_TIMEOUT_MS + 1);
    await first;

    // The renderer received the real result, not a stale "checking".
    const last = f.published.at(-1);
    expect(last).toMatchObject({ phase: "idle", checkedAt: 1_000 });
    expect(f.ports.discover).toHaveBeenCalledTimes(1);

    // busy was cleared: the next scheduled check runs discovery again.
    f.advance(UPDATE_RECHECK_MS);
    const second = f.updater.scheduledCheck();
    await vi.advanceTimersByTimeAsync(UPDATE_NOTICE_TIMEOUT_MS + 1);
    await second;
    expect(f.ports.discover).toHaveBeenCalledTimes(2);
    expect(f.published.at(-1)).toMatchObject({ phase: "idle" });
  });

  it("shows the new view before the notice write is awaited", async () => {
    const f = fixture({
      noticeFailureResolved: vi.fn(() => never<{ ok: true }>()),
    });
    await f.updater.initialize();
    void f.updater.scheduledCheck();
    // Notice I/O is still pending: no timer has been advanced.
    await vi.advanceTimersByTimeAsync(0);
    expect(f.published.map((v) => v.phase)).toContain("idle");
  });

  it("fences notices as outcome-unknown after a notice timeout and never retries the write", async () => {
    const notice = vi.fn(() => never<never>());
    const noticeFailureResolved = vi.fn(() => never<{ ok: true }>());
    const f = fixture({
      noticeFailureResolved,
      notice,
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
    expect(noticeFailureResolved).toHaveBeenCalledTimes(1);
    // The failure-notice write timed out, so the notice stays fenced and the
    // notice projection is never dispatched into the same stuck queue.
    expect(notice).not.toHaveBeenCalled();
    expect(f.published.at(-1)).toMatchObject({
      phase: "available",
      notice: { blockedBy: "UPDATE_NOTICE_OUTCOME_UNKNOWN" },
    });
  });

  it("settles a check whose discovery never returns and runs the next scheduled check", async () => {
    const f = fixture({
      discover: vi
        .fn<InstalledUpdaterPorts["discover"]>()
        .mockImplementationOnce(() => never())
        .mockResolvedValue({ ok: true, available: false }),
    });
    await f.updater.initialize();

    const first = f.updater.scheduledCheck();
    await vi.advanceTimersByTimeAsync(UPDATE_DISCOVER_TIMEOUT_MS + 1);
    await first;
    expect(f.published.at(-1)).toMatchObject({
      phase: "failed",
      code: "UPDATE_CHECK_FAILED",
      recoveryRequired: false,
    });

    f.advance(UPDATE_RECHECK_MS);
    const second = f.updater.scheduledCheck();
    await vi.advanceTimersByTimeAsync(0);
    await second;
    expect(f.ports.discover).toHaveBeenCalledTimes(2);
    expect(f.published.at(-1)).toMatchObject({ phase: "idle" });
  });

  it("settles an acknowledgement whose notice write never returns so close() cannot wait forever", async () => {
    const noticeSeen = vi.fn(() => never<{ ok: true }>());
    const f = fixture({
      notice: vi.fn().mockResolvedValue({ key: "k1", seen: false }),
      noticeSeen,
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
    expect(f.published.at(-1)).toMatchObject({ notice: { key: "k1" } });

    const ack = f.updater.acknowledgeNotice("k1");
    const closed = f.updater.close();
    let closedSettled = false;
    void closed.then(() => {
      closedSettled = true;
    });
    await vi.advanceTimersByTimeAsync(UPDATE_NOTICE_TIMEOUT_MS - 1);
    expect(closedSettled).toBe(false);
    await vi.advanceTimersByTimeAsync(2);
    await ack;
    await closed;
    expect(noticeSeen).toHaveBeenCalledTimes(1);
    expect(f.updater.snapshot()).toMatchObject({
      notice: {
        key: "k1",
        seen: false,
        blockedBy: "UPDATE_NOTICE_OUTCOME_UNKNOWN",
      },
    });
  });
});
