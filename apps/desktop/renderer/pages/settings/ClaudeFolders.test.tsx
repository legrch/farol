import { act, type ComponentProps } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, expect, it, vi } from "vitest";
import { ClaudeFolders } from "./ClaudeFolders";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

type Props = ComponentProps<typeof ClaudeFolders>;
const folders: Props["folders"] = [
  { workspaceId: "a", name: "Books", root: "/Books", access: "read" },
  { workspaceId: "b", name: "Projects", root: "/Projects", access: "write" },
];
const selected: Props["selected"] = [
  { workspaceId: "a", access: "read" },
  { workspaceId: "b", access: "read" },
];
const host = document.createElement("div");
let root: ReturnType<typeof createRoot>;
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

function mount(selection = selected) {
  document.body.append(host);
  root = createRoot(host);
  const onChange = vi.fn();
  const onAddFolder = vi.fn();
  function render(items: Props["selected"], available = folders) {
    act(() =>
      root.render(
        <ClaudeFolders
          folders={available}
          selected={items}
          onChange={onChange}
          onAddFolder={onAddFolder}
        />,
      ),
    );
  }
  render(selection);
  const summary = host.querySelector("summary")!;
  act(() => summary.click());
  return { onChange, onAddFolder, render, summary };
}

it("offers only the available access and updates one folder in the whole choice", () => {
  const { onChange } = mount();
  expect(host.querySelector("h3")?.textContent).toBe("Folders");
  const [books, projects] = host.querySelectorAll("select");
  expect(books!.getAttribute("aria-label")).toBe("Books");
  expect([...books!.options].map((o) => o.text)).toEqual(["Read only"]);
  expect([...projects!.options].map((o) => o.text)).toEqual([
    "Read only",
    "Read and write",
  ]);
  act(() => {
    projects!.value = "write";
    projects!.dispatchEvent(new Event("change", { bubbles: true }));
  });
  expect(onChange).toHaveBeenCalledExactlyOnceWith([
    selected[0],
    { workspaceId: "b", access: "write" },
  ]);
  expect(projects!.value).toBe("read");
});

it("checks existing folders, adds in ID order with read access and opens Add folder…", () => {
  const { onChange, onAddFolder } = mount(selected.slice(1));
  expect(host.querySelector("details")?.open).toBe(true);
  const [books, projects] = host.querySelectorAll<HTMLInputElement>("input");
  expect(books!.checked).toBe(false);
  expect(projects!.checked).toBe(true);
  act(() => books!.click());
  expect(onChange).toHaveBeenCalledExactlyOnceWith(selected);
  const add = host.querySelector("button")!;
  expect(add.textContent).toBe("Add folder…");
  act(() => add.click());
  expect(onAddFolder).toHaveBeenCalledOnce();
});

it("keeps the unchecked folder focused after the selection is saved", () => {
  const { onChange, render } = mount();
  const books = host.querySelector("input")!;
  books.focus();
  act(() => books.click());
  expect(onChange).toHaveBeenCalledExactlyOnceWith(selected.slice(1));
  render(selected.slice(1));
  expect(books.checked).toBe(false);
  expect(document.activeElement).toBe(books);
  expect(host.querySelector("select")?.getAttribute("aria-label")).toBe(
    "Projects",
  );
});

it("returns focus to Choose folders… if Farol removes the focused folder", () => {
  const { render, summary } = mount();
  host.querySelector("select")!.focus();
  render(selected, folders.slice(1));
  expect(document.activeElement).toBe(summary);
  expect(host.textContent).not.toContain("Books");
});

it("uses the same full label for both controls even when a namesake is unselected", () => {
  const { render } = mount();
  render(selected.slice(0, 1), [
    { ...folders[0]!, root: "/Users/Sam/Books" },
    { ...folders[1]!, name: "Books", root: "/Volumes/Backup/Books" },
  ]);
  expect(
    [...host.querySelectorAll("input")].map(
      (box) => box.labels?.[0]?.textContent,
    ),
  ).toEqual(["Books — /Users/Sam", "Books — /Volumes/Backup"]);
  expect(host.querySelector("select")?.getAttribute("aria-label")).toBe(
    "Books — /Users/Sam",
  );
  expect(host.querySelector("label span")?.textContent).toBe(
    "Books — /Users/Sam",
  );
});
