import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it } from "vitest";
import { EngineLine } from "./EngineLine";

(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;

it("says the engine is being started again only while it is", () => {
  const host = document.createElement("div");
  const root = createRoot(host);
  act(() => root.render(<EngineLine state="restarting" restarts={0} />));
  expect(host.textContent).toContain("Starting it again");
  act(() => root.render(<EngineLine state={undefined} restarts={0} />));
  expect(host.textContent).toBe("");
  act(() => root.unmount());
});
