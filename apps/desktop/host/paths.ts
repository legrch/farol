import path from "node:path";

/** `userData` is the profile directory (`app.getPath("userData")`). */
export type DesktopStatePathInputs = {
  readonly userData: string;
};

/** Every profile-local directory and file Desktop addresses by name. */
export type DesktopStatePaths = {
  /** `<userData>/farol-state`, the profile state root. */
  readonly state: string;
  /** `<userData>/farol-private`, the private (credential-bearing) root. */
  readonly private: string;
  readonly chatGptTaskJournal: string;
  readonly chatGptConversation: string;
  readonly liveTasks: string;
  readonly contextContinuity: string;
  readonly secureMcpConnector: string;
  readonly secureMcpLaunch: string;
  readonly secureMcpCredential: string;
  readonly codexHostProbe: string;
  readonly workspaceMutations: string;
  // Written by an earlier version only; see apps/desktop/task/input.ts.
  readonly productAgentInputs: string;
};

/** Pure layout of the profile's state directories; no filesystem access. */
export function desktopStatePaths(
  inputs: DesktopStatePathInputs,
): DesktopStatePaths {
  const { userData } = inputs;
  const state = path.join(userData, "farol-state");
  const priv = path.join(userData, "farol-private");
  const secureMcpConnector = path.join(state, "secure-mcp-connector");
  return Object.freeze({
    state,
    private: priv,
    chatGptTaskJournal: path.join(state, "chatgpt-task-journal"),
    chatGptConversation: path.join(state, "chatgpt-conversation"),
    liveTasks: path.join(state, "live-tasks"),
    contextContinuity: path.join(state, "context-continuity"),
    secureMcpConnector,
    secureMcpLaunch: path.join(secureMcpConnector, "computer-authority"),
    secureMcpCredential: path.join(priv, "secure-mcp-connector"),
    codexHostProbe: path.join(state, "codex-host-probe"),
    workspaceMutations: path.join(state, "workspace-mutations"),
    productAgentInputs: path.join(state, "product-agent-inputs"),
  });
}
