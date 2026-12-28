import { act, createElement, type ReactElement } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it } from "vitest";
import { Group } from "./group";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

const mounted: { unmount(): void; host: HTMLElement }[] = [];
afterEach(() => {
  for (const m of mounted.splice(0)) {
    act(() => m.unmount());
    m.host.remove();
  }
});
function mount(node: ReactElement) {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  act(() => root.render(node));
  mounted.push({ unmount: () => root.unmount(), host });
  return host;
}
describe("Group", () => {
  it("renders a labelled section with a heading", () => {
    const host = mount(createElement(Group, { title: "T", children: "body" }));
    const section = host.querySelector("section.settings-group");
    expect(section?.getAttribute("aria-label")).toBe("T");
    expect(section?.querySelector("h3")?.textContent).toBe("T");
    expect(section?.textContent).toBe("Tbody");
  });
  it("omits the heading but keeps the label when showTitle is false", () => {
    const host = mount(
      createElement(Group, { title: "T", showTitle: false, children: "body" }),
    );
    expect(host.querySelector("h3")).toBeNull();
    expect(host.querySelector("section")?.getAttribute("aria-label")).toBe("T");
  });
});
