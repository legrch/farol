import { describe, expect, it, vi } from "vitest";
import { ProductConfigurationResultSchema } from "../../../ipc/configuration/contract";
import type { FolderCommand } from "./commands";
import {
  preview,
  mutation,
  fixture,
  done,
  apply,
  workspaceId,
  root,
  operationId,
  type Reply,
} from "../../../../../tests/support/folder";

describe("a guarded edit", () => {
  const prepare: FolderCommand = {
    kind: "computer.prepare-workspace-edit",
    workspaceId,
  };

  it.each([
    [{ path: "/approved/note.md" } as const, "chosen"],
    ["cancelled" as const, "cancelled"],
  ])("asks Go about the file picked as %o", async (file, answer) => {
    const f = fixture({ preview: done({ preview }) });
    f.state.file = file;
    f.state.previewed = { operationId: "stale" };
    await f.run(prepare);
    expect(f.pickedWorkspaceFile).toHaveBeenCalledExactlyOnceWith(
      root,
      expect.objectContaining({ buttonLabel: "Review Edit" }),
    );
    expect(f.asked[1]).toEqual({
      name: "preview",
      body: {
        workspaceId,
        answer,
        ...(typeof file === "string" ? {} : { path: file.path }),
      },
    });
    expect(f.shapes).toEqual([]);
  });

  it.each<[string, Reply]>([
    ["is shown", done({ mutation })],
    ["is lost", { status: "unknown" }],
    ["is refused", { status: "refused", code: "WORKSPACE_PREVIEW_EXPIRED" }],
  ])(
    "holds the desktop's reservation until its outcome %s",
    async (_name, reply) => {
      const f = fixture({ apply: reply });
      f.state.previewed = { operationId };
      await f.run(apply);
      expect(f.log).toEqual(["reserve:workspace-mutation", "apply", "release"]);
      expect(f.state.previewed).toBeNull();
      expect(f.shapes).toEqual([]);
    },
  );

  it("asks nothing beside another edit of this window, and keeps the preview", async () => {
    const f = fixture();
    f.state.editing = true;
    f.state.previewed = { operationId };
    await expect(f.run(apply)).resolves.toMatchObject({
      error: "WORKSPACE_MUTATION_IN_PROGRESS",
    });
    expect(f.log).toEqual([]);
    expect(f.state.previewed).toEqual({ operationId });
  });

  it("leaves a lost edit answer without an offer", async () => {
    const f = fixture({ observe: { status: "unknown" } });
    const result = await f.run({
      kind: "computer.observe-workspace-edit",
      operationId,
    });
    expect(result).not.toHaveProperty("offered");
  });

  it("keeps the offer when a stored refusal needs a fallback message", async () => {
    const f = fixture({
      observe: {
        status: "done",
        code: "NEW_EDIT_FAILURE",
        answer: { status: "done", offered: operationId },
      },
    });
    const result = await f.run({
      kind: "computer.observe-workspace-edit",
      operationId,
    });
    expect(ProductConfigurationResultSchema.parse(result)).toMatchObject({
      ok: false,
      offered: operationId,
    });
  });

  it("waits for an edit longer than the deadline it gives Go", async () => {
    vi.spyOn(Date, "now").mockReturnValue(1_000_000);
    const f = fixture({ apply: done({ mutation }) });
    await f.run(apply);
    expect(f.asked[0]!.body.deadlineMillis).toBe(String(1_000_000 + 14_000));
    expect(f.waits).toEqual([30_000]);
    vi.restoreAllMocks();
  });

  const unrun: Reply = {
    status: "refused",
    code: "SETTINGS_UNAVAILABLE",
    unrun: true,
  };

  it.each<[string, Reply | null]>([
    ["never reached Go", unrun],
    ["had no core to go to", null],
  ])("keeps the preview of an edit that %s", async (_name, reply) => {
    const f = fixture(reply ? { apply: reply } : {});
    f.state.served = reply !== null;
    f.state.previewed = { operationId };
    await expect(f.run(apply)).resolves.toMatchObject({
      error: "SETTINGS_UNAVAILABLE",
    });
    expect(f.state.previewed).toEqual({ operationId });
  });

  const cancel: FolderCommand = {
    kind: "computer.cancel-workspace-edit",
    operationId,
  };

  it.each<[string, Reply | null]>([
    [
      "Go keeps none",
      { status: "refused", code: "WORKSPACE_MUTATION_PREVIEW_NOT_FOUND" },
    ],
    ["there is no core", null],
    ["the core is gone", { ...unrun, gone: true }],
    ["the core went during the call", { status: "unknown", gone: true }],
  ])("forgets the cancelled preview when %s", async (_name, reply) => {
    const f = fixture(reply ? { cancel: reply } : {});
    f.state.served = reply !== null;
    f.state.previewed = { operationId };
    await expect(f.run(cancel)).resolves.toMatchObject({ ok: false });
    expect(f.state.previewed).toBeNull();
  });

  it.each<[string, Reply]>([
    ["found the core busy", unrun],
    ["lost its answer", { status: "unknown" }],
  ])("keeps the preview of a cancel that %s", async (_name, reply) => {
    const f = fixture({ cancel: reply });
    f.state.previewed = { operationId };
    await f.run(cancel);
    expect(f.state.previewed).toEqual({ operationId });
  });

  it("forgets the preview the owner cancels", async () => {
    const f = fixture();
    f.state.previewed = { operationId };
    await f.run({ kind: "computer.cancel-workspace-edit", operationId });
    expect(f.state.previewed).toBeNull();
  });
});
