import { describe, expect, it, vi } from "vitest";

const constructed = vi.hoisted(() => ({
  count: 0,
  shown: 0,
  hidden: 0,
  readyToShow: null as null | (() => void),
  bounds: [] as { x: number }[],
  events: [] as string[],
  displays: new Map<string, () => void>(),
  loaded: [] as string[],
  navigate: null as
    null | ((event: { url: string; preventDefault(): void }) => void),
  focusable: [] as boolean[],
}));
vi.mock("electron", () => ({
  BrowserWindow: class {
    webContents = {
      setWindowOpenHandler: () => undefined,
      on: (
        event: string,
        listener: (event: { url: string; preventDefault(): void }) => void,
      ) => {
        if (event === "will-navigate") constructed.navigate = listener;
      },
      loadURL: (url: string) => {
        constructed.loaded.push(decodeURIComponent(url));
        return Promise.resolve();
      },
    };
    setFocusable(value: boolean) {
      constructed.focusable.push(value);
    }
    constructor() {
      constructed.count++;
    }
    once(event: string, listener: () => void) {
      if (event === "ready-to-show") constructed.readyToShow = listener;
    }
    isDestroyed() {
      return false;
    }
    isVisible() {
      return constructed.shown > constructed.hidden;
    }
    setBounds(bounds: { x: number }) {
      constructed.bounds.push(bounds);
      constructed.events.push(`bounds:${bounds.x}`);
    }
    destroy() {}
    hide() {
      constructed.hidden++;
    }
    showInactive() {
      constructed.shown++;
      constructed.events.push("show");
    }
  },
  screen: {
    on: (event: string, listener: () => void) =>
      constructed.displays.set(event, listener),
    removeListener: (event: string) => constructed.displays.delete(event),
    getCursorScreenPoint: () => ({ x: 0, y: 0 }),
    getDisplayNearestPoint: () => ({
      workArea: { x: 0, y: 0, width: 1000, height: 800 },
    }),
  },
}));

import {
  QUIT_FORCE_URL,
  createQuitProgressWindow,
  quitProgressDocument,
} from "./panel";
import { QUIT_FORCE_GRACE_MS } from "./progress";

describe("Quit progress panel", () => {
  it("renders an inert, escaped document with a strict policy", () => {
    const html = quitProgressDocument({
      title: "Farol is quitting",
      lines: ["<script>x</script>"],
      footer: "f",
      force: false,
    });
    expect(html).toContain("default-src 'none'");
    expect(html).not.toContain("<script>");
    expect(html).toContain("&lt;script&gt;");
  });

  it("renders the Force Quit button only when the view asks for it", () => {
    const base = { title: "t", lines: ["a"], footer: "f" };
    expect(quitProgressDocument({ ...base, force: false })).not.toContain(
      "Force Quit",
    );
    const html = quitProgressDocument({ ...base, force: true });
    expect(html).toContain(
      `<a class='force' href='${QUIT_FORCE_URL}'>Force Quit</a>`,
    );
    expect(html).toContain("default-src 'none'");
  });

  it("never opens a window for a Quit that finishes before the delay", () => {
    vi.useFakeTimers();
    constructed.count = 0;
    try {
      const panel = createQuitProgressWindow({
        delayMs: 1_500,
      });
      panel.observe({ stage: "drain-entered" });
      panel.observe({ stage: "exit-requested" });
      panel.dispose();
      vi.advanceTimersByTime(5_000);
      expect(constructed.count).toBe(0);
      // Late observations after dispose are ignored.
      expect(() => panel.observe({ stage: "drain-entered" })).not.toThrow();
    } finally {
      vi.useRealTimers();
    }
  });

  it("opens one window after the delay while Quit is still running", () => {
    vi.useFakeTimers();
    constructed.count = 0;
    try {
      const panel = createQuitProgressWindow({
        delayMs: 1_500,
      });
      panel.observe({ stage: "drain-entered" });
      vi.advanceTimersByTime(1_600);
      expect(constructed.count).toBe(1);
      panel.dispose();
    } finally {
      vi.useRealTimers();
    }
  });

  it("opens no window when the placement policy cannot select a display", () => {
    vi.useFakeTimers();
    constructed.count = 0;
    try {
      const panel = createQuitProgressWindow({
        delayMs: 1_500,
        placement: () => {
          throw new Error("SECONDARY_DISPLAY_UNAVAILABLE");
        },
      });
      panel.observe({ stage: "drain-entered" });
      vi.advanceTimersByTime(5_000);
      expect(constructed.count).toBe(0);
      panel.dispose();
    } finally {
      vi.useRealTimers();
    }
  });

  it("revalidates placement before the first show and hides when the display goes away", () => {
    vi.useFakeTimers();
    Object.assign(constructed, {
      count: 0,
      shown: 0,
      hidden: 0,
      readyToShow: null,
    });
    constructed.displays.clear();
    let available = true;
    try {
      const panel = createQuitProgressWindow({
        delayMs: 1_500,
        placement: () => {
          if (!available) throw new Error("DISPLAY_GONE");
          return { x: 0, y: 0, width: 380, height: 220 };
        },
      });
      panel.observe({ stage: "drain-entered" });
      vi.advanceTimersByTime(1_600);
      expect(constructed.count).toBe(1);
      available = false;
      constructed.readyToShow?.();
      expect(constructed.shown).toBe(0);
      expect(constructed.hidden).toBe(1);
      available = true;
      constructed.displays.get("display-added")?.();
      expect(constructed.shown).toBe(0);
      panel.dispose();
      expect(constructed.displays.size).toBe(0);
    } finally {
      vi.useRealTimers();
    }
  });

  it("hides an already visible panel when its display is removed", () => {
    vi.useFakeTimers();
    Object.assign(constructed, {
      count: 0,
      shown: 0,
      hidden: 0,
      readyToShow: null,
    });
    constructed.displays.clear();
    let available = true;
    try {
      const panel = createQuitProgressWindow({
        delayMs: 1_500,
        placement: () => {
          if (!available) throw new Error("DISPLAY_GONE");
          return { x: 0, y: 0, width: 380, height: 220 };
        },
      });
      panel.observe({ stage: "drain-entered" });
      vi.advanceTimersByTime(1_600);
      constructed.readyToShow?.();
      expect(constructed.shown).toBe(1);
      available = false;
      constructed.displays.get("display-removed")?.();
      expect(constructed.hidden).toBe(1);
      panel.dispose();
    } finally {
      vi.useRealTimers();
    }
  });

  it("applies fresh bounds before the first show and after a display change", () => {
    vi.useFakeTimers();
    Object.assign(constructed, {
      count: 0,
      shown: 0,
      hidden: 0,
      readyToShow: null,
      bounds: [],
      events: [],
    });
    constructed.displays.clear();
    let x = 10;
    try {
      const panel = createQuitProgressWindow({
        delayMs: 1_500,
        placement: () => ({ x, y: 0, width: 380, height: 220 }),
      });
      panel.observe({ stage: "drain-entered" });
      vi.advanceTimersByTime(1_600);
      x = 20;
      constructed.readyToShow?.();
      x = 30;
      constructed.displays.get("display-metrics-changed")?.();
      expect(constructed.events).toEqual([
        "bounds:20",
        "show",
        "bounds:30",
        "show",
      ]);
      panel.dispose();
    } finally {
      vi.useRealTimers();
    }
  });

  it("offers Force Quit after a short grace, not at the start", () => {
    vi.useFakeTimers();
    Object.assign(constructed, { count: 0, loaded: [], navigate: null });
    try {
      const panel = createQuitProgressWindow({ delayMs: 1_500 });
      panel.observe({ stage: "drain-entered" });
      vi.advanceTimersByTime(1_600);
      expect(constructed.count).toBe(1);
      expect(constructed.loaded.at(-1)).not.toContain("Force Quit");
      vi.advanceTimersByTime(3_000);
      expect(constructed.loaded.at(-1)).toContain(`href='${QUIT_FORCE_URL}'`);
      expect(constructed.loaded.at(-1)).not.toMatch(/within|minute/u);
      panel.dispose();
    } finally {
      vi.useRealTimers();
    }
  });

  it("offers Force Quit at the grace period itself, however early the timer", () => {
    vi.useFakeTimers();
    Object.assign(constructed, { count: 0, loaded: [], navigate: null });
    try {
      const armed = globalThis.setTimeout;
      vi.stubGlobal("setTimeout", (run: () => void, ms = 0) =>
        armed(run, ms > 1 ? ms - 1 : ms),
      );
      const panel = createQuitProgressWindow({ delayMs: 1_500 });
      panel.observe({ stage: "drain-entered" });
      vi.advanceTimersByTime(QUIT_FORCE_GRACE_MS);
      expect(constructed.loaded.at(-1)).toContain(`href='${QUIT_FORCE_URL}'`);
      panel.dispose();
    } finally {
      vi.unstubAllGlobals();
      vi.useRealTimers();
    }
  });

  it("does not reload an unchanged document every second", () => {
    vi.useFakeTimers();
    Object.assign(constructed, { count: 0, loaded: [], navigate: null });
    try {
      const panel = createQuitProgressWindow({ delayMs: 1_500 });
      panel.observe({ stage: "drain-entered" });
      vi.advanceTimersByTime(20_000);
      // One load before the grace period and one after it.
      expect(constructed.loaded).toHaveLength(2);
      panel.dispose();
    } finally {
      vi.useRealTimers();
    }
  });

  it("runs the Force Quit action once when the button is activated", () => {
    vi.useFakeTimers();
    Object.assign(constructed, { count: 0, loaded: [], navigate: null });
    try {
      const onForce = vi.fn();
      const panel = createQuitProgressWindow({ delayMs: 1_500, onForce });
      panel.observe({ stage: "drain-entered" });
      vi.advanceTimersByTime(5_000);
      const prevented: string[] = [];
      const click = (url: string) =>
        constructed.navigate?.({
          url,
          preventDefault: () => prevented.push(url),
        });
      click("https://example.com/");
      click("data:text/html,ignored");
      expect(onForce).not.toHaveBeenCalled();
      click(QUIT_FORCE_URL);
      click(QUIT_FORCE_URL);
      expect(onForce).toHaveBeenCalledTimes(1);
      expect(prevented).toContain(QUIT_FORCE_URL);
      panel.dispose();
    } finally {
      vi.useRealTimers();
    }
  });

  it("ignores Force Quit before the button is offered and after dispose", () => {
    vi.useFakeTimers();
    Object.assign(constructed, { count: 0, loaded: [], navigate: null });
    try {
      const onForce = vi.fn();
      const panel = createQuitProgressWindow({ delayMs: 1_500, onForce });
      panel.observe({ stage: "drain-entered" });
      vi.advanceTimersByTime(1_600);
      constructed.navigate?.({ url: QUIT_FORCE_URL, preventDefault() {} });
      expect(onForce).not.toHaveBeenCalled();
      vi.advanceTimersByTime(4_000);
      panel.dispose();
      constructed.navigate?.({ url: QUIT_FORCE_URL, preventDefault() {} });
      expect(onForce).not.toHaveBeenCalled();
    } finally {
      vi.useRealTimers();
    }
  });

  it("shows the button at the 3 s grace itself, not at the next refresh", () => {
    vi.useFakeTimers();
    Object.assign(constructed, { count: 0, loaded: [], navigate: null });
    try {
      const panel = createQuitProgressWindow({ delayMs: 1_500 });
      panel.observe({ stage: "drain-entered" });
      vi.advanceTimersByTime(2_999);
      expect(constructed.loaded.at(-1)).not.toContain("Force Quit");
      vi.advanceTimersByTime(1);
      expect(constructed.loaded.at(-1)).toContain(`href='${QUIT_FORCE_URL}'`);
      panel.dispose();
    } finally {
      vi.useRealTimers();
    }
  });

  it("measures the Force Quit grace on a monotonic clock, not the wall clock", () => {
    vi.useFakeTimers();
    Object.assign(constructed, { count: 0, loaded: [], navigate: null });
    try {
      const panel = createQuitProgressWindow({ delayMs: 1_500 });
      panel.observe({ stage: "drain-entered" });
      vi.advanceTimersByTime(1_600);
      // The wall clock jumps an hour forward: the button must not appear early.
      vi.setSystemTime(Date.now() + 3_600_000);
      vi.advanceTimersByTime(900);
      expect(constructed.loaded.at(-1)).not.toContain("Force Quit");
      // And a jump back must not delay it past the real 3 s.
      vi.setSystemTime(Date.now() - 7_200_000);
      vi.advanceTimersByTime(500);
      expect(constructed.loaded.at(-1)).toContain(`href='${QUIT_FORCE_URL}'`);
      panel.dispose();
    } finally {
      vi.useRealTimers();
    }
  });
});
