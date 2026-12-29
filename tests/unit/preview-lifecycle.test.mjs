import { EventEmitter } from "node:events";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import {
  finishPreview,
  ownStartup,
  readyLegacyFixture,
} from "../e2e/lib/preview-lifecycle.mjs";
import { openEvidenceAttempt } from "../../tooling/evidence-attempt.mjs";

let root;
beforeEach(async () => {
  root = await fs.realpath(
    await fs.mkdtemp(path.join(os.tmpdir(), "farol-preview-test-")),
  );
});
afterEach(async () => {
  vi.useRealTimers();
  await fs.rm(root, { recursive: true, force: true });
});

it.each(["PASS", "SELECTED"])(
  "propagates a terminal downgrade from %s",
  async (status) => {
    const attempt = await openEvidenceAttempt(root, {
      lane: "development-build",
      input: {},
    });
    await fs.writeFile(attempt.path("empty.png"), "");
    const output = { stdout: { write: vi.fn() }, exitCode: 0 };
    await finishPreview(attempt, { status, cases: ["sample"] }, output);
    const report = JSON.parse(
      await fs.readFile(attempt.path("report.json"), "utf8"),
    );
    expect(report.status).toBe("FAIL");
    expect(attempt.terminal.status).toBe("FAIL");
    expect(attempt.terminal.byproducts.map(({ path }) => path)).toContain(
      "report.json",
    );
    expect(output.exitCode).toBe(1);
    expect(output.stdout.write).toHaveBeenCalledOnce();
    expect(JSON.parse(output.stdout.write.mock.calls[0][0])).toEqual(report);
  },
);

it.each([false, true])(
  "owns a failed firstWindow before readiness, marker=%s",
  async (marker) => {
    const isolatedHome = await fs.mkdtemp(path.join(root, "farol-e2e-home-"));
    const userData = path.join(isolatedHome, "profile");
    await fs.mkdir(path.join(userData, "farol-state"), { recursive: true });
    if (marker)
      await fs.writeFile(
        path.join(userData, "farol-state", "running.json"),
        "unknown",
      );
    const application = {
      process: () => ({ pid: 42 }),
      firstWindow: vi.fn().mockRejectedValue(new Error("firstWindow")),
    };
    const attempt = { recordFailure: vi.fn() };
    const stop = vi.fn(async (instance) => {
      expect(instance.ownedProcessGroup).toBe(42);
      expect(await fs.stat(isolatedHome)).toBeDefined();
    });
    const capture = vi.fn((pid) => pid);
    await expect(
      ownStartup(
        { application, isolatedHome, userData },
        capture,
        () => application.firstWindow(),
        stop,
        attempt,
      ),
    ).rejects.toThrow("firstWindow");
    expect(capture.mock.invocationCallOrder[0]).toBeLessThan(
      application.firstWindow.mock.invocationCallOrder[0],
    );
    expect(stop).toHaveBeenCalledOnce();
    expect(attempt.recordFailure).toHaveBeenCalledOnce();
    expect(await fs.readdir(root)).toEqual(
      marker ? [path.basename(isolatedHome)] : [],
    );
  },
);

it.each(["timeout", "malformed"])(
  "reaps the exact Legacy fixture on %s before ready",
  async (failure) => {
    const home = await fs.mkdtemp(
      path.join(root, "farol-legacy-lifecycle-fixture-"),
    );
    vi.useFakeTimers();
    const child = Object.assign(new EventEmitter(), {
      pid: 42,
      signalCode: null,
      exitCode: null,
      connected: true,
      send: vi.fn(),
      kill: vi.fn((signal) => {
        child.signalCode = signal;
        child.emit("exit", null, signal);
      }),
    });
    const startup = readyLegacyFixture(child, home, root);
    const rejected = expect(startup).rejects.toThrow(
      /LEGACY_FIXTURE_START_FAILED/u,
    );
    if (failure === "malformed") child.emit("message", { kind: "wrong" });
    await vi.advanceTimersByTimeAsync(12001);
    await rejected;
    expect(child.send).toHaveBeenCalledWith("shutdown", expect.any(Function));
    expect(child.kill).toHaveBeenCalledWith("SIGKILL");
    expect(await fs.readdir(root)).toEqual([]);
  },
);

it("retains startup evidence when the owned group cannot be confirmed gone", async () => {
  const isolatedHome = await fs.mkdtemp(path.join(root, "farol-e2e-home-"));
  const userData = path.join(isolatedHome, "profile");
  const application = { process: () => ({ pid: 42 }) };
  const failed = ownStartup(
    { application, isolatedHome, userData },
    (pid) => pid,
    async () => {
      throw new Error("shell");
    },
    async () => {
      throw new Error("group still alive");
    },
    { recordFailure: vi.fn() },
  );
  await expect(failed).rejects.toThrow("E2E_STARTUP_CLEANUP_UNKNOWN");
  expect(await fs.stat(isolatedHome)).toBeDefined();
});
