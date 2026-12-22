import { EventEmitter, once } from "node:events";
import { PassThrough } from "node:stream";
import {
  afterEach,
  beforeEach,
  expect,
  it,
  vi,
  type MockInstance,
} from "vitest";
import { recordTerminal } from "../../apps/desktop/bridge/terminal-recorder";

const ports = vi.hoisted(() => ({ spawn: vi.fn() }));
vi.mock("node:child_process", () => ({ spawn: ports.spawn }));
const profile = {
  profileId: "profile",
  root: "/synthetic/profile",
  home: "/synthetic/home",
  device: "1",
  inode: "2",
};
const ack = {
  handoffId: "handoff",
  receiptDigest: "d".repeat(64),
  ackDigest: "a".repeat(64),
};
const observation = {
  ...ack,
  backendGeneration: "generation",
  hostLifetimeId: "host",
  childLaunchId: "child",
  exitCode: "0",
  signal: "",
  forced: false,
};
let child: EventEmitter & {
  stdin: PassThrough;
  stdout: PassThrough;
  stderr: PassThrough;
  stdio: (PassThrough | undefined)[];
  kill: ReturnType<typeof vi.fn>;
};
// The fourth stream and every way the host ended it.
let receipt: PassThrough;
let answers: MockInstance;
beforeEach(() => {
  vi.useFakeTimers();
  const stdin = new PassThrough();
  const stdout = new PassThrough();
  const stderr = new PassThrough();
  receipt = new PassThrough();
  receipt.resume();
  answers = vi.spyOn(receipt, "end");
  child = Object.assign(new EventEmitter(), {
    stdin,
    stdout,
    stderr,
    stdio: [stdin, stdout, stderr, receipt],
    kill: vi.fn(),
  });
  ports.spawn.mockReset().mockReturnValue(child);
});
afterEach(() => vi.useRealTimers());
const record = () =>
  recordTerminal("/attested/backend", profile, observation, ack);
const line = JSON.stringify(ack) + "\n";
// The child writes its whole reply and closes its standard output.
const reply = async (bytes: string | Buffer) => {
  const ended = once(child.stdout, "end");
  child.stdout.end(bytes);
  await ended;
};
const confirmedExactly = (bytes: string) =>
  expect(answers.mock.calls).toEqual([[Buffer.from(bytes)]]);
const confirmedNothing = () => expect(answers.mock.calls).toEqual([[]]);

it("sends exact retained identity once, echoes the exact reply and waits for original successful close", async () => {
  let payload = "";
  child.stdin.on("data", (bytes) => {
    payload += bytes.toString();
  });
  const done = record();
  let settled = false;
  void done.then(() => {
    settled = true;
  });
  child.stdout.write(line.slice(0, 7));
  await vi.advanceTimersByTimeAsync(0);
  expect(answers).not.toHaveBeenCalled();
  await reply(line.slice(7));
  confirmedExactly(line);
  expect(settled).toBe(false);
  expect(JSON.parse(payload)).toEqual(observation);
  expect(ports.spawn).toHaveBeenCalledExactlyOnceWith(
    "/attested/backend",
    [
      "record-native-terminal",
      "--profile",
      "profile",
      "--profile-root",
      "/synthetic/profile",
      "--profile-device",
      "1",
      "--profile-inode",
      "2",
      "--receipt-fd=3",
    ],
    { stdio: ["pipe", "pipe", "pipe", "pipe"] },
  );
  child.emit("close", 0, null);
  await done;
  expect(child.kill).not.toHaveBeenCalled();
  expect(answers).toHaveBeenCalledTimes(1);
});
it("registers every error handler before it writes the observation", () => {
  let handlers: number[] = [];
  const end = child.stdin.end.bind(child.stdin);
  vi.spyOn(child.stdin, "end").mockImplementation((...args: unknown[]) => {
    handlers = [
      child.stdin,
      child.stdout,
      child.stderr,
      receipt,
      child as EventEmitter,
    ].map((stream) => stream.listenerCount("error"));
    return end(args[0] as string);
  });
  void record().catch(() => {});
  expect(handlers).toHaveLength(5);
  expect(handlers.every((count) => count > 0)).toBe(true);
  child.emit("close", 1, null);
});
it.each([
  ["crossed ACK", JSON.stringify({ ...ack, ackDigest: "b".repeat(64) }) + "\n"],
  [
    "duplicate field",
    line.replace('"handoffId":', '"handoffId":"other","handoffId":'),
  ],
  ["unknown field", JSON.stringify({ ...ack, other: 1 }) + "\n"],
  ["missing reply", ""],
  ["unterminated line", JSON.stringify(ack)],
  ["trailing data", line + "x"],
  ["two lines", line + line],
  ["a blank second line", line + "\n"],
  ["a line break inside", line.replace(",", ",\n")],
  ["a byte order mark", "\uFEFF" + line],
  [
    "invalid UTF-8",
    Buffer.concat([
      Buffer.from(JSON.stringify(ack)),
      Buffer.from([0xff, 0x0a]),
    ]),
  ],
] as const)(
  "confirms nothing and rejects %s even at a zero close",
  async (_name, bytes) => {
    const check = expect(record()).rejects.toMatchObject({ state: "unknown" });
    await reply(bytes);
    confirmedNothing();
    child.emit("close", 0, null);
    await check;
    // The child is left to read the empty confirmation and fence itself.
    expect(child.kill).not.toHaveBeenCalled();
    expect(ports.spawn).toHaveBeenCalledTimes(1);
  },
);
it.each([
  ["nonzero terminal", 1, null],
  ["signal terminal", null, "SIGTERM"],
] as const)(
  "rejects %s after a confirmed reply without replacement",
  async (_name, code, signal) => {
    const check = expect(record()).rejects.toMatchObject({ state: "unknown" });
    await reply(line);
    child.emit("close", code, signal);
    await check;
    expect(ports.spawn).toHaveBeenCalledTimes(1);
  },
);
it("rejects a zero close whose reply never ended", async () => {
  const check = expect(record()).rejects.toMatchObject({ state: "unknown" });
  child.stdout.write(line);
  child.emit("close", 0, null);
  await check;
  expect(answers).not.toHaveBeenCalled();
});
it("confirms nothing to a child it killed at its deadline", async () => {
  const check = expect(record()).rejects.toMatchObject({ state: "unknown" });
  child.stdout.write(line);
  await vi.advanceTimersByTimeAsync(3000);
  expect(child.kill).toHaveBeenCalledExactlyOnceWith("SIGKILL");
  confirmedNothing();
  await reply("");
  child.emit("close", 0, null);
  await check;
  confirmedNothing();
});
it.each(["stdin", "stdout", "stderr", "receipt", "child"] as const)(
  "confirms nothing more and rejects a %s error",
  async (source) => {
    const check = expect(record()).rejects.toMatchObject({ state: "unknown" });
    const failing = {
      stdin: child.stdin,
      stdout: child.stdout,
      stderr: child.stderr,
      receipt,
      child: child as EventEmitter,
    }[source];
    failing.emit("error", new Error("private native diagnostic"));
    expect(child.kill).toHaveBeenCalledExactlyOnceWith("SIGKILL");
    confirmedNothing();
    child.emit("close", 0, null);
    await check;
  },
);
it("rejects a failed confirmation write even at a zero close", async () => {
  const check = expect(record()).rejects.toMatchObject({ state: "unknown" });
  answers.mockImplementation(() => {
    throw new Error("broken pipe");
  });
  await reply(line);
  expect(child.kill).toHaveBeenCalledExactlyOnceWith("SIGKILL");
  expect(answers).toHaveBeenCalledTimes(1);
  child.emit("close", 0, null);
  await check;
});
it("ends a child without its confirmation pipe", async () => {
  child.stdio[3] = undefined;
  await expect(record()).rejects.toMatchObject({
    code: "terminal_record_pipes_unavailable",
  });
  expect(child.kill).toHaveBeenCalledExactlyOnceWith("SIGKILL");
  for (const stream of [child.stdin, child.stdout, child.stderr]) {
    expect(stream.destroyed).toBe(true);
    expect(() => stream.emit("error", Error("late"))).not.toThrow();
  }
  expect(() => child.emit("error", Error("late"))).not.toThrow();
});
it.each(["stdout", "stderr"] as const)(
  "bounds %s and refuses even a subsequent reply and zero close",
  async (stream) => {
    const check = expect(record()).rejects.toMatchObject({ state: "unknown" });
    child[stream].write("x".repeat(8193));
    confirmedNothing();
    await reply(stream === "stdout" ? "" : line);
    confirmedNothing();
    child.emit("close", 0, null);
    await check;
    expect(child.kill).toHaveBeenCalledExactlyOnceWith("SIGKILL");
  },
);
it("retains unknown cleanup after a late valid reply and close", async () => {
  const done = record();
  const check = expect(done).rejects.toMatchObject({
    code: "terminal_recorder_cleanup_unconfirmed",
  });
  await vi.advanceTimersByTimeAsync(4000);
  await check;
  child.stdout.write(JSON.stringify(ack));
  child.emit("close", 0, null);
  await expect(done).rejects.toMatchObject({ state: "unknown" });
  expect(ports.spawn).toHaveBeenCalledTimes(1);
  expect(child.kill).toHaveBeenCalledTimes(1);
});
it("classifies synchronous launch failure without retry", async () => {
  ports.spawn.mockImplementation(() => {
    throw new Error("private native diagnostic");
  });
  await expect(record()).rejects.toMatchObject({
    code: "terminal_record_launch_unconfirmed",
  });
  expect(ports.spawn).toHaveBeenCalledTimes(1);
});
it("waits for bounded cleanup when kill itself throws", async () => {
  child.kill.mockImplementation(() => {
    throw new Error("kill refused");
  });
  const check = expect(record()).rejects.toMatchObject({
    code: "terminal_recorder_cleanup_unconfirmed",
  });
  await vi.advanceTimersByTimeAsync(4000);
  await check;
});
