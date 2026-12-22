import { describe, expect, it, vi } from "vitest";
import { chatGptWorkspace } from "./workspace";

function fixture(result: unknown) {
  const execute = vi.fn(async () => result);
  return {
    execute,
    workspace: chatGptWorkspace({ execute } as never),
  };
}

describe("ChatGPT workspace reads", () => {
  it("keeps only the error code of a refusal", async () => {
    const { workspace, execute } = fixture({
      ok: false,
      error: { code: "PATH_DENIED", detail: "private" },
    });
    const request = { kind: "workspace.read" };
    expect(await workspace.execute(request as never)).toEqual({
      ok: false,
      error: { code: "PATH_DENIED" },
    });
    expect(execute).toHaveBeenCalledWith(request);
  });

  it("returns text with its size and drops every other field", async () => {
    const { workspace } = fixture({
      ok: true,
      value: { kind: "workspace.text", text: "a", bytes: 1, path: "/private" },
    });
    expect(await workspace.execute({} as never)).toEqual({
      ok: true,
      value: { kind: "workspace.text", text: "a", bytes: 1 },
    });
  });

  it("names any other answer as other", async () => {
    const { workspace } = fixture({
      ok: true,
      value: { kind: "workspace.entries", entries: [] },
    });
    expect(await workspace.execute({} as never)).toEqual({
      ok: true,
      value: { kind: "workspace.other" },
    });
  });
});
