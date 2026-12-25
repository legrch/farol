import fs from "node:fs/promises";
import path from "node:path";
import { expect, it, vi } from "vitest";
import { tunnelFixture } from "../support/tunnel";

it("observes the exited tunnel from Go before stopping what it still owns", async () => {
  // Real disposable processes and frames: no tunnel, credential, app or
  // provider. The client serves its own readiness on loopback.
  const fixture = await tunnelFixture("farol-tunnel-terminal-");
  const { runtime, observed } = fixture;
  try {
    const release = path.join(fixture.root, "exit-tunnel");
    const input = await fixture.select(
      "publish();\n" +
        `setInterval(() => { if (fs.existsSync(${JSON.stringify(release)})) process.exit(0); }, 20);\n` +
        "setTimeout(() => process.exit(0), 20000);\n",
    );
    const runtimeGeneration = await fixture.start(input);
    expect(runtime.getTunnelObservation()).toBeNull();
    expect(await runtime.check(runtimeGeneration)).toMatchObject({
      healthy: true,
      polling: { runtimeGeneration },
    });
    await fs.writeFile(release, "exit\n", { mode: 0o600 });
    await vi.waitFor(
      () =>
        expect(runtime.getTunnelObservation()).toEqual({
          state: "exited",
          runtimeGeneration,
        }),
      { timeout: 5_000, interval: 20 },
    );
    await vi.waitFor(() =>
      expect(observed).toContainEqual({
        source: "connector-tunnel",
        event: "exit",
        code: "CONNECTOR_TUNNEL_EXIT",
        state: "observed",
        phase: "active",
        runtimeGeneration,
        exitCode: 0,
        signal: null,
        forced: false,
      }),
    );
    expect(runtime.isRunning()).toBe(true);
    expect(await runtime.check(runtimeGeneration)).toEqual({
      healthy: false,
      code: "CONNECTOR_TUNNEL_EXITED",
    });
    await fixture.stop();
    expect(runtime.isRunning()).toBe(false);
    expect(runtime.getTunnelObservation()).toBeNull();
  } finally {
    await fixture.remove();
  }
}, 120_000);
