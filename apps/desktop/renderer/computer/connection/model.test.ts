import { describe, expect, it } from "vitest";
import type { WindowSnapshot } from "../../../../../src/ui/renderer/contract";
import {
  connectionPresentation,
  connectPage,
  draftChanged,
  recoveryClaim,
  stoppable,
} from "./model";

describe("the recovery claim of a key", () => {
  it("names none where no fence stands", () => {
    expect(
      recoveryClaim({
        intents: {},
        configuration: null,
      } as unknown as WindowSnapshot),
    ).toEqual({});
  });
});

const snapshot = {
  status: "current",
  runtime: "ready",
  buildId: "build",
  evidence: null,
  activity: [],
  update: { phase: "idle" },
  intents: {},
  configuration: null,
} as unknown as WindowSnapshot;
const connector = {
  tunnelId: null,
  credential: "absent",
  runtime: null,
  tunnelClient: null,
} as unknown as Parameters<typeof connectPage>[0]["connector"];
const page = (change: Partial<Parameters<typeof connectPage>[0]> = {}) =>
  connectPage({
    snapshot,
    connector,
    local: [],
    tunnelId: "",
    keyTyped: false,
    keyValid: false,
    busy: false,
    result: null,
    resuming: false,
    allowed: true,
    pauseReason: null,
    ...change,
  });

describe("the page that connects this Mac", () => {
  it("counts a typed key or another tunnel as a draft", () => {
    expect(draftChanged(connector, "", false)).toBe(false);
    expect(draftChanged(connector, "", true)).toBe(true);
    expect(draftChanged(connector, "tunnel", false)).toBe(true);
  });

  it("names the field that is wrong once something is typed", () => {
    expect(page().invalidField).toBeNull();
    expect(page({ tunnelId: "bad tunnel" }).invalidField).toBe("tunnel");
    const key = page({ tunnelId: "synthetic-tunnel", keyTyped: true });
    expect(key.invalidField).toBe("key");
    expect(key.fieldError).toBe(
      "Paste the complete key without spaces or line breaks.",
    );
    expect(key.connect).toMatchObject({
      disabled: true,
      describedBy: "connection-field-error",
    });
  });

  it("says what holds Connect", () => {
    const paused = page({ allowed: false, pauseReason: "Paused." });
    expect(paused.pause).toBe("Paused.");
    expect(paused.connect?.describedBy).toBe("connection-blocked");
    expect(page({ allowed: false }).connect?.describedBy).toBe(
      "setup-gate-cause",
    );
    expect(page().connect?.describedBy).toBe("connection-next");
    expect(page({ busy: true }).connect).toMatchObject({
      label: "Connecting…",
      describedBy: undefined,
    });
  });

  it("offers Disconnect to a change that means to connect again", () => {
    expect(page().disconnect).toBeNull();
    expect(page({ resuming: true }).disconnect).toBe("Disconnect");
    expect(stoppable(snapshot, [], false)).toBe(false);
    expect(stoppable(snapshot, [], true)).toBe(true);
  });

  it("presents nothing as connected without the engine", () => {
    expect(
      connectionPresentation({ ...snapshot, engine: "stopped" }),
    ).toMatchObject({ connected: false, attention: true });
  });
});
