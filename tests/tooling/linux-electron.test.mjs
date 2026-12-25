import { EventEmitter } from "node:events";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  filterCommands,
  finishLane,
  KERNEL_ICMPV6,
  laneEnvironment,
  LANES,
  privateTemporaryCommands,
  livingProcesses,
  PROBES,
  proveFilter,
  queryName,
  requireIsolation,
  runLanes,
  SETTLE_MS,
  namespaceArguments,
  NETWORK,
  REFUSED,
  refusedPackets,
} from "../../tooling/linux-electron.mjs";
import { notRunLine } from "../support/electron.mjs";
import { readWorkflow, taskCommands } from "../../tooling/delivery-policy.mjs";

// An `iptables -nvxL OUTPUT` listing with the given packet count per rule.
const listing = (counts) =>
  [
    "Chain OUTPUT (policy ACCEPT 12 packets, 720 bytes)",
    "    pkts      bytes target     prot opt in     out     source               destination",
    ...counts.map(
      (count) =>
        `       ${count}      ${count * 60} REJECT     6    --  *      !lo     0.0.0.0/0            0.0.0.0/0`,
    ),
  ].join("\n") + "\n";

const owned = [];
afterEach(() => {
  for (const root of owned.splice(0)) fs.rmSync(root, { recursive: true });
});
function temporary() {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "farol-lanes-test-"));
  owned.push(root);
  return root;
}

// A namespace whose processes end at the given times of a clock that only the
// waiting moves. Each sends its packet as it ends.
function namespace(processes) {
  let time = 0;
  const killed = [];
  const alive = () =>
    processes.filter(
      (entry) => !killed.includes(entry.pid) && entry.until > time,
    );
  return {
    killed,
    ports: {
      living: async () => alive(),
      end: (pid) => killed.push(pid),
      delay: async (ms) => {
        time += ms;
      },
      now: () => time,
      listings: () => {
        const sent = processes.filter(
          (entry) => entry.sends && !alive().includes(entry),
        );
        return [listing([0, 0, sent.length]), listing([0, 0, 0])];
      },
    },
  };
}

describe("the end of a Linux Electron lane", () => {
  it("counts what a helper sends after the lane has exited", async () => {
    const { ports, killed } = namespace([{ pid: 7, until: 200, sends: true }]);
    const after = await finishLane(ports);
    expect(after.seen).toEqual({ names: 0, outward: 1 });
    expect(after.lingered.map(({ pid }) => pid)).toEqual([7]);
    expect(after.left).toEqual([]);
    expect(killed).toEqual([]);
  });

  it("ends a process that stays, then counts, and reports it", async () => {
    const { ports, killed } = namespace([
      { pid: 7, until: 100 },
      { pid: 9, until: SETTLE_MS * 10, sends: true },
    ]);
    const after = await finishLane(ports);
    expect(after.left.map(({ pid }) => pid)).toEqual([9]);
    expect(killed).toEqual([9]);
    expect(after.seen).toEqual({ names: 0, outward: 1 });
  });

  it("finds nothing to report in an empty namespace", async () => {
    const after = await finishLane(namespace([]).ports);
    expect([after.lingered, after.left]).toEqual([[], []]);
    expect(after.seen).toEqual({ names: 0, outward: 0 });
  });

  it("lists what still runs, without itself and the zombies", async () => {
    const proc = temporary();
    const add = (name, stat, cmdline) => {
      fs.mkdirSync(path.join(proc, name));
      fs.writeFileSync(path.join(proc, name, "stat"), stat);
      fs.writeFileSync(path.join(proc, name, "cmdline"), cmdline);
    };
    add("1", "1 (node) R 0 0", "node\0runner\0");
    add("7", "7 (electron) S 1 1", "/e\0--type=zygote\0");
    add("8", "8 (odd ) name) Z 1 1", "");
    add("9", "9 (odd ) name) S 1 1", "");
    fs.mkdirSync(path.join(proc, "10"));
    add("self", "", "");
    expect(await livingProcesses(proc, 1)).toEqual([
      { pid: 7, command: "/e --type=zygote" },
      { pid: 9, command: "9 (odd ) name)" },
    ]);
  });

  it("refuses to kill or filter outside its own namespaces", async () => {
    await expect(requireIsolation(async () => "4242")).rejects.toThrow(
      "LINUX_ELECTRON_NOT_ISOLATED",
    );
    const readlink = vi.fn(async () => "1");
    await requireIsolation(readlink);
    expect(readlink).toHaveBeenCalledWith("/proc/self");
  });
});

describe("Linux Electron lanes", () => {
  it("runs the Mac job's hidden Electron commands, then its own", () => {
    const taskfile = readWorkflow("Taskfile.yml");
    const { scripts } = JSON.parse(fs.readFileSync("package.json", "utf8"));
    const step = readWorkflow(
      ".github/workflows/pr.yml",
    ).jobs.native.steps.find(
      (entry) => entry.name === "Run the hermetic hidden Electron e2e lanes",
    );
    const mac = step.run
      .trim()
      .split("\n")
      .flatMap((line) =>
        line.startsWith("task ")
          ? taskCommands(taskfile, line.slice(5), "darwin")
          : [line],
      )
      .map((command) => command.slice(command.indexOf(" -- ") + 4))
      .map((command) =>
        command.startsWith("npm run ") ? scripts[command.slice(8)] : command,
      );
    const linux = LANES.map(({ args }) => ["node", ...args].join(" "));
    expect(linux.slice(0, mac.length)).toEqual(mac);
    expect(linux.slice(mac.length)).toEqual([
      "node tests/e2e/shell-rail.e2e.mjs",
      "node tests/e2e/chatgpt-public-source.e2e.mjs --run-native",
      "node tests/e2e/chatgpt-clipboard.e2e.mjs --run-native",
      "node tests/e2e/chatgpt-update-idle.e2e.mjs",
      "node tests/e2e/operations-log.e2e.mjs",
      "node tests/e2e/persistence-fault.e2e.mjs",
      "node tests/e2e/lifecycle-soak.e2e.mjs --cycles=50",
      "node tests/e2e/startup-recovery.e2e.mjs --run-native --saved-settings --normal-host-crash",
      "node tests/e2e/go-computer-mcp.e2e.mjs --run-native --tested-app",
    ]);
    // Only the application wants a private /tmp. The core of go-computer-mcp
    // refuses its connector's socket under any but root's sticky one.
    expect(LANES.filter(({ app }) => app).map(({ id }) => id)).toEqual([
      "operations-log",
      "persistence-fault",
      "lifecycle-soak",
      "startup-recovery",
    ]);
    expect(new Set(LANES.map(({ id }) => id)).size).toBe(LANES.length);
    expect(JSON.stringify(LANES)).not.toContain("sandbox");
  });

  // Playwright starts Electron on Linux with --no-sandbox unless it is told
  // otherwise, which no lane may do.
  it("keeps the Chromium sandbox in every lane that Playwright launches", () => {
    for (const file of [
      ...LANES.map(({ args }) => args[0]),
      "tests/e2e/lib/live-task-application.mjs",
    ]) {
      const source = fs.readFileSync(file, "utf8");
      const launches = source.match(/_electron\.launch\(/gu) ?? [];
      const sandboxed = source.match(/chromiumSandbox: true/gu) ?? [];
      expect(sandboxed.length, file).toBeGreaterThanOrEqual(launches.length);
      expect(source, file).not.toContain("--no-sandbox");
    }
  });

  it("routes the outside to a sink, so that leaving reaches the filter", () => {
    expect(NETWORK).toContain("ip link set lo up");
    expect(NETWORK).toContain("ip route add default dev sink0");
    expect(NETWORK).toContain("ip -6 route add default dev sink0");
  });

  it("refuses names and every protocol beyond loopback, in both families", () => {
    const commands = filterCommands();
    for (const table of ["iptables", "ip6tables"])
      expect(
        commands.filter(
          (line) => line.startsWith(`${table} `) && line.endsWith("-j REJECT"),
        ),
      ).toEqual(
        ["-p udp --dport 53", "-p tcp --dport 53", "! -o lo"].map(
          (match) => `${table} -A OUTPUT ${match} -j REJECT`,
        ),
      );
    expect(REFUSED).toHaveLength(3);
  });

  it("lets only the kernel's own ICMPv6 pass, ahead of the refusals", () => {
    const commands = filterCommands();
    const accepted = commands.filter((line) => line.endsWith("-j ACCEPT"));
    // Router and neighbour discovery and listener reports; no echo, no error.
    expect([...KERNEL_ICMPV6].sort()).toEqual([131, 132, 133, 135, 136, 143]);
    expect(accepted).toEqual(
      KERNEL_ICMPV6.map(
        (type) =>
          `ip6tables -A OUTPUT -p ipv6-icmp --icmpv6-type ${type} -j ACCEPT`,
      ),
    );
    expect(commands.slice(0, accepted.length)).toEqual(accepted);
  });

  it.each([
    ["a name lookup", [1, 0, 0], { names: 1, outward: 0 }],
    ["a name lookup over TCP", [0, 2, 0], { names: 2, outward: 0 }],
    ["a packet beyond loopback", [0, 0, 3], { names: 0, outward: 3 }],
    ["nothing", [0, 0, 0], { names: 0, outward: 0 }],
  ])("counts %s in either family", (_name, counts, expected) => {
    const quiet = listing([0, 0, 0]);
    expect(refusedPackets([listing(counts), quiet])).toEqual(expected);
    expect(refusedPackets([quiet, listing(counts)])).toEqual(expected);
  });

  it("does not count what the listing says it accepted", () => {
    const passed =
      listing([0, 0, 0]) +
      "       7      392 ACCEPT     58   --  *      *       ::/0            ::/0\n";
    expect(refusedPackets([passed])).toEqual({ names: 0, outward: 0 });
  });

  it.each([
    ["an empty listing", ""],
    ["a missing rule", listing([0, 0])],
    ["an added rule", listing([0, 0, 0, 0])],
  ])("refuses to read %s as a quiet lane", (_name, text) => {
    expect(() => refusedPackets([text])).toThrow(
      "LINUX_ELECTRON_FILTER_UNREADABLE",
    );
  });

  it("gives a lane its own directories and nothing of the runner", () => {
    expect(
      laneEnvironment(
        {
          DISPLAY: ":99",
          XAUTHORITY: "/run/auth",
          GITHUB_TOKEN: "secret",
          HOME: "/home/runner",
        },
        "/scratch/0",
      ),
    ).toEqual({
      HOME: "/scratch/0/home",
      TMPDIR: "/scratch/0/tmp",
      PATH: "/usr/bin:/bin:/usr/sbin:/sbin",
      LANG: "C.UTF-8",
      DISPLAY: ":99",
      XAUTHORITY: "/run/auth",
    });
  });

  it("gives an application lane a /tmp of its own that keeps the display", () => {
    const commands = privateTemporaryCommands(
      "1001",
      "118",
      "/tmp/xvfb-run.abc/Xauthority",
    );
    expect(commands[1]).toBe(
      "mount -t tmpfs -o mode=0700,uid=1001,gid=118 tmpfs /tmp",
    );
    expect(commands).toContain("mount --bind /mnt/.X11-unix /tmp/.X11-unix");
    expect(commands).toContain(
      "mount --bind /mnt/xvfb-run.abc /tmp/xvfb-run.abc",
    );
    expect(
      privateTemporaryCommands("1001", "118", "/run/user/auth").join("\n"),
    ).not.toContain("xvfb");
  });

  it("enters new network and process namespaces that end with the lane", () => {
    const args = namespaceArguments("/node", "lane", "/scratch/0", {
      DISPLAY: ":99",
      XAUTHORITY: "/run/auth",
    });
    const unshare = args.indexOf("unshare");
    expect(args.slice(unshare, args.indexOf("--", unshare))).toEqual([
      "unshare",
      "--net",
      "--pid",
      "--fork",
      "--mount-proc",
      "--kill-child",
    ]);
    expect(args).toContain("DISPLAY=:99");
    expect(args).toContain("XAUTHORITY=/run/auth");
    expect(args.slice(-3)).toEqual(["--inside", "lane", "/scratch/0"]);
  });
});

// The runner over a stand-in for sudo: each launched lane ends with `code` as
// soon as `during` has played the part of the lane and of the signals.
function runner({ during = () => {}, code = 0 } = {}) {
  const signals = new EventEmitter();
  const root = temporary();
  const lanes = [];
  const printed = [];
  const launch = vi.fn((_command, args) => {
    const child = new EventEmitter();
    child.stdin = Object.assign(new EventEmitter(), { end: vi.fn() });
    lanes.push(child);
    during({ signals, root, child, id: args.at(-2) });
    queueMicrotask(() => child.emit("close", code));
    return child;
  });
  return {
    signals,
    root,
    lanes,
    printed,
    launch,
    run: () =>
      runLanes({
        signals,
        launch,
        root,
        environment: { DISPLAY: ":99" },
        print: (text) => printed.push(text),
      }),
  };
}

describe("cancelling the Linux Electron lanes", () => {
  it("starts every lane when nobody cancels", async () => {
    const stand = runner();
    expect(await stand.run()).toEqual({ failed: 0, cancelled: false });
    expect(stand.launch).toHaveBeenCalledTimes(LANES.length);
    for (const child of stand.lanes)
      expect(child.stdin.end).not.toHaveBeenCalled();
  });

  it.each(["SIGINT", "SIGTERM"])(
    "starts no lane after a %s during its preparation",
    async (signal) => {
      const stand = runner();
      const running = stand.run();
      // The runner is still making directories.
      stand.signals.emit(signal);
      expect(await running).toEqual({ failed: 0, cancelled: true });
      expect(stand.launch).not.toHaveBeenCalled();
      expect(
        fs.readdirSync(
          path.join(stand.root, "_output/evidence/linux-electron"),
        ),
      ).toEqual([]);
    },
  );

  it("tells a child that was not yet assigned when the signal came", async () => {
    // The stand-in signals from inside the launch, before it has returned.
    const stand = runner({
      during: ({ signals }) => signals.emit("SIGTERM"),
    });
    expect((await stand.run()).cancelled).toBe(true);
    expect(stand.launch).toHaveBeenCalledTimes(1);
    expect(stand.lanes[0].stdin.end).toHaveBeenCalled();
  });

  it("tells the running lane and starts no other", async () => {
    const stand = runner();
    // This lane stays open until it is told.
    stand.launch.mockImplementationOnce(() => {
      const child = new EventEmitter();
      child.stdin = Object.assign(new EventEmitter(), {
        end: vi.fn(() => child.emit("close", 1)),
      });
      stand.lanes.push(child);
      setImmediate(() => stand.signals.emit("SIGINT"));
      return child;
    });
    expect(await stand.run()).toEqual({ failed: 1, cancelled: true });
    expect(stand.launch).toHaveBeenCalledTimes(1);
    expect(stand.lanes[0].stdin.end).toHaveBeenCalledTimes(1);
  });
});

describe("what a passing Linux lane still shows", () => {
  it("names on a kept line what did not run", async () => {
    const stand = runner();
    stand.launch.mockImplementationOnce((_command, _args, { stdio }) => {
      const child = new EventEmitter();
      child.stdin = Object.assign(new EventEmitter(), { end: vi.fn() });
      fs.writeSync(
        stdio[1],
        `passed: receipt\n${notRunLine([{ name: "row", reason: "WHY" }])}`,
      );
      queueMicrotask(() => child.emit("close", 0));
      return child;
    });
    await stand.run();
    const printed = stand.printed.join("");
    expect(printed).toContain(
      'LINUX_ELECTRON_NOT_RUN [{"name":"row","reason":"WHY"}]\n',
    );
    expect(printed).not.toContain("passed: receipt");
  });

  it("writes no line when everything ran", () => {
    expect(notRunLine([])).toBe("");
  });
});

describe("what a Linux lane leaves in the checkout", () => {
  const fixtures = (root) => path.join(root, "_output/tmp");

  it("removes what a lane added, after it ended, and nothing older", async () => {
    let present;
    const stand = runner({
      code: 1,
      during: ({ root, child, id }) => {
        const added = path.join(fixtures(root), `${id}-fixture`);
        fs.mkdirSync(added, { recursive: true });
        // Runs ahead of the runner's own listener.
        child.prependOnceListener("close", () => {
          present = fs.existsSync(added);
        });
      },
    });
    fs.mkdirSync(path.join(fixtures(stand.root), "older"), { recursive: true });
    await stand.run();
    expect(present).toBe(true);
    expect(fs.readdirSync(fixtures(stand.root))).toEqual(["older"]);
  });

  it("needs no scratch directory in the checkout", async () => {
    const stand = runner();
    expect(await stand.run()).toEqual({ failed: 0, cancelled: false });
    expect(fs.existsSync(fixtures(stand.root))).toBe(false);
  });
});

describe("the proof of the Linux lane filter", () => {
  // A filter that counts a probe under the kind it is told to, if any.
  function filter(counted) {
    let counts = [0, 0, 0];
    const sent = [];
    return {
      sent,
      zero: () => {
        counts = [0, 0, 0];
      },
      listings: () => [listing(counts), listing([0, 0, 0])],
      probes: PROBES.map(({ name, kind }) => ({
        name,
        kind,
        send: async () => {
          sent.push(name);
          if (counted.includes(name)) counts[kind === "names" ? 0 : 2] += 1;
        },
      })),
    };
  }

  it("asks a server it names, so that the query is a packet to port 53", async () => {
    const calls = [];
    class Resolver {
      constructor(options) {
        calls.push(options);
      }
      setServers(servers) {
        calls.push(servers);
      }
      async resolve4(name) {
        calls.push(name);
        throw Error("ECONNREFUSED");
      }
    }
    await queryName(Resolver);
    expect(calls).toEqual([
      { timeout: 1_000, tries: 1 },
      ["127.0.0.1"],
      "trap.invalid",
    ]);
  });

  it("sends one packet that is neither TCP nor UDP, a connection and a query", () => {
    expect(PROBES.map(({ name, kind }) => [name, kind])).toEqual([
      ["packet", "outward"],
      ["connection", "outward"],
      ["name", "names"],
    ]);
  });

  it("passes when every probe is counted", async () => {
    const stand = filter(["packet", "connection", "name"]);
    await proveFilter(stand);
    expect(stand.sent).toEqual(["packet", "connection", "name"]);
    expect(refusedPackets(stand.listings())).toEqual({ names: 0, outward: 0 });
  });

  it.each(["packet", "connection", "name"])(
    "fails when the %s probe is not counted",
    async (missed) => {
      const stand = filter(
        ["packet", "connection", "name"].filter((name) => name !== missed),
      );
      await expect(proveFilter(stand)).rejects.toThrow(
        `LINUX_ELECTRON_FILTER_NOT_PROVEN:${missed}`,
      );
    },
  );
});

// The runner builds the test application before the lanes, on Linux only, so a
// source that moved would otherwise show first as a red hosted run.
describe("the Linux test application's sources", () => {
  const read = (file) => fs.readFileSync(path.resolve(file), "utf8");
  const text = read("tests/support/linux-app/build.mjs");
  const named = [
    ...text.matchAll(/"((?:apps|src|resources|tests)\/[^"$]+\.\w+)"/gu),
  ].map(([, file]) => file);

  it("exist where the build names them", () => {
    expect(named).toContain("src/apps/desktop/preload.ts");
    expect(named.filter((file) => !fs.existsSync(path.resolve(file)))).toEqual(
      [],
    );
    expect(text).toContain('"./apps/engine/cmd/farol"');
    expect(fs.existsSync(path.resolve("apps/engine/cmd/farol"))).toBe(true);
  });

  it("are the ones that the production build compiles", () => {
    const production = read("tooling/build.mjs");
    expect(
      named.filter(
        (file) => !file.startsWith("tests/") && !production.includes(file),
      ),
    ).toEqual([]);
  });

  it("include what the witness joins from the tooling", () => {
    expect(text).toMatch(/of WITNESS_HARNESS_ENTRIES\)\s+await bundle\(/u);
  });

  it("stamp the build id where the production build does", () => {
    const symbol = "apps/engine/boot.BuildID";
    expect(text).toContain(symbol);
    expect(read("tooling/go-backend-build.mjs")).toContain(symbol);
  });
});
