import { expect, it } from "vitest";
import {
  applied,
  prepareIntention,
  previewFixture,
  retained,
  workspaceId,
} from "../../../../../tests/renderer/preview-fixture";
import { prepare } from "./prepare";

it("prepares once under the next intention of the window", async () => {
  const f = previewFixture();
  f.configure.mockImplementationOnce(async () => {
    f.become({ readPreview: retained(), intents: applied });
    return { id: "i", state: "applied", code: null };
  });
  expect(await prepare(f.facade, workspaceId, f.sending)).toMatchObject({
    kind: "answered",
  });
  expect(f.configure.mock.calls).toEqual([
    [{ kind: "chatgpt.prepare-readonly-task", workspaceId }, prepareIntention],
  ]);
});

it("tells an applied prepare that bound no preview", async () => {
  const f = previewFixture();
  expect(await prepare(f.facade, workspaceId, f.sending)).toEqual({
    kind: "unbound",
  });
});

it("reports a lost reply without preparing again", async () => {
  const f = previewFixture();
  f.configure.mockRejectedValueOnce(new Error("lost"));
  expect(await prepare(f.facade, workspaceId, f.sending)).toEqual({
    kind: "lost",
  });
  expect(f.configure).toHaveBeenCalledTimes(1);
});

it.each([
  ["a prepare is unresolved", { intents: applied }, workspaceId],
  ["the window is stale", { status: "stale" }, workspaceId],
  ["the folder is not verified", {}, "other"],
])("sends nothing where %s", async (_name, over, id) => {
  const f = previewFixture(over);
  expect(await prepare(f.facade, id, f.sending)).toEqual({ kind: "skipped" });
  expect(f.log).toEqual([]);
});
