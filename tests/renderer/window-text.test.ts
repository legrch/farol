// The window's text follows the reader's font size, and a state the collapsed
// sidebar shows without words differs by shape as well as by colour.
import { readFileSync } from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";

const read = (file: string) =>
  readFileSync(path.resolve(import.meta.dirname, "../..", file), "utf8");

describe("the window's styles", () => {
  it.each([
    "src/ui/renderer/shell.css",
    "src/ui/renderer/home.css",
    "src/ui/renderer/setup.css",
    "apps/desktop/renderer/recovery/view.css",
  ])("sizes no text in pixels: %s", (file) => {
    expect(
      read(file).match(/\bfont(-size)?:\s*(\n\s*)?[\d.]+px[^;]*;/gu) ?? [],
    ).toEqual([]);
  });

  it.each(["false", "true"])(
    "shapes the connection dot apart when connected is %s",
    (connected) => {
      expect(read("src/ui/renderer/shell.css")).toContain(
        `.rail-connection[data-connected="${connected === "true"}"]`,
      );
      expect(read("src/ui/renderer/shell.css")).toMatch(
        /\.rail-connection\[data-connected="false"\] \.connection-dot \{[^}]*border:/u,
      );
    },
  );
});
