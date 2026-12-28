import { expect, it } from "vitest";
import { ABOUT_PANEL_CSS, aboutPanelDocument } from "./document";

const content = {
  name: `Fa<r>&"o'l`,
  version: `1.<2>&"'`,
  builtAt: "2026-10-22T00:00:00Z",
  icon: "data:image/png;base64,AAAA",
  styleSha256: "ab+/=",
};

it("writes the whole page and escapes what it is given", () => {
  expect(aboutPanelDocument(content)).toBe(
    '<!doctype html><html lang="en"><head><meta charSet="utf-8"/><meta name="viewport" content="width=device-width,initial-scale=1"/><meta http-equiv="Content-Security-Policy" content="default-src &#x27;none&#x27;; img-src data:; style-src &#x27;sha256-ab+/=&#x27;; base-uri &#x27;none&#x27;; form-action &#x27;none&#x27;"/><title>About Fa&lt;r&gt;&amp;&quot;o&#x27;l</title><style>' +
      ABOUT_PANEL_CSS +
      '</style></head><body><main><img src="data:image/png;base64,AAAA" alt=""/><h1>Fa&lt;r&gt;&amp;&quot;o&#x27;l</h1><p>Version 1.&lt;2&gt;&amp;&quot;&#x27;</p><p class="date">October 22, 2026</p></main></body></html>',
  );
});

it("refuses an icon that is no inline image and a date that is none", () => {
  expect(() =>
    aboutPanelDocument({ ...content, icon: 'data:image/png;base64,AA" x="' }),
  ).toThrow("DESKTOP_ABOUT_ICON_INVALID");
  expect(() => aboutPanelDocument({ ...content, builtAt: "soon" })).toThrow(
    "DESKTOP_ABOUT_DATE_INVALID",
  );
});
