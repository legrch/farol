// One request to the engine: how long it may take, what its reply means, and
// what may be sent again. Only a refusal for backpressure is, since it ran
// nothing; a reply that says the engine is gone ends the lifetime.
import { RequestNotSentError } from "../../bridge/errors.ts";
import type { Client } from "../../bridge/client.ts";
import type { Json, Outcome } from "../../bridge/wire.ts";
import type { Lifetime } from "./lifetime.ts";

// How long Go may hold one request, and how much longer the client waits for its
// reply: a reply the client gives up on fails the whole pipe.
const WAIT_MS = 14_000;
const REPLY_MS = 20_000;
// Between two asks of a command that is joined by asking again.
export const JOIN_MS = 50;
// A backpressure refusal ran nothing, so the same request may go again. A
// command gives up; effects and answers are asked for until the channel ends.
export const ATTEMPTS = 5;
export const RETRY_MS = 50;
const MAX_RETRY_MS = 1_000;

export type Reply =
  | Readonly<{ kind: "ok"; data: unknown }>
  // The command still runs: this is not its outcome.
  | Readonly<{ kind: "pending" }>
  // Refused for backpressure every time it was sent: nothing ran.
  | Readonly<{ kind: "busy" }>
  | Readonly<{ kind: "refused" | "unavailable" | "unknown"; code: string }>
  // Nothing will answer on this channel again.
  | Readonly<{ kind: "gone" }>;

const GONE: Reply = { kind: "gone" };

export const pause = (millis: number): Promise<void> =>
  new Promise((resolve) => setTimeout(resolve, millis));
export const deadline = (): string => String(Date.now() + WAIT_MS);

export class Channel {
  private readonly waiting = new Set<() => void>();

  constructor(
    private readonly life: Lifetime,
    private readonly client: Pick<Client, "request">,
    private readonly lose: () => void,
  ) {}

  async call(
    method: string,
    body: Json | (() => Json),
    operationId?: string,
  ): Promise<Reply> {
    // Giving up on these would leave an update unknown for a busy moment.
    const persistent =
      method === "release.update.next" || method === "release.update.answer";
    for (let attempt = 1; ; attempt++) {
      if (this.life.lost) return GONE;
      let outcome: Outcome | "gone" | "busy";
      try {
        outcome = await this.unlessLost(
          this.client.request(
            method,
            typeof body === "function" ? body() : body,
            {
              ...(operationId ? { operationId } : {}),
              timeoutMs: REPLY_MS,
            },
          ),
        );
      } catch (error) {
        outcome =
          error instanceof RequestNotSentError && error.code === "backpressure"
            ? "busy"
            : "gone";
      }
      if (
        typeof outcome !== "string" &&
        outcome.status === "unavailable" &&
        outcome.code === "handler_backpressure"
      )
        outcome = "busy";
      if (outcome === "busy") {
        if (persistent ? this.life.ended : attempt >= ATTEMPTS)
          return { kind: "busy" };
        await pause(Math.min(RETRY_MS * attempt, MAX_RETRY_MS));
        continue;
      }
      if (
        outcome === "gone" ||
        (outcome.status === "unavailable" &&
          outcome.code === "update_unavailable")
      ) {
        this.lose();
        return GONE;
      }
      if (outcome.status === "ok") return { kind: "ok", data: outcome.data };
      const code = outcome.code ?? "";
      if (code === "update_command_pending") return { kind: "pending" };
      return {
        kind:
          outcome.status === "unavailable"
            ? "unavailable"
            : outcome.status === "unknown"
              ? "unknown"
              : "refused",
        code,
      };
    }
  }

  // A reply in flight is not waited for once the channel is known to be lost.
  private unlessLost<T>(work: Promise<T>): Promise<T | "gone"> {
    return new Promise((resolve, reject) => {
      const drop = () => resolve("gone");
      this.waiting.add(drop);
      work.then(
        (value) => {
          this.waiting.delete(drop);
          resolve(value);
        },
        (error: unknown) => {
          this.waiting.delete(drop);
          reject(error);
        },
      );
    });
  }

  /** Ends the wait for every reply still in flight. */
  drop(): void {
    for (const drop of this.waiting) drop();
    this.waiting.clear();
  }
}
