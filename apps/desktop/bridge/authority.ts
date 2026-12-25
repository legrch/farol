import type { CallLoss, SettingsDocuments, SettingsReply } from "./settings.ts";
import type {
  ComputerAuthorityChange,
  ComputerAuthorityChanged,
  ComputerAuthorityHeld,
  ComputerAuthorityHold,
  ComputerAuthorityReleased,
  Json,
} from "./wire.ts";

// The desktop's side of a change of the Computer's authority, and of the work
// that excludes one. Go alone admits, stops, records and changes; a change and a
// hold are asked once and never again.

/** The one channel to Go's owners over the settings document. */
export type AuthorityLink = Pick<SettingsDocuments, "ask">;

export type AuthorityReply = SettingsReply &
  CallLoss &
  Readonly<{ answer?: ComputerAuthorityChanged }>;

export type HoldKind = ComputerAuthorityHold["kind"];

/** Work that excludes a change, until it is released. */
export type Held = Readonly<{
  held: true;
  /**
   * Ends the hold; a second call does nothing. The end of an Agent's admission
   * says whether an Agent runs now, and Go takes a missing answer as one that
   * does.
   */
  release: (agentRunning?: boolean) => Promise<void>;
  /** Of an update: whether a task handed off to Codex is unfinished. */
  handedOff?: HandedOff;
}>;

/** What an engine says of the tasks handed off; one that says nothing has none. */
export type HandedOff = ComputerAuthorityHeld["handedOff"];

export type NotHeld = Readonly<{
  held: false;
  status: "refused" | "unknown";
  code: string;
  heldBy?: ComputerAuthorityHeld["heldBy"];
  running?: string;
}>;

// A change lasts as long as a stop.
const changeMillis = 30_000;
const holdMillis = 15_000;
// A release that never reached the core is asked again after this long.
const resendMillis = 100;

const noCore: AuthorityReply = {
  status: "refused",
  code: "SETTINGS_UNAVAILABLE",
  unrun: true,
  gone: true,
};

export async function changeAuthority(
  link: AuthorityLink | null,
  body: ComputerAuthorityChange,
): Promise<AuthorityReply> {
  if (!link) return noCore;
  return link.ask<ComputerAuthorityChanged>(
    "computer.authority.change",
    body as unknown as Json,
    { body: "ComputerAuthorityChange", answer: "ComputerAuthorityChanged" },
    { effect: true, timeoutMs: changeMillis },
  );
}

async function released(
  link: AuthorityLink,
  body: Readonly<{ id: string; agentRunning?: boolean }>,
): Promise<void> {
  for (;;) {
    const reply = await link.ask<ComputerAuthorityReleased>(
      "computer.authority.release",
      body,
      { body: "ComputerAuthorityRelease", answer: "ComputerAuthorityReleased" },
      { effect: true, timeoutMs: holdMillis },
    );
    // A core that is gone took its holds with it. One whose answer was lost
    // may have kept this one, which then refuses every change.
    if (!reply.unrun || reply.gone) return;
    await new Promise<void>((resolve) => setTimeout(resolve, resendMillis));
  }
}

// The end of one granted hold.
function releaseOf(link: AuthorityLink, id: string): Held["release"] {
  let ended: Promise<void> | undefined;
  return (agentRunning) =>
    (ended ??= released(link, {
      id,
      ...(agentRunning === undefined ? {} : { agentRunning }),
    }));
}

/**
 * `lapsed` is given the release of a hold granted after this stopped waiting:
 * nobody holds it then, and one left taken refuses every change.
 */
export async function holdAuthority(
  link: AuthorityLink | null,
  kind: HoldKind,
  lapsed: (release: Held["release"]) => void,
): Promise<Held | NotHeld> {
  const reply = link
    ? await link.ask<ComputerAuthorityHeld>(
        "computer.authority.hold",
        { kind },
        { body: "ComputerAuthorityHold", answer: "ComputerAuthorityHeld" },
        {
          effect: true,
          timeoutMs: holdMillis,
          late: ({ id }) => {
            if (id !== undefined) lapsed(releaseOf(link, id));
          },
        },
      )
    : { ...noCore, answer: undefined };
  const { answer } = reply;
  if (link && reply.status === "done" && answer?.id !== undefined)
    return {
      held: true,
      release: releaseOf(link, answer.id),
      ...(answer.handedOff === undefined
        ? {}
        : { handedOff: answer.handedOff }),
    };
  return {
    held: false,
    status: reply.status === "refused" ? "refused" : "unknown",
    code: reply.code ?? "SETTINGS_UNAVAILABLE",
    ...(answer?.heldBy === undefined ? {} : { heldBy: answer.heldBy }),
    ...(answer?.running === undefined ? {} : { running: answer.running }),
  };
}
