import assert from "node:assert/strict";
import { once } from "node:events";
import fs from "node:fs/promises";
import path from "node:path";

export async function finishPreview(attempt, report, output = process) {
  const terminal = await attempt.finish(report.status, {
    cases: report.cases,
    productAgentQualification: report.productAgentQualification,
    blockedCases: report.blockedCases,
    skippedCases: report.skippedCases,
    report,
  });
  output.exitCode = ["PASS", "SELECTED"].includes(terminal.status) ? 0 : 1;
  output.stdout.write(
    JSON.stringify({ ...report, status: terminal.status }, null, 2) + "\n",
  );
}

export async function ownStartup(
  instance,
  captureGroup,
  ready,
  stopGroup,
  attempt,
) {
  const child = instance.application.process();
  try {
    instance.ownedProcessGroup = captureGroup(child.pid);
    return await ready(instance);
  } catch (error) {
    attempt.recordFailure("startup", error);
    try {
      if (instance.ownedProcessGroup !== child.pid) await stopExactChild(child);
      await stopGroup(instance, "startup.abort-unready", child.pid);
      // A forced stop with a live marker has an unknown drain outcome.
      const marker = path.join(
        instance.userData,
        "farol-state",
        "running.json",
      );
      const absent = await fs.lstat(marker).then(
        () => false,
        (failure) => {
          if (failure.code !== "ENOENT") throw failure;
          return true;
        },
      );
      if (absent) {
        assert.equal(
          await fs.realpath(instance.isolatedHome),
          instance.isolatedHome,
        );
        assert.ok(
          path.basename(instance.isolatedHome).startsWith("farol-e2e-home-"),
        );
        assert.equal(path.dirname(instance.userData), instance.isolatedHome);
        await fs.rm(instance.isolatedHome, { recursive: true, force: true });
      }
    } catch (cleanup) {
      throw new AggregateError(
        [error, cleanup],
        "E2E_STARTUP_CLEANUP_UNKNOWN",
        { cause: error },
      );
    }
    throw error;
  }
}

async function deadline(promise, message, ms) {
  let timer;
  try {
    return await Promise.race([
      promise,
      new Promise((_, reject) => {
        timer = setTimeout(() => reject(new Error(message)), ms);
      }),
    ]);
  } finally {
    clearTimeout(timer);
  }
}

function exited(child) {
  return child.exitCode !== null || child.signalCode !== null;
}

async function stopExactChild(child) {
  if (!child.pid || exited(child)) return;
  const exit = once(child, "exit");
  child.kill("SIGKILL");
  await deadline(exit, "E2E_CHILD_EXIT_UNKNOWN", 5000);
}

export async function stopLegacyFixture({
  child,
  isolatedHome,
  temporaryRoot,
}) {
  const removeProfile = async () => {
    const real = path.resolve(isolatedHome);
    assert.equal(path.dirname(real), temporaryRoot);
    assert.ok(
      real.startsWith(
        `${temporaryRoot}${path.sep}farol-legacy-lifecycle-fixture-`,
      ),
    );
    await fs.rm(real, { recursive: true, force: true });
  };
  let forced;
  if (!exited(child) && child.pid) {
    try {
      const exit = once(child, "exit");
      if (child.connected) child.send("shutdown", () => {});
      await deadline(exit, "LEGACY_FIXTURE_STOP_TIMEOUT", 2000);
    } catch (error) {
      forced = error;
      await stopExactChild(child);
    }
  }
  await removeProfile();
  if (forced) throw forced;
  assert.equal(child.signalCode, null);
  assert.equal(child.exitCode, 0);
}

export async function readyLegacyFixture(child, isolatedHome, temporaryRoot) {
  const controller = new AbortController();
  const options = { signal: controller.signal };
  try {
    const [ready] = await deadline(
      Promise.race([
        once(child, "message", options),
        once(child, "exit", options).then(([code, signal]) => {
          throw new Error(`LEGACY_FIXTURE_EXITED:${code}:${signal}`);
        }),
      ]),
      "LEGACY_FIXTURE_START_TIMEOUT",
      10000,
    );
    assert.deepEqual(
      { kind: ready.kind, pid: ready.pid },
      { kind: "legacy-fixture.ready", pid: child.pid },
    );
    assert.ok(
      Number.isSafeInteger(ready.port) && ready.port > 0 && ready.port <= 65535,
    );
    return { child, isolatedHome, temporaryRoot, port: ready.port };
  } catch (error) {
    try {
      await stopLegacyFixture({ child, isolatedHome, temporaryRoot });
    } catch (cleanup) {
      throw new AggregateError(
        [error, cleanup],
        "LEGACY_FIXTURE_START_FAILED",
        { cause: error },
      );
    }
    throw error;
  } finally {
    controller.abort();
  }
}
