import { act, createRef } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import { bootstrap, fixture } from "../../../../tests/renderer/fixture";
import { WindowController } from "../../../../src/ui/renderer/controller";
import { Toolbar } from "./toolbar";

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
          fullCheck={{
            intent: undefined,
            run: vi.fn(),
            said: "Full check sent. View ChatGPT.",
            step: undefined,
          }}
        />,
      ),
    );
  c.navigate({ area: "home" });
  await render();
  expect(host.querySelector("strong")!.textContent).toBe("Home");
  expect(host.querySelector('[aria-label="More checks"]')).toBeNull();
  c.navigate({ area: "chatgpt" });
  await render();
  expect(host.querySelector('[aria-label="More checks"]')).not.toBeNull();
  expect(host.textContent).toContain("Full check sent. View ChatGPT.");
  await act(async () => root.unmount());
  c.dispose();
});
