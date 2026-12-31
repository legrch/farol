import { execFileSync } from "node:child_process";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { describe, expect, it, vi } from "vitest";
import {
  announceDrainedQuit,
  DRAINED_QUIT_FRAME,
  LAUNCHER_PIPE,
  launcherListens,
} from "./lifetime";

describe("drained Quit announcement", () => {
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

  it("writes to the pipe the Go launcher opens, and needs no other", () => {
    // The files after the three standard ones: only the last of them is open.
    const files = /ExtraFiles = \[\]\*os\.File\{([^}]*)\}/u
      .exec(go)![1]!
      .split(",")
      .map((file) => file.trim());
    expect(files.filter((file) => file !== "nil")).toHaveLength(1);
    expect(files.findIndex((file) => file !== "nil") + 3).toBe(LAUNCHER_PIPE);
  });

  it.runIf(process.platform === "darwin")(
    "announces over that single pipe",
    () => {
      const module = fileURLToPath(new URL("./lifetime.ts", import.meta.url));
      // The shell gives the child a pipe at 7 and nothing at 8, as the launcher.
      const told = execFileSync(
        "/bin/sh",
        [
          "-c",
          'exec 9>&1; { "$1" -e "$2" 7>&1 >/dev/null 8>&- 9>&-; } | /bin/cat >&9',
          "sh",
          process.execPath,
          `import(${JSON.stringify(module)}).then((m) => process.exit(m.announceDrainedQuit() ? 0 : 1))`,
        ],
        {
          encoding: "utf8",
          env: { ...process.env, FAROL_DESKTOP_LIFETIME: "1" },
        },
      );
      expect(told).toBe(DRAINED_QUIT_FRAME);
    },
  );

  it("sends nothing outside the launcher lifetime", () => {
    const previous = process.env.FAROL_DESKTOP_LIFETIME;
    delete process.env.FAROL_DESKTOP_LIFETIME;
    try {
      const write = vi.fn();
      expect(announceDrainedQuit(write)).toBe(false);
      expect(write).not.toHaveBeenCalled();
      expect(launcherListens()).toBe(false);
    } finally {
      if (previous !== undefined) process.env.FAROL_DESKTOP_LIFETIME = previous;
    }
  });
});
