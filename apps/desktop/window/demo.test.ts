import { describe, expect, it } from "vitest";
import { demoPage } from "./demo";

const prefix = "data:text/html;charset=utf-8,";

describe("demo task page", () => {
  it("is a self-contained document that may load and run nothing", () => {
    const url = demoPage("Demo · Harbor research stream");
    expect(url.startsWith(prefix)).toBe(true);
    const html = decodeURIComponent(url.slice(prefix.length));
    expect(html).toContain("default-src 'none'; style-src 'unsafe-inline'");
    expect(html).toContain("<h1>Demo · Harbor research stream</h1>");
    expect(html).toContain("Nothing runs here.");
    expect(html).not.toMatch(/<script|https?:|connect-src/u);
  });

  it("keeps a label as text", () => {
    const html = decodeURIComponent(demoPage(`<b a="1">&`));
    expect(html).toContain("<h1>&lt;b a=&quot;1&quot;&gt;&amp;</h1>");
    expect(html).not.toContain("<b a=");
  });
});
