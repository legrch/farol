import { expect, it, vi } from "vitest";
import type { RendererFacade } from "../../../../../src/ui/renderer/contract";
import { clearEarlierResult } from "./clear";

const facade = (...answers: (object | Error)[]) => {
  const configure = vi.fn(async (_command: unknown, _intention: string) => {
    const next = answers.shift()!;
    if (next instanceof Error) throw next;
    return next;
  });
  return { configure } as unknown as RendererFacade & {
    configure: typeof configure;
  };
};

it("reads the earlier result, then says so", async () => {
  const f = facade(
    { state: "applied", retainedTask: "op" },
    { state: "applied" },
  );
  await expect(clearEarlierResult(f)).resolves.toBe(true);
  expect(f.configure.mock.calls[1]).toEqual([
    { kind: "chatgpt.ack-task-result", operationId: "op" },
    "chat-task:ack:op",
  ]);
});

it.each([
  ["a refused read", [{ state: "refused" }], 1],
  ["nothing retained", [{ state: "applied" }], 1],
  ["a lost read", [new Error("lost")], 1],
  [
    "a refused acknowledgement",
    [{ state: "applied", retainedTask: "op" }, { state: "refused" }],
    2,
  ],
])("keeps it after %s, repeating nothing", async (_name, answers, calls) => {
  const f = facade(...answers);
  await expect(clearEarlierResult(f)).resolves.toBe(false);
  expect(f.configure).toHaveBeenCalledTimes(calls);
});
