import { expect, it, vi } from "vitest";

const styles = vi.hoisted(() => [] as string[]);
vi.mock("electron", () => ({
  BrowserWindow: class {
    private gone = false;
    webContents = {
      setWindowOpenHandler: () => {},
      on: () => {},
      loadURL: () => Promise.resolve(),
      insertCSS: (css: string) => (styles.push(css), Promise.resolve("key")),
    };
    once() {}
    isDestroyed() {
      return this.gone;
    }
    destroy() {
      this.gone = true;
    }
  },
}));
const { openStartupSplash, startupSplashHtml, READING_SAID_AFTER_MS } =
  await import("./splash");

it("renders a static, script-free startup page with the brand mark", () => {
  const html = startupSplashHtml("Farol", "data:image/png;base64,AAAA");
  expect(html).toContain("Starting Farol…");
  expect(html).toContain('src="data:image/png;base64,AAAA"');
  expect(html).toContain("default-src 'none'");
  expect(html).not.toMatch(/<script/iu);
});

it("escapes the title and drops a non-PNG icon", () => {
  const html = startupSplashHtml('<b>"x"</b>', 'javascript:alert(1)"');
  expect(html).toContain("&lt;b&gt;&quot;x&quot;&lt;/b&gt;");
  expect(html).not.toContain("<img");
  expect(html).not.toContain("javascript:");
});

it("holds the reading sentence in the page and keeps it hidden", () => {
  const html = startupSplashHtml("Farol", "data:image/png;base64,AAAA");
  expect(html).toContain(
    "Farol is reading its history, which can take a while.",
  );
  expect(html).toContain(".reading{visibility:hidden}");
});

it("shows the reading sentence once, only for a start that reads long", () => {
  const now = vi.spyOn(performance, "now").mockReturnValue(100);
  const options = { title: "Farol", width: 1, height: 1, iconDataUrl: "" };
  const splash = openStartupSplash(options);
  now.mockReturnValue(100 + READING_SAID_AFTER_MS - 1);
  splash.reading();
  expect(styles).toEqual([]);
  now.mockReturnValue(100 + READING_SAID_AFTER_MS);
  splash.reading();
  splash.reading();
  expect(styles).toEqual([".reading{visibility:visible !important}"]);
  splash.close();
  const closed = openStartupSplash(options);
  closed.close();
  now.mockReturnValue(100 + 10 * READING_SAID_AFTER_MS);
  closed.reading();
  expect(styles).toHaveLength(1);
  now.mockRestore();
});
