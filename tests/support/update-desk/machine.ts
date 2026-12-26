// One machine of the update suite, what runs on it and what is left there.
import { spawn, type ChildProcess } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import { setTimeout as delay } from "node:timers/promises";

// @ts-expect-error the tooling scripts carry no types
import { treeDigest } from "../../../tooling/artifact-digest.mjs";
import type { Desk, Release } from "./desk";

const limit = 60_000;
export async function until<T>(what: string, look: () => T | Promise<T>) {
  const end = performance.now() + limit;
  for (;;) {
    const found = await look();
    if (found) return found;
    if (performance.now() > end) throw new Error(`never: ${what}`);
    await delay(20);
  }
}

const node = `#!${process.execPath}\n`;
const stubs = {
  // Named .cjs: a file below this repository is otherwise read as a module.
  "PlistBuddy.cjs": `${node}const fs = require("node:fs");
const [, , , print, file] = process.argv;
const found = new RegExp("<key>" + print.slice(7) + "</key>\\\\s*<string>([^<]*)</string>").exec(fs.readFileSync(file, "utf8"));
if (!found) process.exit(1);
console.log(found[1]);
`,
  // The open files of the processes of this machine, as lsof prints them. Other
  // machines run beside it with images of the same names.
  "lsof.cjs": `${node}const fs = require("node:fs");
for (const pid of fs.readdirSync("/proc").filter((name) => /^[0-9]+$/.test(name)))
  try {
    const mine = (name) => name.includes(require("node:path").dirname(__dirname) + "/");
    const open = fs.readdirSync("/proc/" + pid + "/fd").flatMap((fd) => {
      try {
        return ["n" + fs.readlinkSync("/proc/" + pid + "/fd/" + fd)];
      } catch {
        return [];
      }
    });
    const names = ["n" + fs.readlinkSync("/proc/" + pid + "/exe"), ...open].filter(mine);
    console.log(["p" + pid, ...names].join("\\n"));
  } catch {
    // another user's, or ended meanwhile
  }
`,
  "ps.cjs": `${node}const fs = require("node:fs");
for (const pid of fs.readdirSync("/proc").filter((name) => /^[0-9]+$/.test(name)))
  try {
    const command = fs.readFileSync("/proc/" + pid + "/cmdline", "utf8").replaceAll("\\0", " ");
    if (command.includes(require("node:path").dirname(__dirname) + "/")) console.log(command);
  } catch {
    // ended meanwhile
  }
`,
};

export type View = Readonly<{
  phase: string;
  version?: string;
  code?: string;
  blockedBy?: string | null;
  recoveryRequired?: boolean;
}>;
type Message = Readonly<{
  view?: View;
  stage?: string;
  started?: true;
  answered?: true;
  failed?: string;
}>;

/** A folder for machines: Farol refuses a profile below one others can write,
 * as /tmp is. */
export function scratch(prefix: string) {
  const parent = path.resolve(import.meta.dirname, "../../../_output/tmp");
  fs.mkdirSync(parent, { recursive: true, mode: 0o700 });
  return fs.realpathSync(fs.mkdtempSync(path.join(parent, prefix)));
}

export function createMachine(desk: Desk) {
  const root = scratch("u-");
  const at = (...names: string[]) => path.join(root, ...names);
  const home = at("home");
  const slot = at("home/Applications/Farol.app");
  const profile = at("home/Library/Application Support/io.github.legrch.farol");
  fs.writeFileSync(at("desk.json"), "{}");
  for (const name of ["home", "t"]) fs.mkdirSync(at(name), { mode: 0o700 });
  fs.mkdirSync(path.join(profile, "farol-state"), {
    recursive: true,
    mode: 0o700,
  });
  fs.chmodSync(profile, 0o700);
  for (const [name, content] of Object.entries(stubs)) {
    fs.mkdirSync(at("bin"), { recursive: true });
    fs.writeFileSync(at("bin", name), content, { mode: 0o755 });
  }
  fs.cpSync(desk.images.old.app, slot, {
    recursive: true,
    verbatimSymlinks: true,
  });
  fs.mkdirSync(at("github"));
  for (const name of fs.readdirSync(desk.github))
    fs.symlinkSync(path.join(desk.github, name), at("github", name));

  const runs: { child: ChildProcess; log: string[] }[] = [];
  const lines = (name: string) =>
    fs.existsSync(at(name))
      ? fs.readFileSync(at(name), "utf8").split("\n").filter(Boolean)
      : [];

  /** Every process that runs something of this machine. */
  const processes = () =>
    fs
      .readdirSync("/proc")
      .filter((name) => /^[0-9]+$/u.test(name))
      .map(Number)
      .flatMap((pid) => {
        try {
          const command = fs
            .readFileSync(`/proc/${pid}/cmdline`, "utf8")
            .split("\0")
            .filter(Boolean);
          return command.some((part) => part.includes(root))
            ? [{ pid, command }]
            : [];
        } catch {
          return [];
        }
      });

  /** Starts what is in the slot now, as a launch of it does. */
  function start(args: readonly string[] = []) {
    const app = path.join(slot, "Contents/Resources/app");
    const child = spawn(
      path.join(slot, "Contents/MacOS/Farol"),
      [path.join(app, "main.cjs"), ...args],
      {
        cwd: root,
        env: {
          HOME: home,
          PATH: "/usr/bin:/bin",
          LANG: "C.UTF-8",
          DESK_RUN: String(runs.length + 1),
        },
        stdio: ["ignore", "pipe", "pipe", "ipc"],
      },
    );
    const log: string[] = [];
    const messages: Message[] = [];
    let ended = false;
    let answers = 0;
    child.stdout!.on("data", (data) => log.push(`out ${data}`));
    child.stderr!.on("data", (data) => log.push(`err ${data}`));
    child.on("message", (message: Message) => {
      messages.push(message);
      if (message.answered) answers++;
      log.push(JSON.stringify(message));
    });
    const exited = new Promise<string>((resolve) =>
      child.once("exit", (code, signal) => {
        ended = true;
        log.push(`exit ${code} ${signal}`);
        resolve(signal ?? String(code));
      }),
    );
    runs.push({ child, log });
    const view = () =>
      [...messages].reverse().find((message) => message.view)?.view;
    return {
      pid: child.pid!,
      exited,
      messages,
      view,
      get ended() {
        return ended;
      },
      async started() {
        await until("the app's startup", () => {
          const bad = messages.find((message) => message.failed);
          if (bad) throw new Error(bad.failed);
          return ended || messages.some((message) => message.started);
        });
      },
      shows: (what: string, holds: (view: View) => boolean) =>
        until(`the window shows ${what}`, () => {
          const now = view();
          return now && holds(now) ? now : ended ? now : undefined;
        }),
      /** What the window sends; resolves when the app has done it or is gone. */
      async command(command: object) {
        const before = answers;
        child.send({ command }, () => undefined);
        await until(`the answer to ${JSON.stringify(command)}`, () => {
          return ended || answers > before;
        });
      },
      /** What the window sends, without waiting for it. */
      send: (command: object) => void child.send({ command }, () => undefined),
      quit: () => void child.send({ quit: true }, () => undefined),
      kill: () => void child.kill("SIGKILL"),
    };
  }

  const files = (directory: string): string[] =>
    fs.existsSync(directory)
      ? fs
          .readdirSync(directory, { withFileTypes: true })
          .flatMap((entry) =>
            entry.isDirectory() && !entry.name.endsWith(".app")
              ? files(path.join(directory, entry.name))
              : [path.join(directory, entry.name)],
          )
      : [];

  return {
    root,
    at,
    slot,
    profile,
    start,
    processes,
    trace: () => lines("trace"),
    opened: () => lines("opened").map((line) => JSON.parse(line) as string[]),
    requests: () => lines("requests"),
    /** The version the app in the slot says it is. */
    running: (): string | undefined => {
      try {
        const file = path.join(
          slot,
          "Contents/Resources/app/build-identity.json",
        );
        return (
          JSON.parse(fs.readFileSync(file, "utf8")) as { version: string }
        ).version;
      } catch {
        return undefined;
      }
    },
    /** Which release is in the slot, or why neither. */
    async installed(): Promise<Release | string> {
      if (!fs.existsSync(slot)) return "no app";
      const digest = await treeDigest(slot);
      if (digest === desk.images.old.digest) return "old";
      if (digest === desk.images.new.digest) return "new";
      return "a mix";
    },
    /** Everything a failure has to be read from. */
    story() {
      const updates = path.join(profile, "installed-updates");
      return [
        ...runs.flatMap(({ log }, index) => [`--- run ${index + 1}`, ...log]),
        "--- trace",
        ...lines("trace"),
        "--- requests",
        ...lines("requests"),
        "--- opened",
        ...lines("opened"),
        "--- processes",
        ...processes().map((one) => `${one.pid} ${one.command.join(" ")}`),
        "--- records",
        ...files(updates)
          .filter((file) => !file.includes("installed-execution"))
          .flatMap((file) => [
            file.slice(updates.length + 1),
            ...(/\.jsonl?$/u.test(file)
              ? [fs.readFileSync(file, "utf8").slice(0, 3000)]
              : []),
          ]),
      ].join("\n");
    },
    remove() {
      for (const { pid } of processes())
        try {
          process.kill(pid, "SIGKILL");
        } catch {
          // gone already
        }
      fs.rmSync(root, { recursive: true, force: true, maxRetries: 5 });
    },
  };
}
export type Machine = ReturnType<typeof createMachine>;
