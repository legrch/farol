import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";
import { StoredReplies } from "./archive";

(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;
const cleanups: (() => void)[] = [];
afterEach(() => {
  for (const cleanup of cleanups.splice(0)) act(cleanup);
  document.body.replaceChildren();
});

const entry = (digit: string) => ({
  key: digit.repeat(64),
  digest: "f".repeat(64),
  backendGeneration: "backend",
  operationId: "operation",
  resultId: "result",
  conversationId: `conversation-${digit}`,
  recordedOutcome: "unknown" as const,
  bytes: 4,
});
const list = (entries = [entry("1")], next = "") => ({
  status: "ok",
  data: {
    kind: "archive-list",
    observation: "stored_unconfirmed",
    after: "",
    entries,
    next,
    unresolved: false,
  },
});
const copy = (summary = entry("1"), text = "text") => ({
  status: "ok",
  data: {
    kind: "archive-read",
    observation: "stored_unconfirmed",
    summary,
    text,
  },
});

async function mount(replies: unknown[], available = true) {
  const read = vi.fn(async () => replies.shift());
  const checked = vi.fn();
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  await act(async () =>
    root.render(
      <StoredReplies
        api={{ read }}
        available={available}
        starting={false}
        otherBusy={false}
        onBusy={() => {}}
        onChecked={checked}
      />,
    ),
  );
  cleanups.push(() => root.unmount());
  const click = async (label: string) => {
    const button = [...host.querySelectorAll("button")].find(
      (node) => (node.getAttribute("aria-label") ?? node.textContent) === label,
    );
    if (!button) throw new Error(`missing ${label}`);
    await act(async () => button.click());
  };
  return { read, checked, host, click };
}

describe("stored replies", () => {
  it("lists once, then opens exactly the selected copy", async () => {
    const f = await mount([list(), copy()]);
    await f.click("Load stored replies");
    await f.click("Open stored reply 1");
    expect(f.read.mock.calls).toEqual([
      [{ kind: "archive-list", after: "" }],
      [{ kind: "archive-read", key: "1".repeat(64), digest: "f".repeat(64) }],
    ]);
    expect(f.host.querySelector("pre")?.textContent).toBe("text");
    expect(f.checked).toHaveBeenLastCalledWith("inspected");
  });

  it.each([
    ["another reply", copy(entry("2"))],
    ["a different length", copy(entry("1"), "longer text")],
  ])("pauses the reader on %s instead of showing it", async (_n, reply) => {
    const f = await mount([list(), reply]);
    await f.click("Load stored replies");
    await f.click("Open stored reply 1");
    expect(f.host.querySelector("pre")).toBeNull();
    expect(f.host.querySelector('[role="alert"]')).not.toBeNull();
    expect(f.checked).toHaveBeenLastCalledWith("unknown");
    expect(f.host.querySelector<HTMLButtonElement>("li button")!.disabled).toBe(
      true,
    );
  });

  it.each([
    ["rows out of order", list([entry("2"), entry("1")])],
    ["a short page with a cursor", list([entry("1")], "1".repeat(64))],
  ])("rejects %s", async (_name, reply) => {
    const f = await mount([reply]);
    await f.click("Load stored replies");
    expect(f.host.querySelectorAll("li")).toHaveLength(0);
    expect(f.checked).toHaveBeenLastCalledWith("unknown");
  });

  it("keeps a refusal as a refusal", async () => {
    const f = await mount([{ status: "refused" }]);
    await f.click("Load stored replies");
    expect(f.checked).toHaveBeenLastCalledWith("refused");
    expect(f.read).toHaveBeenCalledTimes(1);
  });

  it("does not read while unavailable", async () => {
    const f = await mount([list()], false);
    await f.click("Load stored replies");
    expect(f.read).not.toHaveBeenCalled();
    expect(f.host.textContent).toContain("unavailable for this recovery");
  });
});
