// Plays the rows of the scenario table through the update driver: its ports are
// scripted, and the engine answers as it was recorded.
import { expect, vi } from "vitest";
import { UpdateNoticeTimeoutError } from "../../src/modules/release/app/installed";
import { InstalledUpdateViewSchema } from "../../src/modules/release/contract/installed";
import type { InstalledUpdaterPorts } from "../../src/modules/release/contract/updater";
import { UpdateDriver } from "../../apps/desktop/update/driver/driver.ts";
import { outcome, required, settle } from "./update-pipe";
import {
  canonical,
  type Command,
  type Event,
  json,
  ordered,
  Recorded,
  resolve,
  type Step,
} from "./update-recording";

export type Held = {
  resolve(value: unknown): void;
  reject(error: Error): void;
};

export function failure(answer: unknown): Error | null {
  const thrown = (answer as { throws?: unknown } | null)?.throws;
  if (thrown === "notice-timeout") return new UpdateNoticeTimeoutError();
  return thrown === "lost" ? new Error("answer lost") : null;
}

export function harness(
  present: readonly string[],
  steps: Event[][] | undefined,
) {
  const peer = new Recorded();
  let now = 1_000;
  let unreadable = false;
  let calls: unknown[][] = [];
  let done: unknown[][] = [];
  let replies: Record<string, unknown[]> = {};
  const held = new Map<string, Held[]>();
  let progress: ((value: never) => void) | undefined;
  let updater: UpdateDriver;
  // Set once the driver may refuse a command without sending it.
  let closing = false;
  let started = false;
  let closes = 0;
  let simulated = false;
  let index = 0;

  const record = (port: string, args: unknown[]) => {
    const kept = [...args];
    while (kept.length > 0 && kept.at(-1) === undefined) kept.pop();
    calls.push([port, ...json(kept)]);
  };
  const scripted = (port: string) => {
    if (!replies[port]?.length) return null;
    const answer = replies[port].shift() as {
      during?: Command;
      then?: unknown;
    } | null;
    if (answer === null || typeof answer !== "object" || !("during" in answer))
      return { answer };
    issue(answer.during);
    return { answer: answer.then };
  };
  const settled = (port: string, answer: unknown) =>
    port === "retain" && answer === null ? undefined : answer;
  const asynchronous =
    (port: string) =>
    (...args: unknown[]) => {
      if (port === "download") {
        progress = args[1] as (value: never) => void;
        record(port, [args[0]]);
      } else record(port, args);
      const reply = scripted(port);
      if (!reply)
        return new Promise((resolve_, reject) => {
          held.set(port, [
            ...(held.get(port) ?? []),
            { resolve: resolve_, reject },
          ]);
        });
      const error = failure(reply.answer);
      return error
        ? Promise.reject(error)
        : Promise.resolve(settled(port, reply.answer));
    };

  const commands: Record<string, (step: Command) => Promise<unknown>> = {
    initialize: () => updater.initialize(),
    check: (step) => updater.check(step.manual),
    manualCheck: () => updater.manualCheck(),
    scheduledCheck: () => updater.scheduledCheck(),
    download: () => updater.download("legacy"),
    skip: () => updater.skip("legacy"),
    later: () => updater.later("legacy"),
    restart: () => updater.restart(),
    restartConfirmed: (step) => updater.restartConfirmed(step.version),
    prepareLocal: (step) => updater.prepareLocal(step.expectedBuildId),
    close: () => updater.close(),
    applyOnNormalQuit: (step) =>
      updater.applyOnNormalQuit(json(step.request) as never),
    acknowledgeNotice: (step) => updater.acknowledgeNotice(step.key),
    setAutomaticUpdatePreference: (step) =>
      updater.setAutomaticUpdatePreference(step.enabled, step.scope),
    setInstallOnQuitPreference: (step) =>
      updater.setInstallOnQuitPreference(step.enabled),
  };
  const issue = (request: Command) => {
    const name = request.do as string;
    const command = commands[name];
    if (!command) throw new Error(`no command ${name}`);
    if (name === "close" || name === "applyOnNormalQuit") closing = true;
    if (name === "close") closes++;
    const running = command(request);
    if (name === "initialize") started = true;
    void running.then(
      (result) => {
        done.push(result === undefined ? [name] : [name, json(result)]);
      },
      (error: Error) => {
        done.push([name, { rejects: error.message }]);
      },
    );
  };

  const ports: Record<string, unknown> = {
    now: () => {
      if (unreadable) throw new Error("clock unreadable");
      return now;
    },
    cancelPending: () => record("cancelPending", []),
    publish: (view: unknown) => {
      record("publish", [view]);
      const error = failure(scripted("publish")?.answer);
      if (error) throw error;
    },
  };
  for (const port of required) ports[port] = asynchronous(port);
  for (const port of present) ports[port] = asynchronous(port);
  if (present.includes("canInstallOnNormalQuit"))
    ports.canInstallOnNormalQuit = () => {
      record("canInstallOnNormalQuit", []);
      const reply = scripted("canInstallOnNormalQuit");
      if (!reply) return true;
      const error = failure(reply.answer);
      if (error) throw error;
      return reply.answer;
    };
  updater = new UpdateDriver(
    peer.client,
    ports as unknown as InstalledUpdaterPorts,
  );

  // What the recording has and the driver does not send: a command Go would
  // ignore or refuse, and progress the driver drops.
  const skippable = (kind: string, method: string) => {
    const state = peer.state as { initializing: boolean } | undefined;
    return (
      kind === "progress" ||
      // The close that drains is always sent, and only once.
      (method === "close" && closes > 1) ||
      (method !== "close" &&
        (closing ||
          (method === "open" && started) ||
          (method !== "open" && (!state || state.initializing === true)) ||
          ((method === "automatic" || method === "onquit") &&
            (peer.waits("automatic") ||
              peer.waits("onquit") ||
              updater.automaticUpdatePreference().status === "unknown" ||
              updater.installOnQuitPreference().status === "unknown"))))
    );
  };

  const drain = async (label: string) => {
    for (;;) {
      await settle();
      const [kind, name] = peer.queue[0] ?? [];
      if (kind !== "send" && kind !== "progress") break;
      const method = String(name);
      if (skippable(kind, method)) {
        peer.queue.shift();
        // Go's reply to it goes too, or it would end an earlier command.
        const reply =
          kind === "send"
            ? peer.queue.findIndex(
                (event) => event[0] === "done" && event[1] === method,
              )
            : -1;
        if (reply >= 0) peer.queue.splice(reply, 1);
        peer.advance();
        continue;
      }
      // An ordered command waits for the earlier one's reply, which the real
      // adapter gives as pending once the request's deadline passes.
      const earlier =
        kind === "send" && ordered.includes(method)
          ? ordered.find((name) => peer.waits(name))
          : undefined;
      expect(earlier, `${label}: ${method} not sent`).toBeDefined();
      simulated = true;
      peer.pending.get(earlier!)!.shift()!(
        outcome({ status: "unknown", code: "update_command_pending" }),
      );
    }
    if (simulated)
      for (let poll = 0; poll < 3; poll++) {
        await vi.advanceTimersByTimeAsync(500);
        await settle();
      }
    expect(peer.queue, `${label}: unconsumed exchange`).toStrictEqual([]);
  };

  return async (raw: Step, label: string) => {
    const step = resolve(raw) as Step & Command;
    calls = [];
    done = [];
    replies = structuredClone(step.reply ?? {});
    if (step.at !== undefined) now = step.at;
    unreadable = step.clock === "unreadable";
    peer.queue = [...(steps?.[index++] ?? [])];

    if (step.do !== undefined) issue(step);
    else if (step.answer !== undefined) {
      const waiting = held.get(step.answer)?.shift();
      expect(waiting, `${label}: unanswered ${step.answer}`).toBeDefined();
      const error = failure(step.with);
      if (error) waiting!.reject(error);
      else waiting!.resolve(settled(step.answer, step.with));
    } else if (step.progress !== undefined) {
      expect(progress, `${label}: a download call`).toBeDefined();
      progress!(step.progress as never);
    }
    peer.advance();
    await drain(label);

    const view = json(updater.snapshot());
    expect(calls, `${label}: calls`).toStrictEqual(step.calls);
    expect(view, `${label}: view`).toStrictEqual(step.view);
    expect(
      InstalledUpdateViewSchema.safeParse(view).success,
      `${label}: view is a public view`,
    ).toBe(true);
    const sorted = (list: unknown[]) => list.map(canonical).sort();
    expect(sorted(done), `${label}: done`).toStrictEqual(
      sorted(step.done ?? []),
    );
    if (step.handoffSafe !== undefined)
      expect(updater.ownerHandoffSafe(), `${label}: handoffSafe`).toBe(
        step.handoffSafe,
      );
    if (step.quit !== undefined)
      expect(updater.normalQuitUpdateState(), `${label}: quit`).toStrictEqual(
        step.quit,
      );
    expect(
      Object.values(replies).flat(),
      `${label}: unused replies`,
    ).toStrictEqual([]);
    expect(peer.unrecorded(), `${label}: unrecorded requests`).toStrictEqual(
      [],
    );
  };
}
