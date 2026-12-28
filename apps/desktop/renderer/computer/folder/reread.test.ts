import { act, createElement } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { folderWindow } from "../../../../../tests/fixtures/folders";
import { useReread } from "./reread";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });
beforeEach(() => void vi.useFakeTimers());
afterEach(() => void vi.useRealTimers());

it("reads a lapsed check again until it is released or the page is gone", async () => {
  const { flow } = folderWindow();
  let lapsesAt: number | null = Date.now() + 1_000;
  vi.spyOn(flow.access, "checkLapsesAt").mockImplementation(() => lapsesAt);
  const read = vi.fn(async () => {
    throw new Error("no answer");
  });
  const Page = () => {
    useReread(flow, read);
    return null;
  };
  const wait = (ms: number) =>
    act(async () => {
      await vi.advanceTimersByTimeAsync(ms);
    });
  const shown = () => {
    const root = createRoot(document.createElement("div"));
    act(() => root.render(createElement(Page)));
    return root;
  };

  const first = shown();
  await wait(900);
  expect(read).not.toHaveBeenCalled();
  await wait(100);
  expect(read).toHaveBeenCalledTimes(1);
  await wait(5_000);
  expect(read).toHaveBeenCalledTimes(2);
  act(() => first.unmount());
  await wait(10_000);
  expect(read).toHaveBeenCalledTimes(2);

  const second = shown();
  await wait(0);
  expect(read).toHaveBeenCalledTimes(3);
  lapsesAt = null;
  await wait(5_000);
  expect(read).toHaveBeenCalledTimes(4);
  await wait(10_000);
  expect(read).toHaveBeenCalledTimes(4);
  act(() => second.unmount());
});
