import { readFileSync } from "node:fs";
import { describe, expect, it, vi } from "vitest";
import {
  announceDrainedQuit,
  desktopLifetimePipes,
  DRAINED_QUIT_FRAME,
} from "./lifetime";

describe("drained Quit announcement", () => {
  it("sends exactly the bytes the Go launcher recognizes", () => {
    const go = readFileSync(
      new URL(
        "../../../../../apps/engine/modules/release/infra/native/desktop/lifetime_darwin.go",
        import.meta.url,
      ),
      "utf8",
    );
    const literal = /var quitFrame = \[\]byte\(`([^`]+)`\)/u.exec(go)?.[1];
    expect(literal).toBeDefined();
    expect(DRAINED_QUIT_FRAME).toBe(`${literal}\n`);
  });

  it("sends nothing outside the launcher lifetime", () => {
    const previous = process.env.FAROL_DESKTOP_LIFETIME;
    delete process.env.FAROL_DESKTOP_LIFETIME;
    try {
      const write = vi.fn();
      expect(announceDrainedQuit(write)).toBe(false);
      expect(write).not.toHaveBeenCalled();
      expect(desktopLifetimePipes()).toBeUndefined();
    } finally {
      if (previous !== undefined) process.env.FAROL_DESKTOP_LIFETIME = previous;
    }
  });
});
