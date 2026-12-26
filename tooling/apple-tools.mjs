import { spawnSync } from "node:child_process";

const minutes = (value) => value * 60_000;
const quick = new Set(["info", "validate"]);

// Every call has an end. A submission may upload for long; the wait names its
// own limit to the tool, and this one is behind it.
export const APPLE_TOOLS = Object.freeze({
  codesign: { command: "/usr/bin/codesign", prefix: [], deadline: minutes(10) },
  ditto: { command: "/usr/bin/ditto", prefix: [], deadline: minutes(10) },
  notarytool: {
    command: "/usr/bin/xcrun",
    prefix: ["notarytool"],
    deadline: minutes(60),
  },
  stapler: {
    command: "/usr/bin/xcrun",
    prefix: ["stapler"],
    deadline: minutes(10),
  },
});

/**
 * Calls a tool to its end. `failure` is null when the tool itself answered,
 * with whatever status, and otherwise why nobody knows its answer.
 */
export function toolRunner(tools = APPLE_TOOLS) {
  return (tool, arguments_) => {
    const { command, prefix, deadline } = tools[tool];
    const { status, signal, error, stdout, stderr } = spawnSync(
      command,
      [...prefix, ...arguments_],
      {
        encoding: "utf8",
        maxBuffer: 4 * 1024 * 1024,
        timeout: quick.has(arguments_[0])
          ? Math.min(deadline, minutes(5))
          : deadline,
        killSignal: "SIGKILL",
      },
    );
    const failure =
      error?.code === "ETIMEDOUT"
        ? "timeout"
        : error
          ? `not-run:${error.code}`
          : signal
            ? `signal:${signal}`
            : null;
    return {
      status: failure === null ? status : null,
      failure,
      stdout: stdout ?? "",
      stderr: stderr ?? "",
    };
  };
}

function fail(code, detail) {
  throw new Error(detail ? `${code}:${detail}` : code);
}

/** The tool's own answer, or a stop that says that there is none. */
export function answered(answer, tool, what) {
  if (answer?.failure || typeof answer?.status !== "number")
    fail("TOOL_UNANSWERED", `${tool} ${what}:${answer?.failure ?? "unknown"}`);
  return answer;
}

/** An answer that has to be a yes. `code` is what a refusal is called. */
export function requireTool(run, tool, arguments_, code) {
  const answer = answered(run(tool, arguments_), tool, arguments_[0]);
  if (answer.status !== 0) fail(code, answer.stderr.trim().slice(0, 400));
  return answer;
}
