import {
  ProductConfigurationCommandSchema,
  ProductConfigurationResultSchema,
} from "../../../ipc/configuration/contract";
import type { SignInPorts } from "./ports";

const settleDelayMs = 2_500;

/** A single pending read owns its deadline and generation across publication. */
export function createSample(
  ports: Pick<
    SignInPorts,
    "api" | "timers" | "patch" | "snapshot" | "lifecycle"
  >,
  observationEntry: () => boolean,
  settled: (authenticated: boolean) => void,
) {
  let counter = 0;
  let settleTimer: ReturnType<typeof setTimeout> | null = null;

  function retire(): void {
    counter++;
    if (settleTimer !== null) ports.timers.clear(settleTimer);
    settleTimer = null;
  }

  function observe(): void {
    const current = ports.snapshot();
    if (
      ports.lifecycle.disposed() ||
      ports.lifecycle.booting() ||
      !observationEntry() ||
      current.status !== "current" ||
      current.runtime !== "ready" ||
      current.update.phase === "applying" ||
      current.configuration?.status !== "ready" ||
      !current.buildId ||
      current.signInObservation?.pending === true
    )
      return;
    const command = ProductConfigurationCommandSchema.safeParse({
      kind: "chatgpt.observe-sign-in",
      observationId: crypto.randomUUID(),
      buildId: current.buildId,
    });
    if (!command.success || command.data.kind !== "chatgpt.observe-sign-in")
      return;
    const request = command.data;
    const startedAt = ports.timers.now();
    const deadlineAt = startedAt + settleDelayMs;
    if (!Number.isFinite(startedAt) || !Number.isFinite(deadlineAt)) return;
    const mine = ++counter;
    const pending = {
      observationId: request.observationId,
      buildId: request.buildId,
      counter: mine,
      pending: true,
      state: "unknown" as const,
      binding: null,
    };
    // Publish the latch before transport; subscriptions/remounts cannot submit it.
    ports.patch({ signInObservation: pending });
    const active = () => {
      const state = ports.snapshot();
      return (
        !ports.lifecycle.disposed() &&
        counter === mine &&
        state.signInObservation === pending &&
        observationEntry() &&
        state.status === "current" &&
        state.runtime === "ready" &&
        state.update.phase !== "applying" &&
        state.configuration?.status === "ready" &&
        state.buildId === request.buildId
      );
    };
    const settle = (raw?: unknown) => {
      if (!active()) return;
      if (settleTimer !== null) ports.timers.clear(settleTimer);
      settleTimer = null;
      const parsed = ProductConfigurationResultSchema.safeParse(raw);
      const evidence =
        parsed.success && parsed.data.ok ? parsed.data.evidence : null;
      const now = ports.timers.now();
      const exact =
        Number.isFinite(now) &&
        now >= startedAt &&
        now < deadlineAt &&
        evidence?.kind === "chatgpt.sign-in-status" &&
        evidence.observationId === request.observationId &&
        evidence.buildId === request.buildId;
      // Never adopt the response's settings snapshot, effect intent or evidence cache.
      ports.patch({
        signInObservation: {
          ...pending,
          pending: false,
          state: exact ? evidence.state : "unknown",
          binding: exact ? evidence.binding : null,
        },
      });
      settled(exact && evidence.state === "authenticated");
    };
    // A late IPC reply cannot revive a settled read or resolve an unknown effect.
    if (!active()) return;
    settleTimer = ports.timers.set(() => settle(), settleDelayMs);
    void (async () => {
      try {
        settle(await ports.api.configure(request));
      } catch {
        settle();
      }
    })();
  }

  return { observe, retire, generation: () => counter };
}
