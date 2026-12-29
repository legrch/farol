import type { ComputerAuthorityChange } from "../../apps/desktop/bridge/wire";

// Go's admission and stop journal use individual commands for guide steps.
const journalCommands: Readonly<Record<string, string>> = {
  rename: "computer.rename",
  remove: "computer.remove-workspace",
  exclude: "computer.update-exclusions",
  access: "computer.update-access",
  history: "computer.update-git-history",
  commands: "computer.update-commands",
  policy: "computer.update-file-policy",
  keep: "computer.keep-settings",
  clearCodexRoute: "host.clear-codex-tasks",
  clearCodexHost: "host.remove-codex",
};

export function verifyAuthority(workspaceId: string): ComputerAuthorityChange {
  return {
    command: JSON.stringify({ kind: "computer.verify-workspace", workspaceId }),
    verify: { workspaceId },
  };
}

// One change as a command of the owner. Go measures what a folder is.
export function commanded(
  kind: string,
  now: string,
  input: string,
  revision: number | undefined,
): ComputerAuthorityChange {
  const value = JSON.parse(input) as Record<string, any>;
  if (kind === "add")
    return {
      command: JSON.stringify({
        kind: "computer.add-workspace",
        access: value.access,
      }),
      add: {
        picked: {
          answer: "chosen",
          root: value.root,
          label: value.label,
          identity: value.rootIdentity,
        },
        access: value.access,
      },
    };
  if (kind === "verify") return verifyAuthority(value.workspaceId);
  const command = journalCommands[kind];
  if (!command) throw new Error(`no command of the owner makes ${kind}`);
  return {
    command: JSON.stringify({ kind: command, ...value }),
    change: {
      kind,
      now,
      input,
      ...(revision === undefined ? {} : { revision: String(revision) }),
    },
  };
}
