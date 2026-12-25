export type HandoffWorkspace = Readonly<{
  root: string;
  device: string;
  inode: string;
  gitCommonDirectory: string;
  project: Readonly<{
    root: string;
    device: string;
    inode: string;
    gitCommonDirectory: string;
  }>;
  execution: Readonly<{
    sandbox: "read-only" | "workspace-write";
    approvalPolicy: "untrusted" | "on-request";
  }>;
}>;

export interface HandoffAuthority {
  // The caller supplies only an ID. The owner-approved Computer binding is
  // resolved by the trusted host, including its current physical root.
  resolve(workspaceId: string): Promise<HandoffWorkspace | null>;
}
