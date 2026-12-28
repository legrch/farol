// The window sizes no text in pixels, which readies it for a text size setting
// (none exists), and the connection dot says its state by shape as by colour.
import { readFileSync } from "node:fs";
import path from "node:path";
import { describe, expect, it } from "vitest";
// @ts-expect-error Tooling deliberately runs as plain JavaScript.
import * as contract from "../../tooling/build-contract.mjs";

const sheets: readonly string[] = contract.WINDOW_STYLE_SHEETS;

const read = (file: string) =>
  readFileSync(path.resolve(import.meta.dirname, "../..", file), "utf8");

describe("the window's styles", () => {
  it.each(sheets)("sizes no text in pixels: %s", (file) => {
    expect(read(file).match(/\bfont(-size)?:[^;{}]*\dpx/gu) ?? []).toEqual([]);
  });

  it("shapes the connection dot apart from its colour", () => {
    const css = read("apps/desktop/renderer/shell/sidebar.css");
    expect(css).toMatch(
      /\.rail-connection\[data-connected="false"\] \.connection-dot \{[^}]*border:/u,
    );
    expect(css).toMatch(
      /\.rail-connection\[data-attention="true"\] \.connection-dot \{[^}]*border-radius: 1px/u,
    );
  });
});
