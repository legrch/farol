import { describe, expect, it } from "vitest";
import {
  fixture,
  done,
  workspaceId,
} from "../../../../../tests/support/folder";

describe("reading a folder", () => {
  it("shows the entries and matches Go names", async () => {
    const f = fixture({
      list: done({ entries: ["a", "b/"], truncated: true }),
      search: done({
        matches: [{ path: "a", line: "3", text: "x", truncated: false }],
        resultLimited: false,
        scanLimited: true,
      }),
    });
    await expect(
      f.run({
        kind: "computer.list-workspace",
        workspaceId,
        relativePath: ".",
      }),
    ).resolves.toMatchObject({
      evidence: { entries: ["a", "b/"], truncated: true },
    });
    await expect(
      f.run({
        kind: "computer.search-workspace",
        workspaceId,
        relativePath: ".",
        pattern: "x",
      }),
    ).resolves.toMatchObject({
      evidence: {
        matches: [{ path: "a", line: 3, text: "x", truncated: false }],
        scanLimited: true,
      },
    });
  });
});
