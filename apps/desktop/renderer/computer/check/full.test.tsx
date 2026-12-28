import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";
import type {
  RendererFacade,
  WindowSnapshot,
} from "../../../../../src/ui/renderer/contract";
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
