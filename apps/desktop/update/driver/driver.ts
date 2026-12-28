// The desktop's side of an update: the public methods of the updater, each
// handed to the part that does it. The policy and the state are the engine's.
//
// lifetime.ts   the state the parts share
// command.ts    the commands of the owner; preference.ts, the two choices
// channel.ts    one request to the engine and what may be sent again
// watch.ts      the state of the engine followed, and its effects taken
// effects.ts    what each effect does; package.ts, those of a package
// answer.ts     how a port's result is answered
// quit.ts       a normal Quit; close.ts, the end the owner asked for
// loss.ts       the end of the channel; outcome.ts, what is left unknown
// view.ts       how the engine's state is shown
import { randomUUID } from "node:crypto";
import type {
  NormalQuitUpdateReceipt,
  NormalQuitUpdateRequest,
  NormalQuitUpdateState,
} from "../../../../src/modules/release/contract/installed";
import type {
  AutomaticUpdatePreference,
  AutomaticUpdatePreferenceResult,
  ConfirmedUpdateRestart,
  InstallOnQuitPreference,
  InstallOnQuitPreferenceResult,
  InstalledUpdaterPorts,
  UpdateView,
} from "../../../../src/modules/release/contract/updater";
import type { Client } from "../../bridge/client.ts";
import type { BridgeError } from "../../bridge/errors.ts";
import { Channel, deadline } from "./channel.ts";
import { Closing } from "./close.ts";
import { Commands } from "./command.ts";
import { Effects } from "./effects.ts";
import { Lifetime, RESTART_REQUIRED } from "./lifetime.ts";
import { Loss } from "./loss.ts";
import { Preferences } from "./preference.ts";
import { NormalQuit } from "./quit.ts";
import { stateOf } from "./view.ts";
import { Watch } from "./watch.ts";

/**
 * One installed updater lifetime as the Go service runs it. Go holds the state
 * and decides; this performs each effect it asks for through the desktop's
 * ports, once, and keeps what Go last published or answered for the reads that
 * cannot wait. Once the channel is lost nothing is sent or performed again, and
 * every command of the owner is refused with UPDATE_RESTART_REQUIRED; a core
 * that replaced the lost one is given to a `successor`.
 */
export class UpdateDriver {
  private readonly life: Lifetime;
  private readonly channel: Channel;
  private readonly loss: Loss;
  private readonly watch: Watch;
  private readonly commands: Commands;
  private readonly preferences: Preferences;
  private readonly normalQuit: NormalQuit;
  private readonly closing: Closing;

  constructor(
    client: Pick<Client, "request">,
    ports: InstalledUpdaterPorts,
    // Told of the core of this lifetime, whose methods the ports use too.
    private readonly over: (client: Pick<Client, "request">) => void = () =>
      undefined,
  ) {
    over(client);
    const life = (this.life = new Lifetime(ports));
    const loss = (this.loss = new Loss(life, () => this.channel.drop()));
    const channel = (this.channel = new Channel(life, client, () =>
      loss.lose(),
    ));
    const effects = new Effects(life, channel, loss, () =>
      this.watch.refresh(),
    );
    const watch = (this.watch = new Watch(life, channel, loss, effects));
    this.commands = new Commands(life, channel, watch);
    this.preferences = new Preferences(life, this.commands, watch);
    this.normalQuit = new NormalQuit(life, channel, watch);
    this.closing = new Closing(life, channel, watch);
  }

  snapshot(): UpdateView {
    return this.life.snapshot();
  }

  ownerHandoffSafe(): boolean {
    // A window opened after the loss binds to the view that asks for a restart.
    const owned =
      this.life.restartRequired || (this.life.safe && !this.life.lost);
    return owned && !this.life.isClosing() && !this.life.noticeTimedOut;
  }

  automaticUpdatePreference(): AutomaticUpdatePreference {
    return this.life.automatic;
  }

  installOnQuitPreference(): InstallOnQuitPreference {
    return this.life.onQuit;
  }

  normalQuitUpdateState(): NormalQuitUpdateState {
    return this.life.quit;
  }

  initialize(): Promise<void> {
    if (this.life.started || this.life.isClosing()) return Promise.resolve();
    this.life.started = true;
    return this.open();
  }

  check(manual = false): Promise<void> {
    return this.commands.run("check", { manual });
  }

  manualCheck(): Promise<void> {
    return this.commands.run("manual", {});
  }

  /** The timer's. Nobody waits for its answer, so a loss refuses nothing. */
  async scheduledCheck(): Promise<void> {
    try {
      await this.commands.run("scheduled", {});
    } catch (error) {
      if ((error as Partial<BridgeError>).code !== RESTART_REQUIRED)
        throw error;
    }
  }

  download(offer = ""): Promise<void> {
    return this.commands.run("download", { offer }, true);
  }

  skip(offer = ""): Promise<void> {
    return this.commands.run("skip", { offer }, true);
  }

  later(offer = ""): Promise<void> {
    if (
      this.life.usable() &&
      this.life.view.phase === "ready" &&
      offer &&
      this.life.view.offer === offer
    )
      this.life.postponed = true;
    return this.commands.run("later", { offer }, true);
  }

  prepareLocal(expectedReadyBuildId?: string): Promise<void> {
    return this.commands.run(
      "prepare",
      expectedReadyBuildId === undefined
        ? {}
        : { expectedBuildId: expectedReadyBuildId },
    );
  }

  restartConfirmed(version: string): Promise<void> {
    return this.restart({ kind: "interrupt-browser", version });
  }

  restart(confirmation?: ConfirmedUpdateRestart): Promise<void> {
    return confirmation
      ? this.commands.run("confirm", { version: confirmation.version }, true)
      : this.commands.run("restart", {}, true);
  }

  acknowledgeNotice(key: string): Promise<void> {
    return this.commands.run("acknowledge", { key });
  }

  setAutomaticUpdatePreference(
    enabled: boolean,
    scope?: "download-and-install",
  ): Promise<AutomaticUpdatePreferenceResult> {
    return this.preferences.setAutomatic(enabled, scope);
  }

  setInstallOnQuitPreference(
    enabled: boolean,
  ): Promise<InstallOnQuitPreferenceResult> {
    return this.preferences.setOnQuit(enabled);
  }

  /** One attempt per lifetime. No wait in it passes the caller's deadline. */
  applyOnNormalQuit(
    request: NormalQuitUpdateRequest,
  ): Promise<NormalQuitUpdateReceipt> {
    return this.normalQuit.apply(request);
  }

  /** Resolves only on a close Go confirmed. */
  close(): Promise<void> {
    return this.closing.close();
  }

  /**
   * The next lifetime, over the core that replaced a lost one: it begins as a
   * launch does, from the records on disk, and nothing is asked again for this
   * one. Null where the lost core left anything open. That is known here, since
   * every effect runs in this process through the ports: what Go asked and was
   * not taken never ran. The ports stay, with what they hold as unknown.
   */
  successor(client: Pick<Client, "request">): UpdateDriver | null {
    if (!this.life.succeeds || this.life.isClosing()) return null;
    this.life.succeeds = false;
    const next = new UpdateDriver(client, this.life.ports, this.over);
    next.life.limit = this.life.limit;
    return next;
  }

  private async open(): Promise<void> {
    const opened = this.channel.call(
      "release.update.open",
      {
        deadlineMillis: deadline(),
        ports: {
          readAutomatic: !!this.life.ports.readAutomaticUpdatePreference,
          writeAutomatic: !!this.life.ports.writeAutomaticUpdatePreference,
          readOnQuit: !!this.life.ports.readInstallOnQuitPreference,
          writeOnQuit: !!this.life.ports.writeInstallOnQuitPreference,
          notice: !!this.life.ports.notice,
          noticeSeen: !!this.life.ports.noticeSeen,
          failureResolved: !!this.life.ports.noticeFailureResolved,
          prepareLocal: !!this.life.ports.prepareLocal,
          applyOnQuit: !!this.life.ports.applyOnQuit,
        },
      },
      randomUUID(),
    );
    // Go asks for effects while it initializes, so they are taken at once.
    void this.watch.poll();
    const reply = await opened;
    this.life.serve();
    const state = reply.kind === "ok" ? stateOf(reply.data) : null;
    if (!state || state.initializing) {
      // An initialize that still runs or failed is read from its state.
      if (!state && reply.kind !== "pending" && reply.kind !== "unknown")
        return this.loss.lose();
      await this.watch.until((observed) => !observed.initializing);
    }
    if (this.life.lost) return;
    this.life.initialized = true;
    await this.watch.refresh();
  }
}
