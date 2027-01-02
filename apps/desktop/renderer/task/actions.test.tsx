import { afterEach, expect, it, vi } from "vitest";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { deferred, task } from "../../../../tests/renderer/fixture";
import type { RendererFacade } from "../contract/facade";
import type { Intent } from "../contract/intent";
import type { WindowSnapshot } from "../contract/snapshot";
import { TaskEditor } from "./TaskEditor";
import { sendable } from "./actions";

// The commands of a chat's sheet over a scripted window: what is sent at the
// click, and which reply is kept.
(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;
const cleanups: (() => Promise<void>)[] = [];
afterEach(async () => {
  for (const cleanup of cleanups.splice(0)) await cleanup();
  document.body.replaceChildren();
});

const ID = "pin:task-1";
const intent = (state: Intent["state"]): Intent => ({
  id: ID,
  state,
  code: null,
});

async function mount() {
  const shown = {
    status: "current",
    intents: {},
    tasks: { tasks: [task()] },
    destination: { area: "chatgpt", taskId: "task-1" },
  } as unknown as WindowSnapshot;
  let latest = shown;
  const send = vi.fn<RendererFacade["task"]>(async () => intent("applied"));
  const facade = {
    getSnapshot: () => latest,
    task: send,
    overlay: vi.fn(),
  } as unknown as RendererFacade;
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  await act(async () =>
    root.render(<TaskEditor snapshot={shown} facade={facade} />),
  );
  cleanups.push(async () => act(async () => root.unmount()));
  return {
    send,
    becomes: (next: Partial<WindowSnapshot>) => {
      latest = { ...shown, ...next };
    },
    pin: () =>
      act(async () =>
        [...host.querySelectorAll("button")]
          .find((item) => item.textContent === "Pin")!
          .click(),
      ),
    result: () =>
      host.querySelector('[aria-label="Chat action results"]')?.textContent,
  };
}

it.each([
  ["a window that is not current", { status: "stale" as const }],
  ["a pending result", { intents: { [ID]: intent("pending") } }],
  ["an unknown result", { intents: { [ID]: intent("unknown") } }],
])("sends nothing at the click over %s", async (_name, next) => {
  const h = await mount();
  h.becomes(next);
  await h.pin();
  expect(h.send).not.toHaveBeenCalled();
});

it("keeps a reply the window did not record", async () => {
  const h = await mount();
  await h.pin();
  expect(h.send).toHaveBeenCalledExactlyOnceWith(
    { kind: "task.pin", taskId: "task-1", pinned: true },
    ID,
  );
  expect(h.result()).toContain("Pin: Confirmed.");
});

it("drops a late reply over another dispatch's result", async () => {
  const h = await mount();
  const waiting = deferred<Intent>();
  h.send.mockReturnValueOnce(waiting.promise);
  await h.pin();
  h.becomes({ intents: { [ID]: intent("refused") } });
  await act(async () => waiting.resolve(intent("applied")));
  expect(h.result()).toBeUndefined();
});

it.each([
  ["current", undefined, true],
  ["current", "applied", true],
  ["current", "refused", true],
  ["current", "pending", false],
  ["current", "unknown", false],
  ["stale", undefined, false],
] as const)("over a %s window and a %s result", (status, state, may) => {
  expect(sendable(status, state && intent(state))).toBe(may);
});
