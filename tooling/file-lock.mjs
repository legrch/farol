import { spawn } from "node:child_process";

// A kernel flock held by a tiny child that exits when this process's pipe
// closes, so a crashed or killed owner never leaves a stale lock to be
// reclaimed. The lock file itself is permanent; its text is diagnostics only.
const HOLDER = `import fcntl, os, sys
fd = os.open(sys.argv[1], os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW, 0o600)
try:
    fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
except BlockingIOError:
    sys.stdout.write("busy\\n")
    sys.stdout.flush()
    sys.exit(3)
os.ftruncate(fd, 0)
os.write(fd, (sys.argv[2] + "\\n").encode())
sys.stdout.write("locked\\n")
sys.stdout.flush()
sys.stdin.buffer.read()
`;

/**
 * Takes the lock or says who refuses: `busy` is a live owner, `failed` is an
 * answer that nobody has. Only `locked` has `release` and `lost`.
 */
export async function holdFileLock(file, { python = "/usr/bin/python3" } = {}) {
  const child = spawn(
    python,
    [
      "-I",
      "-c",
      HOLDER,
      file,
      JSON.stringify({ pid: process.pid, at: new Date().toISOString() }),
    ],
    { stdio: ["pipe", "pipe", "ignore"], env: { PATH: "/usr/bin:/bin" } },
  );
  const answer = await new Promise((resolve) => {
    let text = "";
    child.stdout.on("data", (chunk) => {
      text += chunk;
      if (text.includes("\n")) resolve(text.trim());
    });
    child.on("error", () => resolve("failed"));
    child.on("exit", () => resolve(text.trim() || "failed"));
  });
  if (answer !== "locked") {
    child.kill();
    return { state: answer === "busy" ? "busy" : "failed" };
  }
  child.stdout.removeAllListeners("data");
  // Never keep this process alive for the lock alone.
  child.unref();
  child.stdin.unref();
  child.stdout.unref();
  const exited = new Promise((resolve) => child.once("exit", resolve));
  return {
    state: "locked",
    lost: async () => {
      await new Promise((resolve) => setImmediate(resolve));
      return child.exitCode !== null || child.signalCode !== null;
    },
    release: async () => {
      if (child.exitCode !== null || child.signalCode !== null) return;
      child.ref();
      child.stdin.end();
      await exited;
    },
  };
}
