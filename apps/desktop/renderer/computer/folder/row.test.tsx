import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import type { Commands, Folder } from "./model";
import { FolderRow } from "./row";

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
  const show = (ready: boolean) => {
    const commands: Commands = { ready, held: null, note: null };
    act(() =>
      root.render(
        createElement(FolderRow, { folder, commands, onUpdate, onRemove }),
      ),
    );
  };
  show(false);
  const [recheck, remove] = host.querySelectorAll("button");
  const select = host.querySelector("select")!;
  act(() => {
    select.value = "write";
    select.dispatchEvent(new Event("change", { bubbles: true }));
  });
  const commands = host.querySelector("input")!;
  act(() => commands.click());
  show(true);
  act(() => commands.click());
  act(() => recheck!.click());
  act(() => remove!.click());
  expect(onUpdate.mock.calls).toEqual([
    [{ access: "write" }],
    [{ commands: "workspace", filePolicy: "approved-roots-v1" }],
    [{ commands: "none" }],
    [],
  ]);
  expect(onRemove).toHaveBeenCalledOnce();
  act(() => root.unmount());
  host.remove();
});
