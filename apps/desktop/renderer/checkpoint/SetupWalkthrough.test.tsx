import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it } from "vitest";
import { SetupWalkthrough } from "./SetupWalkthrough";

(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;

it.each([
  ["tunnel", "Create a tunnel", "Copy both here"],
  ["chatgpt", "Settings → Connectors", "Test in ChatGPT"],
] as const)("walks the %s instructions within bounds", (kind, first, last) => {
  const host = document.createElement("div");
  const root = createRoot(host);
  act(() => root.render(<SetupWalkthrough kind={kind} openLink={null} />));
  const button = (label: string) =>
    host.querySelector<HTMLButtonElement>(`[aria-label="${label}"]`);
  const heading = () => host.querySelector("h4")!.textContent;
  expect(heading()).toBe(`1. ${first}`);
  expect(button("Previous instruction")).toBeNull();
  act(() => button("Next instruction")!.click());
  act(() => button("Next instruction")!.click());
  expect(heading()).toBe(`3. ${last}`);
  expect(button("Next instruction")).toBeNull();
  expect(
    host.querySelectorAll('[aria-current="step"]')[0]?.textContent,
  ).toContain(last);
  act(() => button("Previous instruction")!.click());
  expect(heading()).toMatch(/^2\./u);
  act(() => root.unmount());
});
