import { act, createRef } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { bootstrap, fixture } from "../../../../tests/renderer/fixture";
import { WindowController } from "../../../../src/ui/renderer/controller";
import { Stage } from "./stage";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

it("says a window is not current, and is inert under a sheet", async () => {
  const f = fixture();
  vi.mocked(f.api.bootstrap).mockResolvedValue(bootstrap());
  const c = new WindowController(f.api);
  await c.start();
  c.navigate({ area: "home" });
  const host = document.createElement("div");
  const root = createRoot(host);
  await act(async () =>
    root.render(
      <Stage
        snapshot={{
          ...c.getSnapshot(),
          status: "unavailable",
          overlay: "search",
        }}
        facade={c}
        retained={[]}
        onInputsChanged={vi.fn()}
        filter="all"
        onFilter={vi.fn()}
        heading={createRef<HTMLHeadingElement>()}
      />,
    ),
  );
  const main = host.querySelector("main")!;
  expect(main.hasAttribute("inert")).toBe(true);
  expect(main.textContent).toContain("Farol state is unavailable.");
  await act(async () => root.unmount());
  c.dispose();
});
