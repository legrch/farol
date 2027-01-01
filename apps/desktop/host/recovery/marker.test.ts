import { execFileSync, spawn } from "node:child_process";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it } from "vitest";
import {
  MAX_RUN_MARKER_BYTES,
  RUN_MARKER_FILE_NAME,
  RunMarkerSchema,
  SAME_BOOT_TOLERANCE_MS,
  classifyRunMarker,
  currentBootTimeMs,
  processAlive,
  readProcessStart,
  readRunMarker,
  removeRunMarker,
  runMarkerPath,
  sameBoot,
  writeOwnedRunMarker,
} from "./marker";

const roots: string[] = [];
// Any whole-second epoch instant; the tests never depend on the machine's
// real boot time, which a sandbox may refuse to report.
const BOOT = 1_758_000_000_000;
const startedAt = "2026-09-20T10:00:00.000Z";
// The opaque `ps -o lstart=` token the writer recorded for itself.
const START = "Sat Sep 20 10:00:00 2026";
// The same pid on the same boot after the number was handed out again.
const REUSED_START = "Sat Sep 20 13:20:41 2026";
const now = Date.parse(startedAt);

afterEach(async () => {
  await Promise.all(
    roots
      .splice(0)
      .map((root) => fs.rm(root, { recursive: true, force: true })),
  );
});

// The state root as the desktop names it, not yet created: the writer owns
// its creation like every other store does.
async function stateRoot(): Promise<string> {
  const root = await fs.mkdtemp(path.join(os.tmpdir(), "farol-marker-"));
  roots.push(root);
  return path.join(root, "farol-state");
}

async function exitedChildPid(): Promise<number> {
  const child = spawn(process.execPath, ["-e", "process.exit(0)"], {
    stdio: "ignore",
  });
  await new Promise<void>((resolve) => child.once("close", () => resolve()));
  if (child.pid === undefined) throw new Error("child had no pid");
  return child.pid;
}

describe("run marker", () => {
  it.each(["file", "directory", "dangling symlink"])(
    "refuses any pending recovery %s before publishing a coreless or Go run",
    async (kind) => {
      const root = await stateRoot();
      await fs.mkdir(root, { recursive: true, mode: 0o700 });
      const pending = path.join(root, "go-core.empty-recovery.pending");
      if (kind === "file")
        await fs.writeFile(pending, "retained unknown intent", { mode: 0o600 });
      else if (kind === "directory") await fs.mkdir(pending);
      else await fs.symlink(path.join(root, "absent-target"), pending);
      const before = await fs.lstat(pending);
      await expect(
        writeOwnedRunMarker(root, {
          pid: 4242,
          now,
          bootTime: BOOT,
          processStart: START,
        }),
      ).rejects.toThrow("DESKTOP_EMPTY_RECOVERY_PENDING");
      await expect(fs.lstat(runMarkerPath(root))).rejects.toMatchObject({
        code: "ENOENT",
      });
      expect(await fs.readdir(root)).toEqual([
        "go-core.empty-recovery.pending",
      ]);
      const after = await fs.lstat(pending);
      expect([after.dev, after.ino, after.size, after.mtimeMs]).toEqual([
        before.dev,
        before.ino,
        before.size,
        before.mtimeMs,
      ]);
    },
  );

  it("does not replace the retained failed run when recovery is pending", async () => {
    const root = await stateRoot();
    await writeOwnedRunMarker(root, {
      pid: 4242,
      now,
      bootTime: BOOT,
      processStart: START,
    });
    const original = await fs.readFile(runMarkerPath(root));
    const before = await fs.lstat(runMarkerPath(root));
    await fs.writeFile(
      path.join(root, "go-core.empty-recovery.pending"),
      "retained unknown intent",
      { mode: 0o600 },
    );
    await expect(
      writeOwnedRunMarker(root, {
        pid: 4343,
        now: now + 1000,
        bootTime: BOOT,
        processStart: REUSED_START,
      }),
    ).rejects.toThrow("DESKTOP_EMPTY_RECOVERY_PENDING");
    expect(await fs.readFile(runMarkerPath(root))).toEqual(original);
    expect((await fs.lstat(runMarkerPath(root))).ino).toBe(before.ino);
  });

  it("treats a failed pending-marker inspection as unreadable, never absent", async () => {
    const root = await stateRoot();
    await fs.writeFile(root, "invalid state directory", { mode: 0o600 });
    await expect(
      writeOwnedRunMarker(root, {
        pid: 4242,
        now,
        bootTime: BOOT,
        processStart: START,
      }),
    ).rejects.toMatchObject({ code: "ENOTDIR" });
    expect(await fs.readFile(root, "utf8")).toBe("invalid state directory");
  });

  it("writes a private regular marker with the documented shape and replaces the one a previous run left", async () => {
    const root = await stateRoot();
    const { marker: first } = await writeOwnedRunMarker(root, {
      pid: 4242,
      now,
      bootTime: BOOT,
      processStart: START,
    });
    expect(first).toEqual({
      schema: 1,
      pid: 4242,
      startedAt,
      bootTime: BOOT,
      processStart: START,
    });
    const file = runMarkerPath(root);
    const info = await fs.lstat(file);
    expect(info.isFile()).toBe(true);
    expect(info.isSymbolicLink()).toBe(false);
    expect(info.mode & 0o077).toBe(0);
    expect((await fs.stat(root)).mode & 0o777).toBe(0o700);
    const bytes = await fs.readFile(file, "utf8");
    expect(bytes).toBe(`${JSON.stringify(first)}\n`);
    expect(RunMarkerSchema.safeParse(JSON.parse(bytes)).success).toBe(true);
    expect(await readRunMarker(root)).toEqual({
      status: "read",
      marker: first,
    });

    // A crash leaves the marker; the next start replaces it with its own,
    // and a writer that could not read the boot time records that.
    const { marker: second } = await writeOwnedRunMarker(root, {
      pid: 4343,
      now,
      bootTime: null,
      processStart: null,
    });
    expect(await readRunMarker(root)).toEqual({
      status: "read",
      marker: second,
    });
    expect((await fs.readdir(root)).sort()).toEqual([RUN_MARKER_FILE_NAME]);
  });

  it("refuses a relative root, an invalid pid, and replacing anything that is not a private regular file", async () => {
    await expect(
      writeOwnedRunMarker("relative", {
        pid: 1,
        now,
        bootTime: BOOT,
        processStart: START,
      }),
    ).rejects.toThrow("RUN_MARKER_ROOT_NOT_ABSOLUTE");
    const root = await stateRoot();
    await expect(
      writeOwnedRunMarker(root, {
        pid: 0,
        now,
        bootTime: BOOT,
        processStart: START,
      }),
    ).rejects.toThrow();
    await fs.mkdir(root, { recursive: true, mode: 0o700 });
    await fs.mkdir(runMarkerPath(root));
    await expect(
      writeOwnedRunMarker(root, {
        pid: 1,
        now,
        bootTime: BOOT,
        processStart: START,
      }),
    ).rejects.toThrow("RUN_MARKER_UNSAFE");
  });

  it("removes only the marker this pid wrote", async () => {
    const root = await stateRoot();
    await writeOwnedRunMarker(root, {
      pid: 4242,
      now,
      bootTime: BOOT,
      processStart: START,
    });
    expect(await removeRunMarker(root, 9_999)).toEqual({
      removed: false,
      reason: "OTHER_PID",
    });
    expect(await readRunMarker(root)).toMatchObject({ status: "read" });
    expect(await removeRunMarker(root, 4242)).toEqual({ removed: true });
    expect(await readRunMarker(root)).toEqual({ status: "absent" });
    expect(await removeRunMarker(root, 4242)).toEqual({
      removed: false,
      reason: "ABSENT",
    });
  });

  it("reads with the private-file discipline the promotion reader applies, and leaves what it cannot read in place", async () => {
    const root = await stateRoot();
    await fs.mkdir(root, { recursive: true, mode: 0o700 });
    const file = runMarkerPath(root);
    const valid = {
      schema: 1,
      pid: 4242,
      startedAt,
      bootTime: BOOT,
      processStart: START,
    };
    const cases: Array<[string, string, number]> = [
      ["CORRUPT", "{not json", 0o600],
      ["MALFORMED", JSON.stringify({ schema: 1, pid: 4242 }), 0o600],
      // A marker written before the process-start binding existed: not
      // classified from a pid alone, reported unreadable instead.
      [
        "MALFORMED",
        JSON.stringify({ schema: 1, pid: 4242, startedAt, bootTime: BOOT }),
        0o600,
      ],
      ["MALFORMED", JSON.stringify({ ...valid, extra: true }), 0o600],
      [
        "MALFORMED",
        JSON.stringify({ ...valid, startedAt: "2026-09-20T10:00:00Z" }),
        0o600,
      ],
      ["UNKNOWN_VERSION", JSON.stringify({ ...valid, schema: 2 }), 0o600],
      ["UNSAFE", JSON.stringify(valid), 0o644],
      [
        "OVERSIZED",
        `${" ".repeat(MAX_RUN_MARKER_BYTES)}${JSON.stringify(valid)}`,
        0o600,
      ],
    ];
    for (const [reason, text, mode] of cases) {
      await fs.rm(file, { force: true });
      await fs.writeFile(file, text, { mode });
      expect(await readRunMarker(root), reason).toEqual({
        status: "unreadable",
        reason,
      });
      expect(await removeRunMarker(root, 4242), reason).toEqual({
        removed: false,
        reason,
      });
      await expect(fs.lstat(file), reason).resolves.toBeDefined();
    }
    await fs.rm(file, { force: true });
    const outside = path.join(path.dirname(root), "outside.json");
    await fs.writeFile(outside, JSON.stringify(valid), { mode: 0o600 });
    await fs.symlink(outside, file);
    expect(await readRunMarker(root)).toEqual({
      status: "unreadable",
      reason: "SYMLINK",
    });
    expect(await removeRunMarker(root, 4242)).toEqual({
      removed: false,
      reason: "SYMLINK",
    });
    await expect(fs.lstat(file)).resolves.toBeDefined();
    await expect(fs.readFile(outside, "utf8")).resolves.toBe(
      JSON.stringify(valid),
    );
  });

  it("classifies a marker: a dead pid is a crash on any boot, a live pid is running only on the same boot, an unknown boot is never guessed", () => {
    const marker = {
      schema: 1 as const,
      pid: 4242,
      startedAt,
      bootTime: BOOT,
      processStart: START,
    };
    const alive = () => true;
    const dead = () => false;
    // The writer's own process is still the one wearing this pid.
    const same = () => START;
    expect(
      classifyRunMarker(marker, {
        bootTime: BOOT,
        isAlive: alive,
        processStart: same,
      }),
    ).toBe("running");
    expect(
      classifyRunMarker(marker, {
        bootTime: BOOT + SAME_BOOT_TOLERANCE_MS,
        isAlive: alive,
        processStart: same,
      }),
    ).toBe("running");
    expect(
      classifyRunMarker(marker, {
        bootTime: BOOT - SAME_BOOT_TOLERANCE_MS,
        isAlive: alive,
        processStart: same,
      }),
    ).toBe("running");
    expect(
      classifyRunMarker(marker, {
        bootTime: BOOT + SAME_BOOT_TOLERANCE_MS + 1,
        isAlive: alive,
        processStart: same,
      }),
    ).toBe("crashed");
    expect(
      classifyRunMarker(marker, {
        bootTime: BOOT - 86_400_000,
        isAlive: alive,
        processStart: same,
      }),
    ).toBe("crashed");
    expect(
      classifyRunMarker(marker, {
        bootTime: BOOT,
        isAlive: dead,
        processStart: same,
      }),
    ).toBe("crashed");
    expect(
      classifyRunMarker(marker, {
        bootTime: null,
        isAlive: alive,
        processStart: same,
      }),
    ).toBe("boot_unknown");
    expect(
      classifyRunMarker(
        { ...marker, bootTime: null },
        { bootTime: BOOT, isAlive: alive, processStart: same },
      ),
    ).toBe("boot_unknown");
    expect(
      classifyRunMarker(
        { ...marker, bootTime: null },
        { bootTime: null, isAlive: dead, processStart: same },
      ),
    ).toBe("crashed");
    expect(sameBoot(BOOT, null)).toBe(false);
    expect(sameBoot(null, BOOT)).toBe(false);
  });

  // S35-H1-3. A pid is unique only while its process lives: the kernel hands
  // the same number out again within one boot, so a marker left by a crash
  // could name a pid that now belongs to a shell or a daemon, and the boot
  // time alone would call the crashed generation "running" for as long as
  // that unrelated process lives.
  it("S35-H1-3 a live pid with a different token cannot authorize another generation", () => {
    const marker = {
      schema: 1 as const,
      pid: 4242,
      startedAt,
      bootTime: BOOT,
      processStart: START,
    };
    const probe = { bootTime: BOOT, isAlive: () => true };

    // A reused pid and a legacy marker recorded under a different timezone
    // cannot be distinguished by the rendered ps token alone.
    expect(
      classifyRunMarker(marker, { ...probe, processStart: () => REUSED_START }),
    ).toBe("boot_unknown");
    // Only an exact match on the writer's own recorded token is running.
    expect(
      classifyRunMarker(marker, { ...probe, processStart: () => START }),
    ).toBe("running");
    // A canonical-looking legacy marker may still have used another timezone.
    expect(
      classifyRunMarker(marker, {
        ...probe,
        processStart: () => `${START} `,
      }),
    ).toBe("boot_unknown");
  });

  it("keeps a live marker from a legacy locale unconfirmed instead of calling it a crash", () => {
    const marker = {
      schema: 1 as const,
      pid: 4242,
      startedAt,
      bootTime: BOOT,
      processStart: "Sat 20 Sep 10:00:00 2026",
    };
    expect(
      classifyRunMarker(marker, {
        bootTime: BOOT,
        isAlive: () => true,
        processStart: () => START,
      }),
    ).toBe("boot_unknown");
    expect(
      classifyRunMarker(marker, {
        bootTime: BOOT,
        isAlive: () => false,
        processStart: () => START,
      }),
    ).toBe("crashed");
  });

  it("S35-H1-3 never guesses when either side's process start time is unreadable", () => {
    const marker = {
      schema: 1 as const,
      pid: 4242,
      startedAt,
      bootTime: BOOT,
      processStart: START,
    };
    const probe = { bootTime: BOOT, isAlive: () => true };

    // `ps` is unavailable, or answers nothing for a pid that is alive.
    expect(
      classifyRunMarker(marker, { ...probe, processStart: () => null }),
    ).toBe("boot_unknown");
    // The writer could not read its own start time.
    expect(
      classifyRunMarker(
        { ...marker, processStart: null },
        { ...probe, processStart: () => START },
      ),
    ).toBe("boot_unknown");
    // A dead pid still needs no reading at all.
    expect(
      classifyRunMarker(
        { ...marker, processStart: null },
        { bootTime: BOOT, isAlive: () => false, processStart: () => null },
      ),
    ).toBe("crashed");
  });

  it("S35-H1-3 reads this process's own start time from ps, the same token twice, and nothing for a pid that never ran", async () => {
    const mine = readProcessStart(process.pid);
    // A sandbox may deny `ps`; that yields null, which is the documented
    // outcome and is classified `boot_unknown`, never guessed.
    if (mine !== null) {
      expect(mine.length).toBeGreaterThan(0);
      expect(readProcessStart(process.pid)).toBe(mine);
      // pid 1 exists on every macOS and started before this process did.
      expect(readProcessStart(1)).not.toBe(mine);
    }
    expect(readProcessStart(await exitedChildPid())).toBeNull();
    expect(readProcessStart(0)).toBeNull();
    expect(readProcessStart(-1)).toBeNull();
    expect(readProcessStart(1.5)).toBeNull();
  });

  it("liveness: this process is alive, an exited child is not, and a process this user may not signal counts as alive", async () => {
    expect(processAlive(process.pid)).toBe(true);
    expect(processAlive(await exitedChildPid())).toBe(false);
    // pid 1 exists on every macOS and is not signalable by an ordinary
    // user: `kill(1, 0)` is EPERM, and EPERM must read as alive.
    expect(processAlive(1)).toBe(true);
  });

  it.skipIf(process.platform !== "darwin")(
    "reads the same process-start identity regardless of the app locale",
    () => {
      const args = ["-o", "lstart=", "-p", String(process.pid)];
      const canonical = execFileSync("/bin/ps", args, {
        encoding: "utf8",
        env: { PATH: "/usr/bin:/bin", LC_ALL: "C" },
      }).trim();
      const previous = process.env.LC_ALL;
      try {
        process.env.LC_ALL = "en_GB.UTF-8";
        expect(readProcessStart(process.pid)).toBe(canonical);
      } finally {
        if (previous === undefined) delete process.env.LC_ALL;
        else process.env.LC_ALL = previous;
      }
    },
  );

  it.skipIf(process.platform !== "darwin")(
    "uses the system timezone even when the app has a custom timezone",
    () => {
      const previous = process.env.TZ;
      try {
        process.env.TZ = "Pacific/Honolulu";
        const canonical = execFileSync(
          "/bin/ps",
          ["-o", "lstart=", "-p", String(process.pid)],
          {
            encoding: "utf8",
            env: { PATH: "/usr/bin:/bin", LC_ALL: "C" },
          },
        ).trim();
        expect(readProcessStart(process.pid)).toBe(canonical);
      } finally {
        if (previous === undefined) delete process.env.TZ;
        else process.env.TZ = previous;
      }
    },
  );

  it("derives the boot time in whole seconds from the uptime, and reports null when the uptime cannot be read", () => {
    const instant = 1_000_000_000_000;
    expect(currentBootTimeMs(instant, () => 3_600)).toBe(instant - 3_600_000);
    expect(currentBootTimeMs(instant, () => 3_600.4)).toBe(instant - 3_600_000);
    expect(currentBootTimeMs(instant + 499, () => 3_600)).toBe(
      instant - 3_600_000,
    );
    expect(
      currentBootTimeMs(instant, () => {
        throw new Error("uv_uptime returned EPERM");
      }),
    ).toBeNull();
    expect(currentBootTimeMs(instant, () => Number.NaN)).toBeNull();
    expect(currentBootTimeMs(instant, () => -1)).toBeNull();
    expect(currentBootTimeMs(1_000, () => 5)).toBeNull();
    // The real reader: whole seconds, not in the future, stable across two
    // readings. A sandbox that denies the uptime sysctl yields null, which
    // is the documented outcome, not a failure of this test.
    const real = currentBootTimeMs();
    if (real !== null) {
      expect(real % 1_000).toBe(0);
      expect(real).toBeLessThanOrEqual(Date.now());
      expect(sameBoot(real, currentBootTimeMs())).toBe(true);
    }
  });
});

// ps prints a start time in the zone of the machine at the time of reading, so
// after the owner changes zone the writer reads differently while it runs.
describe("run marker after a time zone change", () => {
  const marker = {
    schema: 1 as const,
    pid: 4242,
    startedAt: "2026-12-20T11:42:07.512Z",
    bootTime: BOOT,
    processStart: "Sun Dec 20 14:42:06 2026", // written at UTC+3
  };
  const classify = (utc: string | null, written = marker) =>
    classifyRunMarker(written, {
      bootTime: BOOT,
      isAlive: () => true,
      // Moved to UTC-4 since.
      processStart: (_pid, zone) => (zone ? utc : "Sun Dec 20 07:42:06 2026"),
    });

  it("still knows its own writer", () => {
    expect(classify("Sun Dec 20 11:42:06 2026")).toBe("running");
    expect(
      classify("Sun Dec  6 11:42:06 2026", {
        ...marker,
        startedAt: "2026-12-06T11:42:07.512Z",
        processStart: "Sun Dec  6 17:27:06 2026",
      }),
    ).toBe("running");
  });

  it("refuses a different or unreadable start", () => {
    for (const utc of [
      "Sun Dec 20 11:42:07 2026",
      "Sun Dec 20 12:00:00 2026",
      "",
      null,
    ])
      expect(classify(utc)).toBe("boot_unknown");
    expect(
      classify("Sun Dec 20 11:42:06 2026", {
        ...marker,
        processStart: "birth",
      }),
    ).toBe("boot_unknown");
    // A marker written long after its process cannot say which quarter hour.
    expect(
      classify("Sun Dec 20 11:42:06 2026", {
        ...marker,
        startedAt: "2026-12-20T12:42:07.512Z",
      }),
    ).toBe("boot_unknown");
  });

  it("reads the start in UTC from ps when asked", (context) => {
    const utc = readProcessStart(process.pid, "UTC0");
    context.skip(utc === null, "a sandbox denies ps");
    const started = Date.now() - process.uptime() * 1_000;
    expect(Math.abs(Date.parse(`${utc!} UTC`) - started)).toBeLessThan(5_000);
  });
});
