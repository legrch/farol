// The rows of the frozen order of task refusals: what the desktop can know of a
// command, and the answer each combination gets. A row names only what differs
// from the case in which everything is allowed.
import { readFileSync } from "node:fs";
import path from "node:path";

export const TABLE = path.join(
  import.meta.dirname,
  "../fixtures/task-command-order.txt",
);

type Facts = Readonly<Record<string, string>>;
type Choice = readonly [name: string, values: readonly string[]];

// The first value of each is the allowed one.
const flag = (name: string): Choice => [name, ["0", "1"]];
const cleared = (name: string): Choice => [name, ["1", "0"]];
const TASK: Choice = [
  "task",
  ["idle", "none", "running", "undelivered", "delivered", "unresolved"],
];
const PRESENT: Choice = ["task", ["idle", "none"]];
const PREAMBLE = [
  flag("closed"),
  flag("demo"),
  flag("pending"),
  cleared("writable"),
];
const COMMANDS: Readonly<Record<string, readonly Choice[]>> = {
  create: [cleared("ready"), cleared("page")],
  activate: [PRESENT],
  rename: [PRESENT],
  pin: [PRESENT],
  close: [TASK, flag("busy")],
  cancel: [TASK, cleared("route"), ["turn", ["none", "admitting", "running"]]],
  agent: [],
};
const THREAD = [
  flag("closing"),
  cleared("writable"),
  flag("surface"),
  flag("pending"),
  cleared("ready"),
  cleared("identity"),
  flag("live"),
];

const product = (choices: readonly Choice[]): Facts[] =>
  choices.reduce<Facts[]>(
    (rows, [name, values]) =>
      rows.flatMap((row) => values.map((value) => ({ ...row, [name]: value }))),
    [{}],
  );

const DEFAULTS: Facts = Object.fromEntries(
  [...PREAMBLE, ...THREAD, ...Object.values(COMMANDS).flat()].map(
    ([name, values]) => [name, values[0]!],
  ),
);

export type OrderRow = Readonly<{
  command: string;
  facts: Facts;
  line: string;
}>;

const row = (command: string, facts: Facts): OrderRow => ({
  command,
  facts: { ...DEFAULTS, ...facts },
  line: [
    command,
    ...Object.entries(facts)
      .filter(([name, value]) => value !== DEFAULTS[name])
      .map(([name, value]) => `${name}=${value}`),
  ].join(" "),
});

// The allowed preamble meets every case of a command; a refusing one meets the
// best and the worst of them, which shows that it is answered first.
export function orderRows(): OrderRow[] {
  const preambles = product(PREAMBLE);
  return [
    ...Object.entries(COMMANDS).flatMap(([command, choices]) => {
      const cases = product(choices);
      return preambles.flatMap((preamble, index) =>
        (index === 0 || cases.length === 1
          ? cases
          : [cases[0]!, cases.at(-1)!]
        ).map((facts) => row(command, { ...preamble, ...facts })),
      );
    }),
    ...product(THREAD).map((facts) => row("thread", facts)),
  ];
}

// The frozen answer of each row, under the row's own spelling.
export function orderTable(): ReadonlyMap<string, string> {
  return new Map(
    readFileSync(TABLE, "utf8")
      .trimEnd()
      .split("\n")
      .map((line) => line.split(" => ") as [string, string]),
  );
}

// The preamble facts, which alone answer a command they refuse.
const LEADING = new Set(PREAMBLE.map(([name]) => name));

// The answer the table holds for what is asked: the fake of Go's judgement, so
// that no rule is written twice.
export function orderAnswer(
  table: ReadonlyMap<string, string>,
  command: string,
  asked: Facts,
): string {
  const facts = { ...DEFAULTS, ...asked };
  const choices = command === "thread" ? THREAD : COMMANDS[command]!;
  const names = [...(command === "thread" ? [] : PREAMBLE), ...choices].map(
    ([name]) => name,
  );
  const spelled = (kept: readonly string[]) =>
    [
      command,
      ...kept
        .filter((name) => facts[name] !== DEFAULTS[name])
        .map((name) => `${name}=${facts[name]}`),
    ].join(" ");
  const answer =
    table.get(spelled(names)) ??
    table.get(spelled(names.filter((name) => LEADING.has(name))));
  if (answer === undefined) throw new Error(`no row for ${spelled(names)}`);
  return answer;
}
