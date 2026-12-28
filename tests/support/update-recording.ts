// Two replays share one scripted pipe. The scenario table says what each port is
// called with and what the desktop shows; the recorded exchange says what Go
// asked and answered when the same rows ran through the real adapter. Neither
// holds an expectation of this file.
import { readFileSync } from "node:fs";
import { expect } from "vitest";
import type { Client } from "../../apps/desktop/bridge/client.ts";
import type { Outcome } from "../../apps/desktop/bridge/wire.ts";
import { type Fields, ok, outcome } from "./update-pipe";

export type Step = Readonly<{
  do?: string;
  answer?: string;
  with?: unknown;
  progress?: unknown;
  reply?: Record<string, unknown[]>;
  at?: number;
  clock?: string;
  calls: unknown[][];
  view: unknown;
  done?: unknown[][];
  handoffSafe?: boolean;
  quit?: unknown;
}>;

// What a command step may carry, as the method of its name takes it.
export type Command = Readonly<{
  do: string;
  manual: boolean;
  version: string;
  expectedBuildId?: string;
  request: unknown;
  key: string;
  enabled: boolean;
  scope?: "download-and-install";
}>;

export type Table = Readonly<{
  codes: Record<
    "recheckable" | "confirmedOnly" | "final" | "unresolved",
    string[]
  >;
  values: Fields;
  givens: Record<string, { ports: string[]; steps: Step[] }>;
  cases: { name: string; given?: string; ports?: string[]; steps: Step[] }[];
}>;

// An event names its values by their place in the list.
export type Event = [string, string | number, number?];

export type Exchange = Readonly<{
  values: unknown[];
  rows: Record<string, Event[][]>;
}>;

export type Codes = Readonly<{
  go: string[];
  ports: string[];
  desktop: string[];
  table: string[];
}>;

export const fixture = <T>(name: string): T =>
  JSON.parse(
    readFileSync(new URL(`../fixtures/${name}`, import.meta.url), "utf8"),
  ) as T;

export const table = fixture<Table>("release-updater-cases.json");

export const recorded = fixture<Exchange>("release-update-wire.json");

// The rows the Go rules answer otherwise; the module document says how.
export const differing = [
  "check: pinned: an UNKNOWN discovery code without the flag is not fenced",
  "download: pinned: an UNKNOWN download code without the flag is not fenced",
  "download: pinned: an UNKNOWN retention code without the flag is not fenced",
  "handoff: pinned: an unrecognized restart status stays applying",
];

export function resolve(node: unknown): unknown {
  if (typeof node === "string" && node.startsWith("$")) {
    const name = node.slice(1);
    if (!(name in table.values)) throw new Error(`no value ${node}`);
    return resolve(table.values[name]);
  }
  if (Array.isArray(node)) return node.map(resolve);
  if (node !== null && typeof node === "object")
    return Object.fromEntries(
      Object.entries(node).map(([key, value]) => [key, resolve(value)]),
    );
  return node;
}

export const json = <T>(value: T): T =>
  value === undefined ? value : (JSON.parse(JSON.stringify(value)) as T);

export const canonical = (value: unknown): string =>
  JSON.stringify(value, (_key, entry: unknown) =>
    entry && typeof entry === "object" && !Array.isArray(entry)
      ? Object.fromEntries(Object.entries(entry).sort())
      : entry,
  );

export const ordered = [
  "download",
  "skip",
  "later",
  "restart",
  "confirm",
  "automatic",
  "onquit",
];

export type Waiting = { body: Fields; reply: (value: Outcome) => void };

/** Plays Go: one recorded step at a time, as far as the driver lets it. */
export class Recorded {
  queue: Event[] = [];
  state: unknown;
  readonly sent: (Waiting & { method: string })[] = [];
  readonly pending = new Map<string, ((value: Outcome) => void)[]>();
  private next: ((value: Outcome) => void) | null = null;
  private readonly answers = new Map<string, Waiting>();
  private readonly progress: Waiting[] = [];

  readonly client: Pick<Client, "request"> = {
    request: (name, body) =>
      new Promise<Outcome>((reply) => {
        const method = name.slice("release.update.".length);
        const { deadlineMillis: _deadline, ...rest } = body as Fields;
        if (method === "status")
          reply(
            this.state === undefined
              ? outcome({ status: "refused", code: "update_not_open" })
              : ok(this.state),
          );
        else if (method === "next") this.next = reply;
        else if (method === "answer")
          this.answers.set(rest.effect as string, { body: rest, reply });
        else if (method === "progress")
          this.progress.push({ body: rest, reply });
        else this.sent.push({ method, body: rest, reply });
        this.advance();
      }),
  };

  advance(): void {
    for (;;) {
      const event = this.queue[0];
      if (!event) return;
      const [kind, first, second] = event;
      const method = String(first);
      const value = (at: unknown) => recorded.values[at as number];
      if (kind === "state") {
        this.queue.shift();
        this.state = value(first);
      } else if (kind === "effect") {
        const reply = this.next;
        if (!reply) return;
        this.next = null;
        this.queue.shift();
        reply(ok({ effect: value(first) }));
      } else if (kind === "answer") {
        const expected = value(first) as { effect: string; kind: string };
        const got = this.answers.get(expected.effect);
        if (!got) return;
        expect(got.body, `answer of ${expected.kind}`).toStrictEqual(expected);
        this.answers.delete(expected.effect);
        this.queue.shift();
        got.reply(ok());
      } else if (kind === "progress") {
        const at = this.progress.findIndex(
          (item) => canonical(item.body) === canonical(value(first)),
        );
        if (at < 0) return;
        this.queue.shift();
        this.progress.splice(at, 1)[0]!.reply(ok());
      } else if (kind === "send") {
        const at = this.sent.findIndex((item) => item.method === method);
        if (at < 0) return;
        const item = this.sent.splice(at, 1)[0]!;
        // The legacy tape predates offer identity. Assert the additional
        // field separately from the original command bytes.
        const expected = ["download", "skip", "later"].includes(method)
          ? { ...(value(second) as Fields), offer: "legacy" }
          : value(second);
        expect(item.body, `body of ${first}`).toStrictEqual(expected);
        this.queue.shift();
        this.pending.set(method, [
          ...(this.pending.get(method) ?? []),
          item.reply,
        ]);
      } else if (kind === "done") {
        this.queue.shift();
        this.pending.get(method)?.shift()?.(outcome(value(second)));
      } else throw new Error(`unknown event ${kind}`);
    }
  }

  waits(method: string): boolean {
    return (this.pending.get(method)?.length ?? 0) > 0;
  }

  /** Every request the recording did not have. */
  unrecorded(): string[] {
    return [
      ...this.sent.map((item) => item.method),
      ...[...this.answers.keys()].map((id) => `answer ${id}`),
      ...this.progress.map(() => "progress"),
    ];
  }
}
