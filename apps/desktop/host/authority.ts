import {
  changeAuthority,
  holdAuthority,
  type AuthorityLink,
  type AuthorityReply,
  type Held,
  type HoldKind,
  type NotHeld,
} from "../bridge/authority";
import type {
  ComputerAuthorityAdd,
  ComputerAuthorityVerify,
  SettingsDocumentChange,
} from "../bridge/wire";
import type { ProductConfigurationCommand } from "../../../src/pkg/product-settings/contract";
import type { DesktopFactsOwner } from "./facts";

// The desktop asks Go for every change of the Computer's authority and for every
// hold that excludes one. Go has the one reservation: nothing here admits, waits
// or tries again.

/** The one thing a command changes, as Go's owner of it reads it. */
export type AuthorityEffect =
  | Readonly<{ change: SettingsDocumentChange }>
  | Readonly<{ add: ComputerAuthorityAdd }>
  | Readonly<{ verify: ComputerAuthorityVerify }>;

export type DesktopAuthorityPorts = Readonly<{
  link: () => AuthorityLink | null;
  facts: Pick<DesktopFactsOwner, "changed" | "again">;
  /** Whether a native Agent works now. */
  agentRunning: () => boolean;
  /** Whether this window runs a command or a check of the connector. */
  connectorTask: () => boolean;
  warn: (event: string, detail: string) => void;
}>;

export function createDesktopAuthority(ports: DesktopAuthorityPorts) {
  // The changes of this window that Go has not answered yet.
  let asked = 0;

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
      if (ports.connectorTask())
        return { status: "refused", code: "CONNECTOR_STOP_REQUIRED" };
      // Go judges by what it was told, so nothing is asked over older facts.
      if (!(await ports.facts.changed()))
        return { status: "refused", code: "SETTINGS_UNAVAILABLE" };
      const reply = await changeAuthority(ports.link(), {
        command: JSON.stringify(command),
        ...effect,
      });
      if (reply.answer) refused(command.kind, reply.answer);
      return reply;
    } finally {
      asked -= 1;
    }
  }

  /** Work that excludes a change, or why it is not held. */
  async function hold(kind: HoldKind): Promise<Held | NotHeld> {
    const held: Held | NotHeld = (await ports.facts.changed())
      ? await holdAuthority(ports.link(), kind)
      : { held: false, status: "refused", code: "SETTINGS_UNAVAILABLE" };
    if (!held.held) {
      refused(kind, held);
      return held;
    }
    const { release } = held;
    let ended: Promise<void> | undefined;
    const end = async (): Promise<void> => {
      if (kind !== "agent") return release();
      // Go writes what the release says over what was pushed. The Agent may
      // have ended since, so what is true now is pushed after the answer.
      await release(ports.agentRunning());
      await ports.facts.again();
    };
    return { held: true, release: () => (ended ??= end()) };
  }

  return Object.freeze({
    change,
    hold,
    /** Whether a change this window asked for is still unanswered. */
    changing: () => asked > 0,
  });
}

export type DesktopAuthority = ReturnType<typeof createDesktopAuthority>;
