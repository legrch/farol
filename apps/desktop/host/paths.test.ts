import path from "node:path";
import { describe, expect, it } from "vitest";
import { desktopStatePaths } from "./paths";

// Golden table: the exact strings the former `*Root()` builders in main.ts
// produced for a given `app.getPath("userData")`. Production, Dev and Owner
// Preview differ only in that directory, so one layout is pinned per identity.
const identities = [
  {
    name: "production",
    userData:
      "/Users/example/Library/Application Support/io.github.legrch.farol",
  },
  {
    name: "dev",
    userData:
      "/Users/example/Library/Application Support/io.github.legrch.farol.dev",
  },
  {
    name: "owner preview",
    userData:
      "/Users/example/Library/Application Support/io.github.legrch.farol.preview",
  },
] as const;

describe("desktopStatePaths", () => {
  it.each(identities)("pins every path for $name", ({ userData }) => {
    const s = `${userData}/farol-state`;
    const p = `${userData}/farol-private`;
    expect(desktopStatePaths({ userData })).toEqual({
      state: s,
      private: p,
      chatGptTaskJournal: `${s}/chatgpt-task-journal`,
      chatGptConversation: `${s}/chatgpt-conversation`,
      liveTasks: `${s}/live-tasks`,
      contextContinuity: `${s}/context-continuity`,
      secureMcpConnector: `${s}/secure-mcp-connector`,
      secureMcpLaunch: `${s}/secure-mcp-connector/computer-authority`,
      secureMcpCredential: `${p}/secure-mcp-connector`,
      codexHostProbe: `${s}/codex-host-probe`,
      workspaceMutations: `${s}/workspace-mutations`,
      productAgentInputs: `${s}/product-agent-inputs`,
    });
  });

  it("keeps identities isolated and the layout frozen", () => {
    const [a, b] = identities.map(({ userData }) =>
      desktopStatePaths({ userData }),
    );
    expect(Object.isFrozen(a)).toBe(true);
    for (const [key, value] of Object.entries(a!)) {
      expect(value, key).not.toBe((b as Record<string, string>)[key]);
      expect(path.isAbsolute(value), key).toBe(true);
    }
  });
});
