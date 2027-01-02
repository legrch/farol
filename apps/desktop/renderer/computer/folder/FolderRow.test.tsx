import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import type { Folder } from "./model";
import { FolderRow } from "./FolderRow";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

const folder: Folder = {
  workspaceId: "one",
  name: "project",
  root: "/approved/project",
  access: { value: "read", held: null },
  checked: true,
  unchecked: null,
  check: null,
  writableByOthers: false,
  remove: null,
};

it("asks for the change that each control stands for", () => {
  const onUpdate = vi.fn();
  const onRemove = vi.fn();
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  act(() =>
    root.render(createElement(FolderRow, { folder, onUpdate, onRemove })),
  );
  const [recheck, remove] = host.querySelectorAll("button");
  const select = host.querySelector("select")!;
  act(() => {
    select.value = "write";
    select.dispatchEvent(new Event("change", { bubbles: true }));
  });
  act(() => recheck!.click());
  act(() => remove!.click());
  expect(onUpdate.mock.calls).toEqual([[{ access: "write" }], []]);
  expect(onRemove).toHaveBeenCalledOnce();
  act(() => root.unmount());
  host.remove();
});
