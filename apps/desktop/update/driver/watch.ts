// How the state of the engine is followed: it is asked for, it is published by
// the engine, and the effects the engine hands out are taken in their order.
import {
  validate,
  type Json,
  type ReleaseUpdateEffect,
  type ReleaseUpdateNextResult,
  type ReleaseUpdateState,
  type ReleaseUpdateView,
} from "../../bridge/wire.ts";
import { DONE, LOST } from "./answer.ts";
import {
  ATTEMPTS,
  deadline,
  pause,
  RETRY_MS,
  type Channel,
} from "./channel.ts";
import type { Effects } from "./effects.ts";
import type { Lifetime } from "./lifetime.ts";
import type { Loss } from "./loss.ts";
import { automaticChoice, phaseView, quitChoice, stateOf } from "./view.ts";

// Between two observations of a command that outlived its request.
const WATCH_MS = 500;

export class Watch {
  private refreshing: Promise<void> | null = null;
  private stale = false;

  constructor(
    private readonly life: Lifetime,
    private readonly channel: Channel,
    private readonly loss: Loss,
    private readonly effects: Effects,
  ) {}

  private async observe(): Promise<ReleaseUpdateState | null> {
    const published = this.life.publications;
    const before = this.life.activity;
    const reply = await this.channel.call("release.update.status", {});
    const state = reply.kind === "ok" ? stateOf(reply.data) : null;
    if (!state || this.life.lost) return null;
    if (state.lost) {
      this.loss.lose();
      return null;
    }
    // A view published since the question is newer than the answer may be.
    if (published !== this.life.publications) return state;
    this.hold(state.view);
    this.life.automatic =
      automaticChoice(
        state.view.automaticUpdatePreference ??
          state.heldAutomaticUpdatePreference,
      ) ?? this.life.automatic;
    this.life.onQuit =
      quitChoice(
        state.view.installOnQuitPreference ?? state.heldInstallOnQuitPreference,
      ) ?? this.life.onQuit;
    if (
      before === this.life.activity &&
      this.life.held.size === 0 &&
      this.life.commands === 0
    ) {
      this.life.safe = state.handoffSafe;
      this.life.unshown.clear();
    }
    return state;
  }

  refresh(): Promise<void> {
    if (this.refreshing) {
      this.stale = true;
      return this.refreshing;
    }
    const again = async () => {
      do {
        this.stale = false;
        await this.observe();
      } while (this.stale && !this.life.lost);
      this.refreshing = null;
    };
    if (this.life.lost) return Promise.resolve();
    return (this.refreshing = again());
  }

  // A command that outlived its request is never sent again. It has ended once
  // nothing is held here and Go is twice seen at rest.
  async until(ended: (state: ReleaseUpdateState) => boolean): Promise<void> {
    let rested = 0;
    while (!this.life.lost && rested < 2) {
      const before = this.life.activity;
      const state = await this.observe();
      // A closing owner starts nothing more, and may show its work forever.
      rested =
        state &&
        (this.life.isClosing() || ended(state)) &&
        this.life.held.size === 0 &&
        before === this.life.activity
          ? rested + 1
          : 0;
      if (rested < 2) await pause(WATCH_MS);
    }
  }

  async poll(): Promise<void> {
    let refusals = 0;
    while (!this.life.lost) {
      // Backpressure can outlast a deadline, so each attempt names its own.
      const reply = await this.channel.call("release.update.next", () => ({
        deadlineMillis: deadline(),
      }));
      // A reply already resolved is not taken back by a loss in the same turn.
      // Busy is given only once the driver has closed.
      if (this.life.lost || reply.kind === "busy") return;
      if (
        reply.kind === "ok" &&
        validate("ReleaseUpdateNextResult", reply.data)
      ) {
        const { effect } = reply.data as ReleaseUpdateNextResult;
        if (effect) this.take(effect);
        continue;
      }
      // A drained service after this driver's close hands out nothing more.
      if (
        this.life.closed &&
        reply.kind === "unavailable" &&
        reply.code === "update_closed"
      )
        return;
      if (
        reply.kind === "refused" &&
        reply.code === "update_not_open" &&
        !this.life.servingNow &&
        ++refusals < ATTEMPTS
      ) {
        await pause(RETRY_MS);
        continue;
      }
      return this.loss.lose();
    }
  }

  // Publications and cancellation are done here, in the order taken; every other
  // effect runs beside the rest.
  private take(effect: ReleaseUpdateEffect): void {
    if (this.life.lost) return;
    this.life.serve();
    const id = effect.effect;
    if (id !== undefined) {
      if (this.life.taken.has(id)) return;
      this.life.taken.add(id);
    }
    this.life.moved();
    this.dispatch(effect);
    // Go may have changed what it shows without publishing it, as it does for a
    // choice being written or a view its notice is still being asked for.
    void this.refresh();
  }

  private dispatch(effect: ReleaseUpdateEffect): void {
    const id = effect.effect;
    if (effect.kind === "cancelPending") return this.life.cancel();
    if (effect.kind === "publish") {
      const body = this.publish(effect.view);
      if (id === undefined) return;
      this.life.held.set(id, "publish");
      void this.effects.answer(id, "publish", body);
      return;
    }
    if (id === undefined) return;
    this.life.held.set(id, effect.kind);
    const work: Promise<void> = this.effects
      .perform(id, effect)
      .finally(() => this.life.running.delete(work));
    this.life.running.add(work);
  }

  private hold(view: ReleaseUpdateView): void {
    this.life.view = phaseView(view);
    this.life.automatic =
      automaticChoice(view.automaticUpdatePreference) ?? this.life.automatic;
    this.life.onQuit =
      quitChoice(view.installOnQuitPreference) ?? this.life.onQuit;
  }

  private publish(view: ReleaseUpdateView | undefined): Json {
    if (!view) return LOST;
    this.life.publications++;
    this.life.unshown.clear();
    this.hold(view);
    try {
      this.life.ports.publish(this.life.snapshot());
      return DONE;
    } catch {
      return LOST;
    }
  }
}
