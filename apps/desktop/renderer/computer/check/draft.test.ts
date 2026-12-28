import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { expect, it } from "vitest";
import { useAppName } from "./draft";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

it("follows the saved name until it is edited", () => {
  let type: (name: string) => void = () => {};
  const Page = ({ saved }: { saved: string }) => {
    const [name, setName] = useAppName(saved);
    type = setName;
    return name;
  };
  const host = document.createElement("div");
  const root = createRoot(host);
  const show = (saved: string) =>
    act(() => root.render(createElement(Page, { saved })));
  show("Farol");
  show("Farol Dev");
  expect(host.textContent).toBe("Farol Dev");
  act(() => type("Mine"));
  show("Farol");
  expect(host.textContent).toBe("Mine");
  act(() => root.unmount());
});
