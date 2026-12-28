// The window sizes no text in pixels, which readies it for a text size setting
// (none exists), and the connection dot says its state by shape as by colour.
import { readFileSync } from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";

const read = (file: string) =>
  readFileSync(path.resolve(import.meta.dirname, "../..", file), "utf8");

describe("the window's styles", () => {
  it.each([
    "apps/desktop/renderer/shell/shell.css",
    "apps/desktop/renderer/pages/home/home.css",
    "apps/desktop/renderer/pages/setup/setup.css",
    "apps/desktop/renderer/chat/archive/archive.css",
    "apps/desktop/renderer/computer/activity/activity.css",
    "apps/desktop/renderer/computer/folder/folder.css",
    "apps/desktop/renderer/computer/connection/connection.css",
    "apps/desktop/renderer/computer/check/check.css",
    "apps/desktop/renderer/release/update/update.css",
  ])("sizes no text in pixels: %s", (file) => {
    expect(read(file).match(/\bfont(-size)?:[^;{}]*\dpx/gu) ?? []).toEqual([]);
  });

  it("shapes the connection dot apart from its colour", () => {
    const css = read("apps/desktop/renderer/shell/shell.css");
    expect(css).toMatch(
      /\.rail-connection\[data-connected="false"\] \.connection-dot \{[^}]*border:/u,
    );
    expect(css).toMatch(
      /\.rail-connection\[data-attention="true"\] \.connection-dot \{[^}]*border-radius: 1px/u,
    );
  });
});
