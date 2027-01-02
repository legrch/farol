import fs from "node:fs";
import { expect, it } from "vitest";
import { ABOUT_PANEL_CSS } from "../../apps/desktop/shell/document";
it.each([
  [
    "shell",
    "apps/desktop/renderer/shell/Toolbar.tsx",
    "apps/desktop/renderer/shell/shell.css",
  ],
])(
  "%s declares a title drag region with interactive controls excluded",
  (kind, view, css) => {
    expect(fs.readFileSync(view!, "utf8")).toContain(
      `data-window-drag-region="${kind}"`,
    );
    const style = fs.readFileSync(css!, "utf8");
    expect(style).toContain("-webkit-app-region: drag");
    expect(style).toContain("-webkit-app-region: no-drag");
  },
);
it("About declares draggable top chrome with controls excluded", () => {
  expect(ABOUT_PANEL_CSS).toContain("-webkit-app-region:drag");
  expect(ABOUT_PANEL_CSS).toContain("-webkit-app-region:no-drag");
});
it("embedded provider and sign-in popup window kinds retain native draggable titlebars", () => {
  const source = [
    "apps/desktop/chatgpt/surface/surface.ts",
    "apps/desktop/chatgpt/surface/harden.ts",
  ]
    .map((file) => fs.readFileSync(file, "utf8"))
    .join("\n");
  expect(source.match(/titleBarStyle: "default"/gu)).toHaveLength(2);
  expect(source.match(/frame: true/gu)?.length).toBeGreaterThanOrEqual(2);
});
