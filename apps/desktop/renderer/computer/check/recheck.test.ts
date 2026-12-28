import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import type { Destination } from "../../contract/destination";
import type { RendererFacade } from "../../contract/facade";
import { useRecheck } from "./recheck";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

it("reads the saved confirmation once per visit and binding", async () => {
  const facade = {} as RendererFacade;
  const destination = { area: "setup" } as unknown as Destination;
  const check = vi.fn(async () => {});
  const wanted = {
    waiting: true,
    pending: true as boolean | undefined,
    observable: true,
    binding: "a",
  };
  const Page = (props: { at: Destination; what: typeof wanted }) => {
    useRecheck(facade, props.at, props.what, check);
    return null;
  };
  const visit = async (change = {}, at = destination) => {
    const root = createRoot(document.createElement("div"));
    await act(async () =>
      root.render(createElement(Page, { at, what: { ...wanted, ...change } })),
    );
    act(() => root.unmount());
  };
  await visit({ waiting: false });
  await visit({ pending: undefined });
  await visit({ observable: false });
  expect(check).not.toHaveBeenCalled();
  await visit();
  await visit();
  expect(check).toHaveBeenCalledTimes(1);
  await visit({ binding: "b" });
  await visit({ binding: "b" }, { ...destination });
  expect(check).toHaveBeenCalledTimes(3);
});
