// Each effect the engine asks for is performed once, through the port of its
// kind, and answered once. An effect whose outcome is unknown is answered so,
// and is never performed again.
import { randomUUID } from "node:crypto";
import {
  AutomaticUpdatePreferenceResultSchema,
  AutomaticUpdatePreferenceSchema,
  InstallOnQuitPreferenceResultSchema,
  InstallOnQuitPreferenceSchema,
} from "../../../../src/modules/release/contract/installed";
import {
  validate,
  type Json,
  type ReleaseUpdateEffect,
} from "../../bridge/wire.ts";
import {
  acknowledged,
  answerShapes,
  chosen,
  handoff,
  LOST,
  type Answered,
} from "./answer.ts";
import type { Channel } from "./channel.ts";
import type { Lifetime } from "./lifetime.ts";
import type { Loss } from "./loss.ts";
import { Packages } from "./package.ts";
import { phaseView } from "./view.ts";

export class Effects {
  private readonly packages: Packages;

  constructor(
    private readonly life: Lifetime,
    private readonly channel: Channel,
    private readonly loss: Loss,
    private readonly refresh: () => Promise<void>,
  ) {
    this.packages = new Packages(life, channel);
  }

  async perform(id: string, effect: ReleaseUpdateEffect): Promise<void> {
    const kind = effect.kind as Answered;
    let body: Json;
    try {
      body = await this.ask(id, effect);
    } catch (error) {
      // A notice write that timed out was abandoned, not cancelled, so it may
      // still land: nothing is confirmed after it.
      if ((error as Error | null)?.name === "UpdateNoticeTimeoutError") {
        this.life.noticeTimedOut = true;
        this.life.safe = false;
      }
      body = LOST;
    }
    await this.answer(id, kind, body);
  }

  async answer(id: string, kind: Answered, body: Json): Promise<void> {
    if (this.life.lost) return;
    this.life.activity++;
    const reply = await this.channel.call(
      "release.update.answer",
      {
        effect: id,
        kind,
        body: validate(answerShapes[kind], body) ? body : LOST,
      },
      randomUUID(),
    );
    if (this.life.lost || reply.kind === "busy") return;
    // An effect Go no longer awaits was abandoned there; any other refusal
    // leaves it waiting for an answer that is never sent twice.
    if (
      reply.kind !== "ok" &&
      !(
        reply.kind === "refused" &&
        reply.code === "update_effect_not_outstanding"
      )
    )
      return this.loss.lose();
    if (
      reply.kind === "ok" &&
      (body as { result?: unknown }).result === "accepted"
    )
      this.handOff();
    if (this.life.held.delete(id) && kind !== "publish")
      this.life.unshown.add(kind);
    void this.refresh();
  }

  private ask(id: string, effect: ReleaseUpdateEffect): Promise<Json> {
    switch (effect.kind) {
      case "recover":
        return this.packages.recover();
      case "discover":
        return this.packages.discover();
      case "download":
        return this.packages.download(id, effect);
      case "prepareLocal":
        return this.packages.prepareLocal();
      case "retain":
        return this.packages.retain(effect);
      case "skip":
        return this.skip(effect);
      case "defer":
        return this.defer(effect);
      case "restart":
        return this.restart(effect);
      case "applyOnQuit":
        return this.applyOnQuit(effect);
      case "notice":
        return this.notice(effect);
      case "noticeSeen":
        return this.noticeSeen(effect);
      case "noticeFailureResolved":
        return this.noticeFailureResolved();
      case "readAutomaticUpdatePreference":
        return this.readAutomatic();
      case "writeAutomaticUpdatePreference":
        return this.writeAutomatic(effect);
      case "readInstallOnQuitPreference":
        return this.readOnQuit();
      case "writeInstallOnQuitPreference":
        return this.writeOnQuit(effect);
      case "publish":
      case "cancelPending":
        return Promise.resolve(LOST);
    }
  }

  private async skip(effect: ReleaseUpdateEffect): Promise<Json> {
    return acknowledged(await this.life.ports.skip(effect.buildId!));
  }

  private async defer(effect: ReleaseUpdateEffect): Promise<Json> {
    return acknowledged(await this.life.ports.defer(effect.buildId!));
  }

  private async restart(effect: ReleaseUpdateEffect): Promise<Json> {
    const update = this.packages.named(effect);
    const version = effect.confirmedVersion;
    return handoff(
      await (version === undefined
        ? this.life.ports.restart(update)
        : this.life.ports.restart(update, {
            kind: "interrupt-browser",
            version,
          })),
      false,
    );
  }

  private async applyOnQuit(effect: ReleaseUpdateEffect): Promise<Json> {
    return handoff(
      await this.life.ports.applyOnQuit!(this.packages.named(effect), {
        kind: "ordinary-quit",
        deadlineAt: Number(effect.deadlineAt),
        relaunch: false,
        requestQuit: false,
      }),
      true,
    );
  }

  private async notice(effect: ReleaseUpdateEffect): Promise<Json> {
    const { automaticUpdatePreference, installOnQuitPreference, ...view } =
      effect.view!;
    const notice = await this.life.ports.notice!(
      phaseView(view),
      effect.version ?? null,
      effect.reuse === true,
    );
    return {
      result: "notice",
      notice: {
        key: notice.key,
        seen: notice.seen,
        ...(notice.blockedBy === null ? {} : { blockedBy: notice.blockedBy }),
      },
    };
  }

  private async noticeSeen(effect: ReleaseUpdateEffect): Promise<Json> {
    return acknowledged(await this.life.ports.noticeSeen!(effect.key!));
  }

  private async noticeFailureResolved(): Promise<Json> {
    return acknowledged(await this.life.ports.noticeFailureResolved!());
  }

  private async readAutomatic(): Promise<Json> {
    return chosen(
      AutomaticUpdatePreferenceSchema.parse(
        await this.life.ports.readAutomaticUpdatePreference!(),
      ),
    );
  }

  private async writeAutomatic(effect: ReleaseUpdateEffect): Promise<Json> {
    return chosen(
      AutomaticUpdatePreferenceResultSchema.parse(
        await this.life.ports.writeAutomaticUpdatePreference!(
          effect.enabled!,
          effect.scope,
        ),
      ),
    );
  }

  private async readOnQuit(): Promise<Json> {
    const read = InstallOnQuitPreferenceSchema.safeParse(
      await this.life.ports.readInstallOnQuitPreference!(),
    );
    // A record of another shape is no consent, which is not unreadable.
    return read.success
      ? chosen(read.data)
      : { result: "blocked", code: "UPDATE_QUIT_PREFERENCE_INVALID" };
  }

  private async writeOnQuit(effect: ReleaseUpdateEffect): Promise<Json> {
    const written = InstallOnQuitPreferenceResultSchema.safeParse(
      await this.life.ports.writeInstallOnQuitPreference!(effect.enabled!),
    );
    // An echo of another shape is a mismatch, as one of another value is.
    return written.success
      ? chosen(written.data)
      : { result: "unknown", code: "UPDATE_QUIT_PREFERENCE_ACK_MISMATCH" };
  }

  // Go took the helper's acceptance. It shows applying without publishing it
  // for a Quit, so the ready view is not left to say otherwise.
  private handOff(): void {
    this.life.handedOff = true;
    if (this.life.view.phase === "ready")
      this.life.view = { phase: "applying", version: this.life.view.version };
  }
}
