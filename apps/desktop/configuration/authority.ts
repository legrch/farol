import {
  ProductConfigurationResultSchema,
  type ProductConfigurationCommand,
  type ProductConfigurationResult,
} from "../../../src/pkg/product-settings/contract";
import type { AuthorityReply } from "../bridge/authority";
import { unrecordedEffect } from "../connector/unrecorded";
import type { AuthorityEffect, DesktopAuthority } from "../host/authority";
import type { ProductConfigurationService } from "./product";

// The owner's commands that change what the Computer authorizes. Go admits each
// one, stops the connector where it must be stopped, records and changes; this
// asks once and shows the answer. Refused means the change was not made; an
// answer that never came or says it is unknown never reads as a refusal.

const kinds = [
  "computer.rename",
  "computer.add-workspace",
  "computer.remove-workspace",
  "computer.update-exclusions",
  "computer.update-access",
  "computer.update-git-history",
  "computer.update-commands",
  "computer.update-file-policy",
  "computer.verify-workspace",
  "host.select-codex",
  "host.select-discovered-codex",
  "host.verify-codex",
  "host.remove-codex",
  "host.configure-codex-tasks",
  "host.clear-codex-tasks",
] as const satisfies readonly ProductConfigurationCommand["kind"][];

export type AuthorityCommand = Extract<
  ProductConfigurationCommand,
  { kind: (typeof kinds)[number] }
>;

/** What the command is to Go is Go's to say; this only names its route. */
export function changesComputerAuthority(kind: string): boolean {
  return (kinds as readonly string[]).includes(kind);
}

type Refused = Extract<ProductConfigurationResult, { ok: false }>["error"];

const codes = ProductConfigurationResultSchema.options[1].shape.error;

/**
 * The code of an answer that is not plainly done, as the window knows it. One
 * that is done under a code recorded what the code says.
 */
export function authorityFailure(
  reply: Pick<AuthorityReply, "status" | "code">,
): Refused {
  const known = codes.safeParse(reply.code).data;
  // Refused for its write: nothing of the change is saved, which the owner is
  // told, since what it was to take away is served again by a later core.
  if (reply.status === "refused" && known === "SETTINGS_WRITE_FAILED")
    return "SETTINGS_CHANGE_NOT_SAVED";
  if (reply.status !== "unknown") return known ?? "SETTINGS_UNAVAILABLE";
  return unrecordedEffect(
    known ?? "SETTINGS_WRITE_FAILED",
    "SETTINGS_WRITE_FAILED",
  );
}

export type AuthorityCommandPorts = Readonly<{
  configuration: () => Pick<ProductConfigurationService, "snapshot"> | null;
  configurationFailure: (error: Refused) => ProductConfigurationResult;
  authority: Pick<DesktopAuthority, "change">;
}>;

export function createAuthorityCommands(ports: AuthorityCommandPorts) {
  /** One change of the settings document as the command's change. */
  async function change(
    command: AuthorityCommand,
    kind: string,
    input: object,
    revision?: number,
  ): Promise<ProductConfigurationResult> {
    const effect: AuthorityEffect = {
      change: {
        kind,
        now: new Date().toISOString(),
        input: JSON.stringify(input),
        ...(revision === undefined ? {} : { revision: String(revision) }),
      },
    };
    const reply = await ports.authority.change(command, effect);
    return reply.status === "done"
      ? ProductConfigurationResultSchema.parse({
          ok: true,
          snapshot: ports.configuration()!.snapshot(),
        })
      : ports.configurationFailure(authorityFailure(reply));
  }

  return Object.freeze({ change });
}

export type AuthorityCommands = ReturnType<typeof createAuthorityCommands>;
