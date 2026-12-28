// A normal Quit: one attempt to have the engine install a ready update on the way
// out. The Quit has its receipt by its deadline, whatever happens.
import { randomUUID } from "node:crypto";
import {
  NormalQuitUpdateRequestSchema,
  updateOutcomeUnresolved,
  type NormalQuitUpdateReceipt,
  type NormalQuitUpdateRequest,
} from "../../../../src/modules/release/contract/installed";
import { validate, type ReleaseUpdateReceipt } from "../../bridge/wire.ts";
import {
  deadline,
  JOIN_MS,
  pause,
  type Channel,
  type Reply,
} from "./channel.ts";
import type { Lifetime } from "./lifetime.ts";
import { works } from "./outcome.ts";
import type { Watch } from "./watch.ts";

const MAX_TIMER_MS = 2_147_483_647;
const QUIT_OUTCOME_UNKNOWN = "UPDATE_QUIT_OUTCOME_UNKNOWN";
const OWNER_UNAVAILABLE = {
  status: "skipped",
  code: "UPDATE_QUIT_OWNER_UNAVAILABLE",
} as const;

type Eligibility = "eligible" | "relaunch" | "unconfirmed";

export class NormalQuit {
  private attempt: Promise<NormalQuitUpdateReceipt> | null = null;

  constructor(
    private readonly life: Lifetime,
    private readonly channel: Channel,
    private readonly watch: Watch,
  ) {}

  /** One attempt per lifetime. No wait in it passes the caller's deadline. */
  apply(request: NormalQuitUpdateRequest): Promise<NormalQuitUpdateReceipt> {
    const parsed = NormalQuitUpdateRequestSchema.safeParse(request);
    if (!parsed.success)
      return Promise.resolve({
        status: "blocked",
        code: "UPDATE_QUIT_REQUEST_INVALID",
      });
    if (this.attempt) return this.attempt;
    const wasClosing = this.life.closed;
    const { deadlineAt } = parsed.data;
    this.life.quit = { status: "pending", deadlineAt };
    this.life.moved();
    let settle!: (receipt: NormalQuitUpdateReceipt) => void;
    // Held before a port is asked, so re-entry finds this attempt.
    this.attempt = new Promise((resolve) => {
      settle = resolve;
    });
    void this.applying(deadlineAt, wasClosing).then((receipt) => {
      this.life.quit = { status: "settled", deadlineAt, receipt };
      settle(receipt);
    });
    return this.attempt;
  }

  private async applying(
    deadlineAt: number,
    wasClosing: boolean,
  ): Promise<NormalQuitUpdateReceipt> {
    if (wasClosing || this.life.lost) return this.withoutOwner();
    if (!this.life.initialized) {
      this.tell(deadlineAt);
      return OWNER_UNAVAILABLE;
    }
    // A busy owner refuses whatever the host could install, so it is not asked.
    let eligibility: Eligibility = "unconfirmed";
    if (
      !this.life.writing &&
      ![...this.life.held.values()].some((kind) => works(kind))
    )
      try {
        eligibility =
          this.life.ports.canInstallOnNormalQuit?.() === false
            ? "relaunch"
            : "eligible";
      } catch {
        eligibility = "unconfirmed";
      }
    let now = Number.NaN;
    try {
      now = this.life.ports.now();
    } catch {
      /* Without a clock no wait can be bounded. */
    }
    if (!Number.isFinite(now) || now >= deadlineAt) {
      // Go is told, so it starts nothing more, and may not apply.
      this.tell(deadlineAt);
      return Number.isFinite(now)
        ? { status: "skipped", code: "UPDATE_QUIT_DEADLINE_EXPIRED" }
        : { status: "blocked", code: "UPDATE_QUIT_CLOCK_UNREADABLE" };
    }
    let timer: ReturnType<typeof setTimeout> | undefined;
    const late = new Promise<"late">((resolve) => {
      timer = setTimeout(
        () => resolve("late"),
        Math.min(deadlineAt - now, MAX_TIMER_MS),
      );
    });
    const unknown = {
      status: "unknown",
      code: QUIT_OUTCOME_UNKNOWN,
    } as const;
    try {
      let asked = false;
      for (;;) {
        const reply = await Promise.race([
          this.askQuit(deadlineAt, eligibility),
          late,
        ]);
        if (reply === "late") return unknown;
        if (reply.kind === "pending") {
          asked = true;
          if ((await Promise.race([pause(JOIN_MS), late])) === "late")
            return unknown;
          continue;
        }
        if (
          reply.kind === "ok" &&
          validate("ReleaseUpdateReceipt", reply.data)
        ) {
          const receipt = reply.data as ReleaseUpdateReceipt;
          await Promise.race([this.watch.refresh(), late]);
          return receipt.status === "accepted"
            ? { status: "accepted", relaunch: false }
            : {
                status: receipt.status,
                code: receipt.code ?? QUIT_OUTCOME_UNKNOWN,
              };
        }
        // Only a first ask that was refused is known to have run nothing.
        return !asked &&
          (reply.kind === "busy" ||
            reply.kind === "refused" ||
            reply.kind === "unavailable")
          ? OWNER_UNAVAILABLE
          : unknown;
      }
    } finally {
      clearTimeout(timer);
    }
  }

  private askQuit(
    deadlineAt: number,
    eligibility: Eligibility,
  ): Promise<Reply> {
    return this.channel.call(
      "release.update.quit",
      {
        deadlineMillis: deadline(),
        kind: "ordinary-quit",
        deadlineAt: String(deadlineAt),
        eligibility,
      },
      randomUUID(),
    );
  }

  private tell(deadlineAt: number): void {
    if (this.life.started) void this.askQuit(deadlineAt, "unconfirmed");
  }

  private withoutOwner(): NormalQuitUpdateReceipt {
    const view = this.life.view;
    return this.life.lost &&
      view.phase === "failed" &&
      view.recoveryRequired &&
      updateOutcomeUnresolved(view.code)
      ? { status: "unknown", code: view.code }
      : OWNER_UNAVAILABLE;
  }
}
