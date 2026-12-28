// The end of the channel: what the lost core leaves unknown, what the window is
// shown instead, and whether a next lifetime may begin over another core.
import { updateBlockRepeats } from "../../../../src/modules/release/contract/installed";
import type {
  AutomaticUpdatePreference,
  InstallOnQuitPreference,
} from "../../../../src/modules/release/contract/updater";
import type { Kind } from "./answer.ts";
import { RESTART_REQUIRED, type Lifetime } from "./lifetime.ts";
import { reconciled, unfinished } from "./outcome.ts";

export const NOTICE_OUTCOME_UNKNOWN = "UPDATE_NOTICE_OUTCOME_UNKNOWN";

export class Loss {
  constructor(
    private readonly life: Lifetime,
    // Ends the wait for the replies in flight.
    private readonly drop: () => void,
  ) {}

  // Nothing is sent or performed again. What was held or not yet shown is left
  // unknown: never refused, and never at rest.
  lose(): void {
    if (this.life.lost) return;
    this.life.lost = true;
    // An abandoned notice write may still land.
    const rested =
      this.life.held.size === 0 &&
      this.life.unshown.size === 0 &&
      this.life.commands === 0 &&
      !this.life.noticeTimedOut &&
      !this.life.postponed;
    // No record holds a final block: a next core would hand the package over.
    const blocked =
      this.life.view.phase === "ready" ? this.life.view.blockedBy : null;
    const repeats = blocked === null || updateBlockRepeats(blocked);
    this.life.moved();
    this.drop();
    this.life.serve();
    // Go never asked for anything: no core, or one that refused this updater.
    const untouched =
      !this.life.initialized &&
      this.life.taken.size === 0 &&
      this.life.publications === 0;
    const before = JSON.stringify(this.life.snapshot());
    const unknown = this.forget(untouched);
    // The timer asks Go, so nothing installs a ready package now.
    if (this.life.view.phase === "ready") {
      const { installsByItself, ...left } = this.life.view;
      this.life.view = left;
    }
    // A shown button would do nothing, so only a view that holds an outcome, or
    // a helper's work, stays. A choice is shown beside either.
    const restart =
      !this.life.isClosing() &&
      !this.life.handedOff &&
      reconciled(this.life.view);
    this.life.restartRequired = restart && !unknown;
    this.life.succeeds =
      this.life.restartRequired &&
      rested &&
      repeats &&
      this.life.automatic.status !== "unknown" &&
      this.life.onQuit.status !== "unknown";
    // For a successor nothing runs that could be cancelled: it has the ports.
    if (!this.life.succeeds) this.life.cancel();
    if (this.life.isClosing()) return;
    if (restart)
      this.life.view = { phase: "unavailable", code: RESTART_REQUIRED };
    if (JSON.stringify(this.life.snapshot()) === before) return;
    try {
      this.life.ports.publish(this.life.snapshot());
    } catch {
      /* The held view stays readable. */
    }
  }

  // Says whether anything that was asked may still have happened, or happen. A
  // search and the reading of a choice leave nothing of the kind.
  private forget(untouched: boolean): boolean {
    const open = new Set<Kind>([
      ...this.life.held.values(),
      ...this.life.unshown,
    ]);
    const any = (...kinds: Kind[]) => kinds.some((kind) => open.has(kind));
    // A handoff Go took stays applying: there is nothing unknown about it.
    const failure =
      this.life.handedOff || untouched
        ? null
        : unfinished(any, this.life.view.phase, this.life.initialized);
    if (failure) this.life.view = { phase: "failed", ...failure };

    const view = this.life.view;
    const noticed = any("notice", "noticeSeen", "noticeFailureResolved");
    if (
      noticed &&
      (view.phase === "available" ||
        view.phase === "ready" ||
        view.phase === "failed")
    )
      this.life.view = {
        ...view,
        notice: {
          key: view.notice?.key ?? "unconfirmed",
          seen: false,
          blockedBy: NOTICE_OUTCOME_UNKNOWN,
        },
      };

    let written = false;
    const lostChoice = (
      held: AutomaticUpdatePreference | InstallOnQuitPreference,
      write: Kind,
      read: Kind,
      unknown: string,
      unreadable: string,
    ) => {
      const code = held.status === "confirmed" ? "" : held.code;
      if (any(write) || code.endsWith("_WRITING")) {
        written = true;
        return { status: "unknown", enabled: false, code: unknown } as const;
      }
      if (any(read) || code.endsWith("_NOT_LOADED"))
        return { status: "blocked", enabled: false, code: unreadable } as const;
      return held;
    };
    this.life.automatic = lostChoice(
      this.life.automatic,
      "writeAutomaticUpdatePreference",
      "readAutomaticUpdatePreference",
      "UPDATE_AUTOMATIC_PREFERENCE_OUTCOME_UNKNOWN",
      "UPDATE_AUTOMATIC_PREFERENCE_UNREADABLE",
    ) as AutomaticUpdatePreference;
    this.life.onQuit = lostChoice(
      this.life.onQuit,
      "writeInstallOnQuitPreference",
      "readInstallOnQuitPreference",
      "UPDATE_QUIT_PREFERENCE_OUTCOME_UNKNOWN",
      "UPDATE_QUIT_PREFERENCE_UNREADABLE",
    ) as InstallOnQuitPreference;
    return failure?.recoveryRequired === true || noticed || written;
  }
}
