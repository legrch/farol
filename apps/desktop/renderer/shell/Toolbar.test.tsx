import { act, createRef } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { bootstrap, fixture } from "../../../../tests/renderer/fixture";
import { WindowController } from "../window/controller";
import { Toolbar } from "./Toolbar";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

it("titles the page and keeps the chat's controls to the ChatGPT page", async () => {
  const f = fixture();
  vi.mocked(f.api.bootstrap).mockResolvedValue(bootstrap());
  const c = new WindowController(f.api);
  await c.start();
  const host = document.createElement("div");
  const root = createRoot(host);
  const render = () =>
    act(async () =>
      root.render(
        <Toolbar
          snapshot={c.getSnapshot()}
          facade={c}
          expanded
          compact={false}
          filter="all"
          heading={createRef<HTMLHeadingElement>()}
        />,
      ),
    );
  c.navigate({ area: "home" });
  await render();
  expect(host.querySelector("strong")!.textContent).toBe("Home");
  expect(host.querySelector(".connection-test-control")).toBeNull();
  c.navigate({ area: "chatgpt" });
  await render();
  expect(
    host.querySelector(".connection-test-control button")?.textContent,
  ).toBe("Ping");
  await act(async () => root.unmount());
  c.dispose();
});
