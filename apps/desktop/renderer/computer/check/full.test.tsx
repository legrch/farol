import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { useFullCheck } from "./full";

Object.assign(globalThis, { IS_REACT_ACT_ENVIRONMENT: true });

it("takes the last run's intent and clears its unread result once", async () => {
  const configure = vi.fn(async () => ({ state: "refused" }));
  const facade = { configure } as unknown as RendererFacade;
  const refused = {
    id: "deep-test:run:2",
    state: "refused",
    code: "CHATGPT_TASK_RESULT_UNREAD",
  };
  const snapshot = {
    destination: { taskId: "" },
    intents: {
      a: { id: "deep-test:run:1", state: "applied", code: null },
      b: refused,
    },
  } as unknown as WindowSnapshot;
  let held!: ReturnType<typeof useFullCheck>;
  function Frame() {
    held = useFullCheck(facade, snapshot);
    return null;
  }
  const root = createRoot(document.createElement("div"));
  await act(async () => root.render(<Frame />));
  expect(held.intent).toBe(refused);
  expect(held.step?.label).toBe("Clear earlier result");
  await act(async () => held.step!.run());
  expect(configure).toHaveBeenCalledTimes(1);
  expect(held.step).toBeUndefined();
  expect(held.said).toContain("could not be cleared");
  act(() => root.unmount());
});

async function askedInA() {
  const configure = vi.fn<(command: unknown, id: string) => Promise<object>>(
    async () => ({ state: "applied" }),
  );
  const facade = {
    configure,
    overlay: vi.fn(),
    markDeepTestUnconfirmed: vi.fn(),
  } as unknown as RendererFacade;
  let held!: ReturnType<typeof useFullCheck>;
  function Frame({ snapshot }: { snapshot: WindowSnapshot }) {
    held = useFullCheck(facade, snapshot);
    return null;
  }
  const root = createRoot(document.createElement("div"));
  const shown = async (taskId: string, state?: string, id?: string) => {
    const intents = state ? { run: { id, state, code: null } } : {};
    const snapshot = {
      destination: { taskId },
      intents,
    } as unknown as WindowSnapshot;
    await act(async () => root.render(<Frame snapshot={snapshot} />));
    return held.said;
  };
  await shown("a");
  await act(async () => held.run());
  return { id: configure.mock.calls[0]![1], shown, root };
}

it('keeps "this chat" of an unknown Full check to the chat it was asked in', async () => {
  const { id, shown, root } = await askedInA();
  expect(await shown("a", "unknown", id)).toContain("Check this chat");
  for (const other of ["b", ""]) {
    const said = await shown(other, "unknown", id);
    expect(said).toContain("in another chat");
    expect(said).not.toContain("this chat");
  }
  expect(await shown("a", "unknown", id)).toContain("Check this chat");
  // One whose chat the frame never saw is told as before.
  expect(await shown("b", "unknown", "deep-test:run:earlier")).toContain(
    "Check this chat",
  );
  act(() => root.unmount());
});

it("tells a refusal in every chat and a sent check in its own alone", async () => {
  const { id, shown, root } = await askedInA();
  for (const chat of ["a", "b"])
    expect(await shown(chat, "refused", id)).toContain("was not sent");
  expect(await shown("a", "applied", id)).toBe(
    "Full check sent. View ChatGPT.",
  );
  expect(await shown("b", "applied", id)).toBe("");
  act(() => root.unmount());
});
