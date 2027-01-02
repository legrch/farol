import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ChatHistory } from "./ChatHistory";
import type { HistoryReads } from "./reads";

(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;
const context = { profileId: "profile", backendGeneration: "current" };
const key = { backendGeneration: "original", operationId: "operation" };
const entry = {
  key,
  turnId: "turn",
  turnGeneration: "1",
  resultId: "result",
  conversationId: "conversation",
};
const page = (offset: number) => ({
  context,
  value: {
    kind: "page" as const,
    offset,
    total: 33,
    entries: new Array(offset === 0 ? 32 : 1)
      .fill(entry)
      .map((e, i) => ({ ...e, key: { ...key, operationId: `${offset + i}` } })),
  },
});
const roots: Root[] = [];
afterEach(async () => {
  await act(async () => {
    for (const root of roots.splice(0)) root.unmount();
  });
  document.body.replaceChildren();
});

async function mount() {
  const api = {
    list: vi.fn<HistoryReads["list"]>(async (offset) => page(offset)),
    read: vi.fn<HistoryReads["read"]>(async () => ({
      context,
      value: { kind: "result", entry, text: "saved text" },
    })),
  };
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  roots.push(root);
  const render = (now: typeof context | null = context, epoch = 1) =>
    act(async () =>
      root.render(<ChatHistory api={api} context={now} epoch={epoch} />),
    );
  await render();
  const click = (text: string) =>
    act(async () =>
      [...host.querySelectorAll("button")]
        .find((b) => b.textContent === text)!
        .click(),
    );
  return { api, host, render, click };
}

describe("view of the saved answers", () => {
  it("asks for the neighbouring pages and for the chosen key", async () => {
    const f = await mount();
    await f.click("Load saved answers");
    await f.click("Next answers");
    expect(f.host.textContent).toContain("33–33 of 33 saved answers");
    await f.click("Read turn 1");
    expect(f.api.read).toHaveBeenCalledExactlyOnceWith(32, {
      ...key,
      operationId: "32",
    });
    await f.click("Previous answers");
    expect(f.api.list.mock.calls).toEqual([[0], [32], [0]]);
    expect(f.host.textContent).not.toContain("saved text");
  });

  it.each([
    ["a later epoch", context, 2],
    ["another context", { ...context, profileId: "other" }, 1],
    ["no context", null, 1],
  ])("hides what it holds on %s", async (_name, now, epoch) => {
    const f = await mount();
    await f.click("Load saved answers");
    await f.click("Read turn 1");
    expect(f.host.textContent).toContain("saved text");
    await f.render(now, epoch);
    expect(f.host.querySelector("li")).toBeNull();
    expect(f.host.textContent).not.toContain("saved text");
  });
});
