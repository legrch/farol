// The commands of the owner: which there are, how one is sent, and when it has
// ended. One is sent once; where it outlives its request, the state is watched.
import { randomUUID } from "node:crypto";
import { updateOutcomeUnresolved } from "../../../../src/modules/release/contract/installed";
import { BridgeError } from "../../bridge/errors.ts";
import { validate, type Json } from "../../bridge/wire.ts";
import { deadline, type Channel, type Reply } from "./channel.ts";
import { RESTART_REQUIRED, type Lifetime } from "./lifetime.ts";
import { quiet } from "./view.ts";
import type { Watch } from "./watch.ts";

type Method =
  | "check"
  | "manual"
  | "scheduled"
  | "download"
  | "skip"
  | "later"
  | "prepare"
  | "restart"
  | "confirm"
  | "acknowledge"
  | "automatic"
  | "onquit";

const commandShapes: Readonly<Record<Method, string>> = {
  check: "ReleaseUpdateCheck",
  manual: "ReleaseUpdateCommand",
  scheduled: "ReleaseUpdateCommand",
  download: "ReleaseUpdateChoice",
  skip: "ReleaseUpdateChoice",
  later: "ReleaseUpdateChoice",
  prepare: "ReleaseUpdatePrepare",
  restart: "ReleaseUpdateCommand",
  confirm: "ReleaseUpdateConfirm",
  acknowledge: "ReleaseUpdateAcknowledge",
  automatic: "ReleaseUpdateAutomatic",
  onquit: "ReleaseUpdateOnQuit",
};

export class Commands {
  private ordered: Promise<unknown> = Promise.resolve();
  private queued = 0;

  constructor(
    private readonly life: Lifetime,
    private readonly channel: Channel,
    private readonly watch: Watch,
  ) {}

  async run(
    method: Method,
    fields: Readonly<Record<string, Json>>,
    ordered = false,
  ): Promise<void> {
    if (this.life.refuses()) throw new BridgeError("refused", RESTART_REQUIRED);
    if (!this.life.usable()) return;
    this.life.commands++;
    this.life.moved();
    try {
      const send = () => this.command(method, fields);
      const reply = await (ordered ? this.inOrder(send) : send());
      if (reply.kind === "pending") await this.watch.until(quiet);
      else if (reply.kind === "unknown")
        throw new BridgeError("unknown", reply.code);
      if (this.life.refuses() && !this.tells(method))
        throw new BridgeError("refused", RESTART_REQUIRED);
    } finally {
      this.life.commands--;
      await this.watch.refresh();
    }
  }

  command(
    method: Method,
    fields: Readonly<Record<string, Json>>,
  ): Promise<Reply> {
    const body = { deadlineMillis: deadline(), ...fields };
    // What the wire cannot carry is not sent: Go would ignore it as well.
    if (!validate(commandShapes[method], body))
      return Promise.resolve({ kind: "refused", code: "invalid_request" });
    return this.channel.call(`release.update.${method}`, body, randomUUID());
  }

  // Commands whose order matters go out one after another's reply.
  inOrder<T>(send: () => Promise<T>): Promise<T> {
    const sent = this.queued === 0 ? send() : this.ordered.then(send);
    this.queued++;
    const after = () => {
      this.queued--;
    };
    this.ordered = sent.then(after, after);
    return sent;
  }

  // Whether the view a loss left tells how a command under way ended.
  private tells(method: Method): boolean {
    const { view } = this.life;
    if (method === "acknowledge" && "notice" in view)
      return updateOutcomeUnresolved(view.notice?.blockedBy);
    return (
      view.phase === "failed" ||
      view.phase === "applying" ||
      view.phase === "unavailable"
    );
  }
}
