import fs from "node:fs";
import { describe, expect, it } from "vitest";
import {
  filterCommands,
  laneEnvironment,
  LANES,
  namespaceArguments,
  NETWORK,
  REFUSED,
  refusedPackets,
} from "../../tooling/linux-electron.mjs";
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

describe("Linux Electron lanes", () => {
  it("runs exactly the hidden Electron commands of the Mac job", () => {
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
    expect(LANES.map(({ args }) => ["node", ...args].join(" "))).toEqual(mac);
    expect(new Set(LANES.map(({ id }) => id)).size).toBe(LANES.length);
    expect(JSON.stringify(LANES)).not.toContain("sandbox");
  });

  it("routes the outside to a sink, so that leaving reaches the filter", () => {
    expect(NETWORK).toContain("ip link set lo up");
    expect(NETWORK).toContain("ip route add default dev sink0");
    expect(NETWORK).toContain("ip -6 route add default dev sink0");
  });

  it("refuses names and everything beyond loopback over both families", () => {
    const commands = filterCommands();
    for (const table of ["iptables", "ip6tables"])
      for (const match of [
        "-p udp --dport 53",
        "-p tcp --dport 53",
        "! -o lo -p tcp",
        "! -o lo -p udp",
      ])
        expect(commands).toContain(`${table} -A OUTPUT ${match} -j REJECT`);
    expect(commands).toHaveLength(2 * REFUSED.length);
  });

  it.each([
    ["a name lookup", [1, 0, 0, 0], { names: 1, outward: 0 }],
    ["a name lookup over TCP", [0, 2, 0, 0], { names: 2, outward: 0 }],
    ["a connection", [0, 0, 3, 0], { names: 0, outward: 3 }],
    ["a datagram", [0, 0, 0, 4], { names: 0, outward: 4 }],
    ["nothing", [0, 0, 0, 0], { names: 0, outward: 0 }],
  ])("counts %s in either family", (_name, counts, expected) => {
    const quiet = listing([0, 0, 0, 0]);
    expect(refusedPackets([listing(counts), quiet])).toEqual(expected);
    expect(refusedPackets([quiet, listing(counts)])).toEqual(expected);
  });

  it.each([
    ["an empty listing", ""],
    ["a missing rule", listing([0, 0, 0])],
    ["an added rule", listing([0, 0, 0, 0, 0])],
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
