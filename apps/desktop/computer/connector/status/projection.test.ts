import { describe, expect, it } from "vitest";
import cases from "../../../../../tests/fixtures/connection-link-cases.json";
import type { ConnectionSeen } from "../../../engine/bridge/computer/connection";
import {
  connectionChecking,
  connectionRuntime,
  statusBody,
} from "./projection";

describe("statusBody", () => {
  it("ignores the revision so only a real change differs", () => {
    expect(statusBody({ state: "ok", revision: 1 })).toBe(
      statusBody({ state: "ok", revision: 9 }),
    );
    expect(statusBody({ state: "ok", revision: 1 })).not.toBe(
      statusBody({ state: "lost", revision: 1 }),
    );
  });
});

const core = (seen: object, backendAvailable = true) => ({
  backendAvailable,
  connection: { seen: seen as ConnectionSeen },
});

describe("connectionRuntime", () => {
  // The same cases that the real engine and the window are tested against.
  for (const row of cases)
    it(`${row.step}: ${row.link}`, () => {
      expect(connectionRuntime(core(row.observed), row.startupChecking)).toBe(
        row.link,
      );
    });

  it("is restoring while Go's own start is under way", () => {
    expect(connectionRuntime(core({ starting: true }), false)).toBe(
      "restoring",
    );
  });

  it("is resuming while Go gives the connection back, whatever else holds", () => {
    const seen = { starting: true, restoring: true };
    expect(connectionRuntime(core(seen), true)).toBe("resuming");
    // The client of that start is this core's process before it reports.
    expect(connectionRuntime(core({ ...seen, running: true }), false)).toBe(
      "resuming",
    );
    expect(
      connectionRuntime(core({ running: true, restoring: true }), false),
    ).toBe("running");
  });

  it("never says running of a client whose start has not ended", () => {
    const seen = { running: true, starting: true };
    expect(connectionRuntime(core(seen), false)).toBe("restoring");
  });

  it("never says running of a core that is gone or was never seen", () => {
    expect(connectionRuntime(core({ running: true }, false), false)).toBe(
      "stopped",
    );
    expect(connectionRuntime(null, false)).toBe("stopped");
    expect(connectionRuntime(null, true)).toBe("restoring");
  });
});

describe("connectionChecking", () => {
  it.each([
    [false, false, false],
    [true, false, true],
    [false, true, true],
  ])("launch %s, admission %s", (launch, admission, checking) => {
    expect(
      connectionChecking(
        () => launch,
        () => admission,
      ),
    ).toBe(checking);
  });
});
