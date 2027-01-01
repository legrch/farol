import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { describe, expect, it, vi } from "vitest";
import {
  announceQuit,
  DRAINED_QUIT_FRAME,
  RESTART_QUIT_FRAME,
  LAUNCHER_LIFELINE,
  LAUNCHER_PIPE,
  launcherListens,
  UNCONFIRMED_QUIT_FRAME,
  watchLauncher,
} from "./lifetime";

describe("Quit announcement", () => {
  const go = readFileSync(
    new URL(
      "../../../engine/modules/release/infra/clients/desktop/lifetime_darwin.go",
      import.meta.url,
    ),
    "utf8",
  );

  it("sends exactly the bytes the Go launcher recognizes", () => {
    const literal = /var quitFrame = \[\]byte\(`([^`]+)`\)/u.exec(go)?.[1];
    expect(literal).toBeDefined();
    expect(DRAINED_QUIT_FRAME).toBe(`${literal}\n`);
  });

  it("sends exactly the second frame the Go launcher recognizes", () => {
    const literal = /var unconfirmedQuitFrame = \[\]byte\(`([^`]+)`\)/u.exec(
      go,
    )?.[1];
    expect(literal).toBe('{"schema":"farol.desktop-quit/1","drained":false}');
    expect(UNCONFIRMED_QUIT_FRAME).toBe(`${literal}\n`);
  });

  it("matches the exact restart frame", () => {
    expect(RESTART_QUIT_FRAME).toBe(
      '{"schema":"farol.desktop-quit/1","drained":true,"restart":true}\n',
    );
  });

  it.runIf(process.platform === "darwin").each([
    [true, RESTART_QUIT_FRAME],
    [false, UNCONFIRMED_QUIT_FRAME],
  ])("writes the restart wish only on drained=%s", (drained, expected) => {
    const module = fileURLToPath(new URL("./lifetime.ts", import.meta.url));
    const output = execFileSync(
      "/bin/sh",
      [
        "-c",
        'exec 9>&1; { "$1" -e "$2" 7>&1 >/dev/null 9>&-; } | /bin/cat >&9',
        "sh",
        process.execPath,
        `import(${JSON.stringify(module)}).then((m) =>
          process.exit(m.announceQuit(${drained}, undefined, true) ? 0 : 1)
        )`,
      ],
      {
        encoding: "utf8",
        env: { ...process.env, FAROL_DESKTOP_LIFETIME: "1" },
      },
    );
    expect(output).toBe(expected);
  });

  it("keeps the announcement and lifetime pipes in their Go slots", () => {
    const files = /ExtraFiles = \[\]\*os\.File\{([^}]*)\}/u
      .exec(go)![1]!
      .split(",")
      .map((file) => file.trim());
    expect(files.filter((file) => file !== "nil")).toEqual([
      "childMetadata",
      "childLifeline",
    ]);
    expect(files.indexOf("childMetadata") + 3).toBe(LAUNCHER_PIPE);
    expect(files.indexOf("childLifeline") + 3).toBe(LAUNCHER_LIFELINE);
  });

  it.runIf(process.platform === "darwin").each([
    [true, DRAINED_QUIT_FRAME],
    [false, UNCONFIRMED_QUIT_FRAME],
  ])("announces drained=%s with an older launcher", (drained, frame) => {
    const module = fileURLToPath(new URL("./lifetime.ts", import.meta.url));
    // The older launcher gives the child a pipe at 7 and nothing at 8.
    const told = execFileSync(
      "/bin/sh",
      [
        "-c",
        'exec 9>&1; { "$1" -e "$2" 7>&1 >/dev/null 8>&- 9>&-; } | /bin/cat >&9',
        "sh",
        process.execPath,
        `import(${JSON.stringify(module)}).then((m) => {
          m.watchLauncher(() => process.exit(2));
          process.exit(m.announceQuit(${drained}) ? 0 : 1);
        })`,
      ],
      {
        encoding: "utf8",
        env: { ...process.env, FAROL_DESKTOP_LIFETIME: "1" },
      },
    );
    expect(told).toBe(frame);
  });

  it("sends nothing outside the launcher lifetime", () => {
    const previous = process.env.FAROL_DESKTOP_LIFETIME;
    delete process.env.FAROL_DESKTOP_LIFETIME;
    try {
      const write = vi.fn();
      const gone = vi.fn();
      expect(watchLauncher(gone)).toBeNull();
      expect(gone).not.toHaveBeenCalled();
      expect(announceQuit(true, write)).toBe(false);
      expect(announceQuit(false, write)).toBe(false);
      expect(write).not.toHaveBeenCalled();
      expect(launcherListens()).toBe(false);
    } finally {
      if (previous !== undefined) process.env.FAROL_DESKTOP_LIFETIME = previous;
    }
  });
});

describe.runIf(process.platform === "darwin")("launcher lifeline", () => {
  const module = fileURLToPath(new URL("./lifetime.ts", import.meta.url));
  const run = (script: string, program: string, enabled = true) =>
    execFileSync(
      "/bin/sh",
      [
        "-c",
        script,
        "sh",
        process.execPath,
        `import(${JSON.stringify(module)}).then(async (m) => { ${program} })`,
      ],
      {
        encoding: "utf8",
        timeout: 5000,
        env: {
          ...process.env,
          FAROL_DESKTOP_LIFETIME: "1",
          FAROL_DESKTOP_LIFELINE: enabled ? "1" : "",
        },
      },
    );

  it("passes bytes on and reports EOF once", () => {
    const output = run(
      'printf bytes | "$1" -e "$2" 8<&0 </dev/null',
      `const keepAlive = setInterval(() => {}, 1000);
       m.watchLauncher(() => { console.log("gone"); clearInterval(keepAlive); }, data => process.stdout.write(data));
       if ("FAROL_DESKTOP_LIFELINE" in process.env) throw new Error("word leaked");`,
    );
    expect(output).toBe("bytesgone\n");
  });

  it("reports a read failure once and releases the pipe", () => {
    const output = run(
      'printf bytes | "$1" -e "$2" 8<&0 </dev/null',
      `const { Socket } = await import("node:net");
       const resume = Socket.prototype.resume;
       Socket.prototype.resume = function () {
         Socket.prototype.resume = resume;
         this.emit("error", new Error("read failed"));
         this.emit("end");
         return this;
       };
       m.watchLauncher(() => console.log("gone"));`,
    );
    expect(output).toBe("gone\n");
  });

  it("lets the desktop exit with bytes arriving and the writer open", () => {
    // yes exits on the broken pipe once the desktop finishes.
    const output = run(
      '/usr/bin/yes bytes | "$1" -e "$2" 8<&0 </dev/null',
      'm.watchLauncher(() => console.log("gone")); setTimeout(() => {}, 50);',
    );
    expect(output).toBe("");
  });

  it("leaves a foreign pipe unread when only the Quit pipe was advertised", () => {
    const output = run(
      'printf bytes | "$1" -e "$2" 8<&0 </dev/null',
      `delete process.env.FAROL_DESKTOP_LIFELINE;
       if (m.watchLauncher(() => console.log("gone"))) throw new Error("foreign pipe watched");
       const { readFileSync } = await import("node:fs");
       console.log(readFileSync(8, "utf8"));`,
    );
    expect(output).toBe("bytes\n");
  });

  it("ignores a non-pipe and a pipe without the environment word", () => {
    const program = 'm.watchLauncher(() => console.log("gone"));';
    expect(run('"$1" -e "$2" 8</dev/null', program)).toBe("");
    expect(run('printf x | "$1" -e "$2" 8<&0 </dev/null', program, false)).toBe(
      "",
    );
  });
});
