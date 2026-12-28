import {
  changeAuthority,
  holdAuthority,
  type AuthorityLink,
  type AuthorityReply,
  type Held,
  type HoldKind,
  type NotHeld,
} from "../bridge/computer/authority";
import type {
  ComputerAuthorityAdd,
  ComputerAuthorityCodex,
  ComputerAuthorityVerify,
  SettingsDocumentChange,
} from "../bridge/wire";
import type { ProductConfigurationCommand } from "../ipc/configuration/contract";
import type { DesktopFactsOwner } from "./facts";

// The desktop asks Go for every change of the Computer's authority and for every
// hold that excludes one. Go has the one reservation and the one task of the
// connector: nothing here admits, waits or tries again.

/** The one thing a command changes, as Go's owner of it reads it. */
export type AuthorityEffect =
  | Readonly<{ change: SettingsDocumentChange }>
  | Readonly<{ add: ComputerAuthorityAdd }>
  | Readonly<{ verify: ComputerAuthorityVerify }>
  | Readonly<{ codex: ComputerAuthorityCodex }>;

export type DesktopAuthorityPorts = Readonly<{
  link: () => AuthorityLink | null;
  facts: Pick<DesktopFactsOwner, "changed">;
  warn: (event: string, detail: string) => void;
}>;

/**
 * A check of a folder is no word of the owner, nor is the record of a check that
 * found no Codex.
 */
const owners = (effect: AuthorityEffect, reply: AuthorityReply): boolean =>
  !("verify" in effect) && reply.answer?.codex?.code === undefined;

/**
 * The owner's change of the settings as the next engine can compare it with what
 * is saved. What a choice of a Codex saves only Go knows, and its program is
 * never run again for that: another Codex ends the Task route, so the choice is
 * compared as an end of it. A check of the saved Codex chooses nothing.
 */
function changeOf(
  command: ProductConfigurationCommand,
  effect: AuthorityEffect,
): SettingsDocumentChange | undefined {
  if ("change" in effect) return effect.change;
  return command.kind === "host.select-codex" ||
    command.kind === "host.select-discovered-codex"
    ? { kind: "clearCodexRoute", now: new Date().toISOString(), input: "{}" }
    : undefined;
}

// What an engine answered as unknown is that engine's own to hold, as its state
// says. Without an answer nobody else knows of the change.
const mayBeOpen = (reply: AuthorityReply): boolean =>
  reply.answer
    ? reply.answer.state.withheld === true
    : reply.status === "unknown";

/** The same change asked again: when it was asked is no part of it. */
const same = (a: SettingsDocumentChange, b: SettingsDocumentChange): boolean =>
  a.kind === b.kind && a.input === b.input;

export function createDesktopAuthority(ports: DesktopAuthorityPorts) {
  // The changes of this window that Go has not answered yet.
  let asked = 0;
  // The owner's changes that may not be saved: those without an answer, and
  // those that the engine which refused them withholds. The ones asked before
  // his next change that is made end with it, unless Go says that access is
  // still withheld: it does not say of which, so then only the same change ends.
  const open = new Set<SettingsDocumentChange>();

  function refused(
    requested: string,
    reply: Readonly<{
      heldBy?: string | undefined;
      running?: string | undefined;
    }>,
  ): void {
    if (reply.heldBy === undefined) return;
    ports.warn(
      "farol.authority-transition-refused",
      JSON.stringify({
        requested,
        heldBy: reply.heldBy,
        activeCommand: reply.running ?? null,
      }),
    );
  }

  /**
   * One command of the owner with the change it is, asked once. The digests of a
   * stop are taken over the command as it was parsed.
   */
  async function change(
    command: ProductConfigurationCommand,
    effect: AuthorityEffect,
  ): Promise<AuthorityReply> {
    asked += 1;
    try {
      // Go judges by what it was told, so nothing is asked over older facts.
      if (!(await ports.facts.changed()))
        return { status: "refused", code: "SETTINGS_UNAVAILABLE" };
      const before = [...open];
      const reply = await changeAuthority(ports.link(), {
        command: JSON.stringify(command),
        ...effect,
      });
      if (reply.answer) refused(command.kind, reply.answer);
      if (!owners(effect, reply)) return reply;
      const made = changeOf(command, effect);
      if (reply.status === "done") {
        const withheld = reply.answer?.state.withheld === true;
        for (const earlier of before)
          if (!withheld || (made && same(earlier, made))) open.delete(earlier);
      } else if (made && mayBeOpen(reply)) open.add(made);
      return reply;
    } finally {
      asked -= 1;
    }
  }

  /** Work that excludes a change, or why it is not held. */
  async function hold(kind: HoldKind): Promise<Held | NotHeld> {
    const held: Held | NotHeld = (await ports.facts.changed())
      ? await holdAuthority(ports.link(), kind, (release) => void release())
      : { held: false, status: "refused", code: "SETTINGS_UNAVAILABLE" };
    if (!held.held) refused(kind, held);
    return held;
  }

  return Object.freeze({
    change,
    hold,
    /** Whether a change this window asked for is still unanswered. */
    changing: () => asked > 0,
    /**
     * The owner's changes that the next engine compares with what is saved: one
     * that is not there may still be missing.
     */
    unanswered: (): readonly SettingsDocumentChange[] => [...open],
  });
}

export type DesktopAuthority = ReturnType<typeof createDesktopAuthority>;
