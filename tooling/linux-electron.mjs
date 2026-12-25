// The hidden Electron lanes of the Mac job, and the other journeys that need no
// macOS, on a Linux virtual display:
//
//   xvfb-run -a node tooling/linux-electron.mjs
//
// Each lane runs in its own network and process namespaces. Every TCP or UDP
// packet towards a name server, and every packet of any protocol beyond
// loopback, is refused and counted, and one counted packet fails the lane. Only
// the ICMPv6 by which the kernel finds neighbours, routers and multicast
// listeners passes. Leaving the namespaces ends every process the lane started,
// and only those. Creating them needs the passwordless sudo of a disposable
// runner.
import { execFileSync, spawn } from "node:child_process";
import dns from "node:dns/promises";
import fs from "node:fs/promises";
import net from "node:net";
import os from "node:os";
import path from "node:path";
import { setTimeout as delay } from "node:timers/promises";
import { fileURLToPath } from "node:url";

const script = fileURLToPath(import.meta.url);
const repository = path.resolve(path.dirname(script), "..");
const LOGS = "_output/evidence/linux-electron";
// Where a fixture keeps its scratch inside the checkout.
const FIXTURES = "_output/tmp";
// Builds the test application the `app` lanes drive. It needs the runner's Go
// and module cache, so it runs before any lane is isolated.
const APP_BUILD = "tests/support/linux-app/build.mjs";

export const LANES = Object.freeze([
  {
    id: "chatgpt-startup-readiness",
    args: ["tests/e2e/chatgpt-startup-readiness.e2e.mjs"],
  },
  {
    id: "chatgpt-startup-readiness-cleanup",
    args: [
      "tests/e2e/chatgpt-startup-readiness.e2e.mjs",
      "--cleanup-failure-fixture",
    ],
  },
  {
    id: "deep-test-ipc-order",
    args: ["tests/e2e/deep-test-ipc-order.e2e.mjs"],
  },
  // No Mac job runs the lanes below.
  { id: "shell-rail", args: ["tests/e2e/shell-rail.e2e.mjs"] },
  {
    id: "chatgpt-public-source",
    args: ["tests/e2e/chatgpt-public-source.e2e.mjs", "--run-native"],
  },
  {
    id: "chatgpt-clipboard",
    args: ["tests/e2e/chatgpt-clipboard.e2e.mjs", "--run-native"],
  },
  {
    id: "chatgpt-update-idle",
    args: ["tests/e2e/chatgpt-update-idle.e2e.mjs"],
  },
  // The lanes below drive the built application and its Go core.
  {
    id: "operations-log",
    args: ["tests/e2e/operations-log.e2e.mjs"],
    app: true,
  },
  {
    id: "persistence-fault",
    args: ["tests/e2e/persistence-fault.e2e.mjs"],
    app: true,
  },
  {
    id: "lifecycle-soak",
    args: ["tests/e2e/lifecycle-soak.e2e.mjs", "--cycles=50"],
    app: true,
  },
  {
    id: "startup-recovery",
    args: [
      "tests/e2e/startup-recovery.e2e.mjs",
      "--run-native",
      "--saved-settings",
      "--normal-host-crash",
    ],
    app: true,
  },
  {
    id: "go-computer-mcp",
    args: ["tests/e2e/go-computer-mcp.e2e.mjs", "--run-native", "--tested-app"],
    // Without Electron. Its core puts the connector's socket below /tmp and
    // refuses one that is not root's sticky directory, so it keeps the runner's.
  },
]);

// The dummy interface holds the default routes, so that a packet for the
// outside reaches the filter instead of failing earlier as unroutable.
export const NETWORK = Object.freeze([
  "ip link set lo up",
  "ip link add sink0 type dummy",
  "ip addr add 10.255.255.1/24 dev sink0",
  "ip -6 addr add fd00:ffff::1/64 dev sink0 nodad",
  "ip link set sink0 up",
  "ip route add default dev sink0",
  "ip -6 route add default dev sink0",
]);

// Name lookups go to a resolver on loopback, so they are refused by port.
export const REFUSED = Object.freeze([
  { kind: "names", match: "-p udp --dport 53" },
  { kind: "names", match: "-p tcp --dport 53" },
  { kind: "outward", match: "! -o lo" },
]);
const TABLES = ["iptables", "ip6tables"];
// What the kernel sends by itself once an IPv6 interface is up: router and
// neighbour solicitation, neighbour advertisement, and the multicast listener
// report, done and version 2 report.
export const KERNEL_ICMPV6 = Object.freeze([133, 135, 136, 131, 132, 143]);

export function filterCommands() {
  const accepted = KERNEL_ICMPV6.map(
    (type) =>
      `ip6tables -A OUTPUT -p ipv6-icmp --icmpv6-type ${type} -j ACCEPT`,
  );
  // The acceptances come first: a rule decides for the packet it matches.
  return [
    ...accepted,
    ...TABLES.flatMap((table) =>
      REFUSED.map(({ match }) => `${table} -A OUTPUT ${match} -j REJECT`),
    ),
  ];
}

// Packet counts from `-nvxL OUTPUT` listings, whose rules keep REFUSED's order.
export function refusedPackets(listings) {
  const total = { names: 0, outward: 0 };
  for (const listing of listings) {
    const counts = [...listing.matchAll(/^\s*(\d+)\s+\d+\s+REJECT\b/gmu)];
    if (counts.length !== REFUSED.length)
      throw Error("LINUX_ELECTRON_FILTER_UNREADABLE:\n" + listing);
    counts.forEach(([, packets], index) => {
      total[REFUSED[index].kind] += Number(packets);
    });
  }
  return total;
}

// Nothing of the runner's environment reaches a lane, its logs included.
export function laneEnvironment(input, directory) {
  return {
    HOME: path.join(directory, "home"),
    TMPDIR: path.join(directory, "tmp"),
    PATH: "/usr/bin:/bin:/usr/sbin:/sbin",
    LANG: "C.UTF-8",
    DISPLAY: input.DISPLAY,
    XAUTHORITY: input.XAUTHORITY ?? "",
  };
}

export function namespaceArguments(node, lane, directory, environment) {
  return [
    "--non-interactive",
    "--",
    "unshare",
    "--net",
    "--pid",
    "--fork",
    "--mount-proc",
    "--kill-child",
    "--",
    // sudo drops the display of the caller.
    "/usr/bin/env",
    `DISPLAY=${environment.DISPLAY}`,
    `XAUTHORITY=${environment.XAUTHORITY ?? ""}`,
    node,
    script,
    "--inside",
    lane,
    directory,
  ];
}

// The application admits an E2E profile directly under /tmp and nowhere else on
// Linux, and it refuses a profile below a directory that others may write. A
// lane that starts it therefore gets a /tmp of its own inside its mount
// namespace: the caller's alone, holding only the way to the virtual display.
export function privateTemporaryCommands(uid, gid, authority) {
  const carried = [".X11-unix"];
  const directory = authority ? path.posix.dirname(authority) : "";
  if (directory.startsWith("/tmp/"))
    carried.push(directory.slice("/tmp/".length));
  return [
    "mount --bind /tmp /mnt",
    `mount -t tmpfs -o mode=0700,uid=${uid},gid=${gid} tmpfs /tmp`,
    ...carried.flatMap((name) => [
      `mkdir -p /tmp/${name}`,
      `mount --bind /mnt/${name} /tmp/${name}`,
    ]),
    "umount --lazy /mnt",
    `install -d -m 0700 -o ${uid} -g ${gid} /tmp/home`,
  ];
}

const run = (line) => {
  const [command, ...args] = line.split(" ");
  return execFileSync(command, args, { encoding: "utf8" });
};
const listings = () => TABLES.map((table) => run(`${table} -nvxL OUTPUT`));
const closed = (child) =>
  new Promise((resolve, reject) => {
    child.once("error", reject);
    child.once("close", (code) => resolve(code));
  });

// Killing what is left and filtering the network are safe only inside the lane's
// own namespaces, where this process is number 1 of its own /proc.
export async function requireIsolation(readlink = fs.readlink) {
  if ((await readlink("/proc/self")) !== "1")
    throw Error("LINUX_ELECTRON_NOT_ISOLATED");
}

// Every process of the namespace that still runs, apart from this one. A zombie
// has ended and only waits to be reaped.
export async function livingProcesses(proc = "/proc", self = process.pid) {
  const living = [];
  for (const name of await fs.readdir(proc)) {
    if (!/^\d+$/u.test(name) || Number(name) === self) continue;
    const read = (file) => fs.readFile(path.join(proc, name, file), "utf8");
    try {
      const stat = await read("stat");
      // The command name before the state may itself contain parentheses.
      const end = stat.lastIndexOf(")");
      if (["Z", "X"].includes(stat[end + 2])) continue;
      const command = (await read("cmdline")).replaceAll("\0", " ").trim();
      living.push({
        pid: Number(name),
        command: (command || stat.slice(0, end + 1)).slice(0, 300),
      });
    } catch (error) {
      // It ended while being read.
      if (!["ENOENT", "ESRCH"].includes(error.code)) throw error;
    }
  }
  return living;
}

// Chromium's helpers end a moment after the process the lane waited for, so
// they get this long. One that stays is left behind: it is ended and fails the
// lane. The counters are read only when nothing that could still send runs.
export const SETTLE_MS = 5_000;
export async function finishLane(ports) {
  const settle = async (living) => {
    const deadline = ports.now() + SETTLE_MS;
    while (living.length && ports.now() < deadline) {
      await ports.delay(50);
      living = await ports.living();
    }
    return living;
  };
  const lingered = await ports.living();
  const left = await settle(lingered);
  if (left.length) {
    for (const { pid } of left) ports.end(pid);
    await settle(left);
  }
  const listings = ports.listings();
  return { lingered, left, listings, seen: refusedPackets(listings) };
}

function endProcess(pid) {
  try {
    process.kill(pid, "SIGKILL");
  } catch (error) {
    if (error.code !== "ESRCH") throw error;
  }
}

const connect = () =>
  new Promise((resolve) => {
    const socket = net.connect({ host: "192.0.2.1", port: 443 });
    const done = () => {
      socket.destroy();
      resolve();
    };
    socket.once("connect", done).once("error", done).setTimeout(2_000, done);
  });

// Neither TCP nor UDP. `ping` of the base system sends it; it fails when it is
// refused, and a missing one leaves the probe uncounted.
const echo = () => {
  try {
    execFileSync("ping", ["-c", "1", "-W", "1", "192.0.2.1"], {
      stdio: "ignore",
      timeout: 5_000,
    });
  } catch {
    // The count decides.
  }
};

// The host's resolver setup may answer without a packet, so the query names its
// server: a loopback one, which only the refusal by port can catch.
export async function queryName(Resolver = dns.Resolver) {
  const resolver = new Resolver({ timeout: 1_000, tries: 1 });
  resolver.setServers(["127.0.0.1"]);
  await resolver.resolve4("trap.invalid").catch(() => {});
}

export const PROBES = [
  { name: "packet", kind: "outward", send: echo },
  { name: "connection", kind: "outward", send: connect },
  { name: "name", kind: "names", send: () => queryName() },
];

// Each probe must be refused and counted on its own before a zero count after
// the lane can mean that the lane stayed home.
export async function proveFilter({ probes = PROBES, zero, listings }) {
  for (const { name, kind, send } of probes) {
    zero();
    await send();
    if (!refusedPackets(listings())[kind])
      throw Error(`LINUX_ELECTRON_FILTER_NOT_PROVEN:${name}`);
  }
  zero();
}
const zero = () => {
  for (const table of TABLES) run(`${table} -Z OUTPUT`);
};

// Root inside the namespaces: build the network, then run the lane as the
// caller. The caller closes stdin to cancel, also by dying.
async function inside(id, directory) {
  await requireIsolation();
  const lane = LANES.find((entry) => entry.id === id);
  const { SUDO_UID: uid, SUDO_GID: gid } = process.env;
  if (!lane || !Number(uid) || !Number(gid))
    throw Error("LINUX_ELECTRON_LANE_INVALID");
  for (const line of [...NETWORK, ...filterCommands()]) run(line);
  await proveFilter({ zero, listings });
  let environment = laneEnvironment(process.env, directory);
  if (lane.app) {
    for (const line of privateTemporaryCommands(
      uid,
      gid,
      process.env.XAUTHORITY,
    ))
      run(line);
    environment = {
      ...laneEnvironment(process.env, "/tmp"),
      TMPDIR: "/tmp",
    };
  }
  const child = spawn(
    "setpriv",
    [
      `--reuid=${uid}`,
      `--regid=${gid}`,
      "--init-groups",
      "--",
      process.execPath,
      ...lane.args,
    ],
    {
      cwd: repository,
      env: environment,
      stdio: ["ignore", "inherit", "inherit"],
    },
  );
  let cancelled = false;
  const stop = () => {
    if (cancelled) return;
    cancelled = true;
    child.kill("SIGTERM");
    // The lane stops its own Electron and cleans up; a stuck one is ended here.
    setTimeout(() => child.kill("SIGKILL"), 10_000).unref();
  };
  process.on("SIGINT", stop).on("SIGTERM", stop);
  process.stdin.once("end", stop).resume();
  const code = await closed(child);
  const after = await finishLane({
    living: livingProcesses,
    end: endProcess,
    delay,
    now: () => performance.now(),
    listings,
  });
  const report = (word, value) =>
    process.stdout.write(`LINUX_ELECTRON_${word} ${JSON.stringify(value)}\n`);
  if (after.left.length) report("PROCESS_LEFT", after.left);
  else if (after.lingered.length) report("SETTLED", after.lingered);
  const attempted = after.seen.names + after.seen.outward > 0;
  if (attempted) {
    report("NETWORK_ATTEMPT", after.seen);
    process.stdout.write(after.listings.join(""));
  }
  const failed = code !== 0 || cancelled || attempted || after.left.length > 0;
  process.exit(failed ? 1 : 0);
}

const entries = (directory) =>
  fs.readdir(directory).catch((error) => {
    if (error.code === "ENOENT") return [];
    throw error;
  });

export async function runLanes({
  signals = process,
  launch = spawn,
  root = repository,
  environment = process.env,
  print = (text) => process.stdout.write(text),
} = {}) {
  let child,
    cancelled = false;
  const cancel = () => {
    cancelled = true;
    child?.stdin.end();
  };
  signals.on("SIGINT", cancel).on("SIGTERM", cancel);
  const logs = path.join(root, LOGS);
  await fs.mkdir(logs, { recursive: true });
  const fixtures = path.join(root, FIXTURES);
  // Profiles and temporary files of every lane, removed however this ends.
  const scratch = await fs.mkdtemp(path.join(os.tmpdir(), "farol-lanes-"));
  let failed = 0;
  try {
    for (const [index, lane] of LANES.entries()) {
      const directory = path.join(scratch, String(index));
      for (const name of ["home", "tmp"])
        await fs.mkdir(path.join(directory, name), { recursive: true });
      const log = path.join(logs, `${lane.id}.log`);
      const output = await fs.open(log, "w");
      let code;
      try {
        const before = await entries(fixtures);
        // The listing was awaited, so a signal may have come during it.
        if (cancelled) {
          await fs.rm(log);
          break;
        }
        child = launch(
          "sudo",
          namespaceArguments(process.execPath, lane.id, directory, environment),
          { cwd: root, stdio: ["pipe", output.fd, output.fd] },
        );
        child.stdin.on("error", () => {});
        // One that came before the child was assigned found nobody to tell.
        if (cancelled) child.stdin.end();
        code = await closed(child);
        // A lane that was ended by force cannot remove its own fixture. The
        // namespace has ended, so nothing still writes what the lane added.
        for (const name of await entries(fixtures))
          if (!before.includes(name))
            await fs.rm(path.join(fixtures, name), {
              recursive: true,
              force: true,
            });
      } finally {
        await output.close();
      }
      print(`${code === 0 ? "PASS" : "FAIL"} ${lane.id}\n`);
      // Only the logs of failed lanes are kept. A passing lane still shows the
      // runner's own lines, such as what was slow to end.
      const text = await fs.readFile(log, "utf8");
      if (code === 0) {
        print(text.replace(/^(?!LINUX_ELECTRON_).*(?:\n|$)/gmu, ""));
        await fs.rm(log);
      } else {
        failed++;
        print(text);
      }
    }
  } finally {
    await fs.rm(scratch, { recursive: true, force: true });
  }
  return { failed, cancelled };
}

async function lanes() {
  if (process.platform !== "linux" || !process.env.DISPLAY)
    throw Error("LINUX_ELECTRON_REQUIRES_LINUX_DISPLAY");
  // A build that fails leaves the app lanes to fail; the others still run.
  const built = await closed(
    spawn(process.execPath, [APP_BUILD], {
      cwd: repository,
      stdio: "inherit",
    }),
  );
  const { failed, cancelled } = await runLanes();
  process.exitCode = built !== 0 || failed || cancelled ? 1 : 0;
}

if (process.argv[1] && path.resolve(process.argv[1]) === script) {
  const [mode, ...rest] = process.argv.slice(2);
  if (mode === "--inside") await inside(...rest);
  else await lanes();
}
