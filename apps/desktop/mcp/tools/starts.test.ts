import { expect, it } from "vitest";
import { commandStarts } from "./starts.ts";

const input = { workspaceId: "w", relativeCwd: ".", command: "echo" };

it("names a command by its first start and only under its handle", () => {
  const starts = commandStarts();
  const read = { operationId: "op", handle: "handle" };
  const unknown = { handle: "handle", start: "unknown" };
  expect(starts.target(read)).toEqual(unknown);
  const first = starts.began("op", input, undefined);
  first.start.handle = "handle";
  const again = starts.began("op", { ...input, command: "other" }, undefined);
  expect([first.first, again.first]).toEqual([true, false]);
  expect(again.asked).not.toBe(again.start.asked);
  expect(starts.target(read)).toEqual(first.start.target);
  expect(starts.target({ ...read, handle: "other" })).toEqual({
    handle: "other",
    start: "unknown",
  });
  again.forgetRefused();
  expect(starts.target(read)).toEqual(first.start.target);
  first.forgetRefused();
  expect(starts.target(read)).toEqual(unknown);
});
