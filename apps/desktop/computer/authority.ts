import {
  ProductConfigurationCommandSchema,
  ProductConfigurationResultSchema,
  type ProductConfigurationCommand,
  type ProductConfigurationResult,
} from "../ipc/configuration/contract";
import type { AuthorityReply } from "../engine/bridge/computer/authority";
import type { ComputerAuthorityCodex } from "../engine/bridge/wire";
import { notSaved, unrecordedEffect } from "./connector/command/unrecorded";
import type {
  AuthorityEffect,
  DesktopAuthority,
} from "../host/computer/authority";
import type { ProductConfigurationService } from "../settings/product";

// The owner's commands that change what the Computer authorizes. Go admits each
// one, stops the connector where it must be stopped, records and changes; this
// asks once and shows the answer. Refused means the change was not made; an
// answer that never came or says it is unknown never reads as a refusal.

const kinds = [
  "computer.rename",
  "computer.add-workspace",
  "computer.remove-workspace",
  "computer.update-commands",
  "computer.update-exclusions",
  "computer.guide-folder",
  "computer.keep-settings",
  "host.select-codex",
  "host.select-discovered-codex",
  "host.verify-codex",
  "host.remove-codex",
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

/** Whether a command only reads what became of an earlier folder change. */
export function readsGuide(value: unknown): boolean {
  const { data } = ProductConfigurationCommandSchema.safeParse(value);
  return data?.kind === "computer.guide-folder" && data.observe === true;
}

/** The commands that have Go check a Codex and save what it found. */
export type CodexCommand = Extract<
  AuthorityCommand,
  {
    kind:
      | "host.select-codex"
      | "host.select-discovered-codex"
      | "host.verify-codex";
  }
>;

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
    // made again. Whether access is withheld for it, the state alone says.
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

  /**
   * One Codex for Go to check: the one at `path`, or without it the saved one.
   * Whatever became of the settings is said before what the check found.
   */
  async function codex(
    command: CodexCommand,
    named: ComputerAuthorityCodex,
  ): Promise<ProductConfigurationResult> {
    const reply = await ports.authority.change(command, { codex: named });
    if (reply.status !== "done")
      return ports.configurationFailure(authorityFailure(reply));
    const { code, evidence } = reply.answer?.codex ?? {};
    if (code !== undefined) return ports.configurationFailure(code);
    const caveat = caveatOf(reply.code);
    return ProductConfigurationResultSchema.parse({
      ok: true,
      snapshot: ports.configuration()!.snapshot(),
      ...(caveat ? { caveat } : {}),
      ...(evidence
        ? { evidence: { kind: "host.codex-probe", ...evidence } }
        : {}),
    });
  }

  return Object.freeze({ change, codex });
}

export type AuthorityCommands = ReturnType<typeof createAuthorityCommands>;
