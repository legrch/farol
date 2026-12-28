import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { expect, it } from "vitest";
import { folderWindow } from "../../../../../tests/fixtures/folders";
import { hold } from "./flow";
import { useFlowResumes } from "./resumes";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

it("shows a page that a folder flow owes the connection, and when it ends", () => {
  const w = folderWindow();
  const Page = () => String(useFlowResumes(w.facade));
  const host = document.createElement("div");
  const root = createRoot(host);
  act(() => root.render(createElement(Page)));
  expect(host.textContent).toBe("false");
  act(() => hold(w.flow, true, () => true));
  expect(host.textContent).toBe("true");
  act(() => hold(w.flow, false));
  expect(host.textContent).toBe("false");
  act(() => root.unmount());
});
