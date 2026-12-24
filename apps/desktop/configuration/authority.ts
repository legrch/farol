import {
  ProductConfigurationResultSchema,
  type ProductConfigurationCommand,
  type ProductConfigurationResult,
} from "../../../src/pkg/product-settings/contract";
import type { AuthorityReply } from "../bridge/authority";
import { notSaved, unrecordedEffect } from "../connector/unrecorded";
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
  "computer.keep-settings",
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
const caveats = ProductConfigurationResultSchema.options[0].shape.caveat;

/** What a done answer says was saved without being confirmed or recorded. */
export function caveatOf(code: string | undefined) {
  return caveats.safeParse(code).data;
}

/**
 * The code of an answer that is not plainly done, as the window knows it. One
 * that is done under a code recorded what the code says.
 */
export function authorityFailure(
  reply: Pick<AuthorityReply, "status" | "code" | "answer">,
): Refused {
  const known = codes.safeParse(reply.code).data;
  if (reply.status !== "unknown") {
    const code = known ?? "SETTINGS_UNAVAILABLE";
    // Only a refusal says that nothing was saved. A check that is done under
    // that code saved the folder before the rest was refused: the same command
    // may be asked again.
    const refused =
      reply.status === "refused"
        ? notSaved(code)
        : code === "SETTINGS_WRITE_FAILED"
          ? "SETTINGS_NOT_SAVED_FOLDER_SAVED"
          : code;
    if (refused !== "SETTINGS_NOT_SAVED") return refused;
    // What the change stopped stays stopped, and the window has to say so.
    // A refused change of the authority says on every page that it is to be
    // made again: what it was to take away is served again by a later core.
    return reply.answer?.stopped || reply.answer?.recorded
      ? "SETTINGS_NOT_SAVED_CONNECTION_STOPPED"
      : "SETTINGS_CHANGE_NOT_SAVED";
  }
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
    if (reply.status !== "done")
      return ports.configurationFailure(authorityFailure(reply));
    const caveat = caveatOf(reply.code);
    return ProductConfigurationResultSchema.parse({
      ok: true,
      snapshot: ports.configuration()!.snapshot(),
      ...(caveat ? { caveat } : {}),
    });
  }

  return Object.freeze({ change });
}

export type AuthorityCommands = ReturnType<typeof createAuthorityCommands>;
