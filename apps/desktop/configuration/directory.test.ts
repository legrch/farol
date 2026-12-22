import { describe, expect, it, vi } from "vitest";
import { GoSettingsListWorkspace, type GoSettingsList } from "./directory";

const workspace = { workspaceId: "workspace" };
const request = (kind: string) =>
  ({
    workspace,
    operation: { kind, relativePath: "docs" },
  }) as never;
const listing = vi.fn<GoSettingsList>(async () => ({
  ok: true,
  entries: ["a"],
  truncated: true,
}));

describe("Go settings directory listing", () => {
  it("lists the approved workspace directory", async () => {
    await expect(
      new GoSettingsListWorkspace(listing).execute(request("workspace.list")),
    ).resolves.toEqual({
      ok: true,
      value: { kind: "workspace.entries", entries: ["a"], truncated: true },
    });
    expect(listing).toHaveBeenCalledExactlyOnceWith(workspace, "docs");
  });

  it.each([
    ["verification.run", "WORKSPACE_COMMAND_UNSUPPORTED"],
    ["workspace.read", "WORKSPACE_INVALID_REQUEST"],
    ["workspace.search", "WORKSPACE_INVALID_REQUEST"],
  ])("refuses %s without calling Go", async (kind, code) => {
    const list = vi.fn<GoSettingsList>();
    await expect(
      new GoSettingsListWorkspace(list).execute(request(kind)),
    ).resolves.toEqual({ ok: false, error: { code, retry: "never" } });
    expect(list).not.toHaveBeenCalled();
  });

  it.each([
    ["WORKSPACE_ROOT_CHANGED", "WORKSPACE_ROOT_CHANGED"],
    ["anything_else", "WORKSPACE_HELPER_FAILED"],
  ])("reports the Go failure %s as %s", async (code, expected) => {
    await expect(
      new GoSettingsListWorkspace(async () => ({ ok: false, code })).execute(
        request("workspace.list"),
      ),
    ).resolves.toEqual({
      ok: false,
      error: { code: expected, retry: "never" },
    });
  });

  it("reports a lost call as a helper failure without a second attempt", async () => {
    const list = vi.fn<GoSettingsList>(() => Promise.reject(new Error("gone")));
    await expect(
      new GoSettingsListWorkspace(list).execute(request("workspace.list")),
    ).resolves.toMatchObject({
      error: { code: "WORKSPACE_HELPER_FAILED" },
    });
    expect(list).toHaveBeenCalledTimes(1);
  });
});
