import { describe, expect, it, vi } from "vitest";
import type { Intent } from "../../../../../src/ui/renderer/contract";
import { readConfirmation } from "./confirm";

function fixture(observed: Partial<Intent> | null) {
  const log: unknown[] = [];
  const port = {
    busy: { current: false },
    reading: { current: false },
    refreshing: (value: boolean) => void log.push(value),
    told: (sentence: string | null) => void log.push(sentence),
    refresh: vi.fn(async () => observed as Intent | null),
  };
  return { port, log };
}

describe("reading the saved confirmation", () => {
  it.each([
    [
      { state: "applied" as const },
      "Status updated from this Dev’s saved confirmation.",
    ],
    [
      {
        state: "refused" as const,
        code: "CONNECTOR_ATTACHMENT_NOT_FOUND",
      },
      "No confirmation has reached this Dev. The earlier test remains unconfirmed.",
    ],
    [
      { state: "unknown" as const },
      "The status read could not be confirmed. The saved attempt has been kept; it will not be repeated.",
    ],
    [
      null,
      "Status refreshed. No new confirmation is available; no message was sent.",
    ],
  ])("tells what %j means", async (observed, said) => {
    const f = fixture(observed);
    await readConfirmation(f.port);
    expect(f.log).toEqual([true, null, said, false]);
    expect(f.port.reading.current).toBe(false);
  });

  it.each(["busy", "reading"] as const)(
    "reads nothing while %s",
    async (key) => {
      const f = fixture(null);
      f.port[key].current = true;
      await readConfirmation(f.port);
      expect(f.port.refresh).not.toHaveBeenCalled();
      expect(f.log).toEqual([]);
    },
  );

  it("lets go when the read fails", async () => {
    const f = fixture(null);
    f.port.refresh.mockRejectedValueOnce(new Error("bridge"));
    await expect(readConfirmation(f.port)).rejects.toThrow("bridge");
    expect(f.log).toEqual([true, null, false]);
    expect(f.port.reading.current).toBe(false);
  });
});
