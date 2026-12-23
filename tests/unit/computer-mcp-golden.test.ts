// The states of the launch root that the TypeScript and the Go owners of the
// Computer MCP lifetime, execution fence and verification receipt share. A row
// is a tree and the answers to calls on it; `after` is the tree they leave.
// This file holds the TypeScript side; tests/integration/computer holds Go to
// the same JSON, so each side reads what the other writes.
// Regenerate with FAROL_GOLDEN=write.
import { createHash } from "node:crypto";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it } from "vitest";

import { PrivateExecutionFence } from "../../src/modules/computer/infra/mcp/fence";
import { PrivateMcpLifecycle } from "../../src/modules/computer/infra/mcp/lifecycle";
import {
  checkConnectorAttachment,
  clearAndConfirmOriginalConnectorVerificationReceipt,
  clearConnectorVerificationReceipt,
  readConnectorVerificationReceipt,
} from "../../src/modules/computer/infra/mcp/receipt";

type Node =
  | Readonly<{ path: string; dir: string }>
  | Readonly<{ path: string; file: string; mode: string }>
  | Readonly<{ path: string; link: string }>;
type Call = readonly string[];
type Case = Readonly<{ name: string; tree: Node[]; calls: Call[][] }>;
type Script = Readonly<{ calls: Call[]; answers: string[]; after: Node[] }>;
type Row = Readonly<{ name: string; tree: Node[]; scripts: Script[] }>;
type Owner = (root: string) => (call: Call) => Promise<string>;

const dir = (name: string, mode = "700"): Node => ({ path: name, dir: mode });
const file = (name: string, text: string, mode = "600"): Node => ({
  path: name,
  file: text,
  mode,
});
const link = (name: string, target: string): Node => ({
  path: name,
  link: target,
});
const sha = (value: string) => createHash("sha256").update(value).digest("hex");

const time = "2026-12-01T10:00:00.000Z";
const uuid = "22222222-2222-4222-8222-222222222222";
const other = "33333333-3333-4333-8333-333333333333";

async function materialize(root: string, tree: Node[]) {
  for (const node of tree) {
    const target = path.join(root, node.path);
    if ("dir" in node) {
      await fs.mkdir(target);
      await fs.chmod(target, Number.parseInt(node.dir, 8));
    } else if ("link" in node) await fs.symlink(node.link, target);
    else {
      await fs.writeFile(target, node.file);
      await fs.chmod(target, Number.parseInt(node.mode, 8));
    }
  }
}

// Clock readings and new identities are not part of the format.
function normal(text: string, given: Node[]): string {
  const known = JSON.stringify(given);
  return text
    .replace(/\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d\.\d{3}Z/gu, (value) =>
      known.includes(value) ? value : "<time>",
    )
    .replace(
      /[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/gu,
      (value) => (known.includes(value) ? value : "<uuid>"),
    );
}

async function snapshot(
  root: string,
  given: Node[],
  relative = "",
): Promise<Node[]> {
  const nodes: Node[] = [];
  for (const name of (await fs.readdir(path.join(root, relative))).sort()) {
    const at = relative ? `${relative}/${name}` : name;
    const target = path.join(root, at);
    const info = await fs.lstat(target);
    const mode = (info.mode & 0o777).toString(8);
    if (info.isSymbolicLink())
      nodes.push(link(normal(at, given), await fs.readlink(target)));
    else if (info.isDirectory())
      nodes.push(
        dir(normal(at, given), mode),
        ...(await snapshot(root, given, at)),
      );
    else
      nodes.push(
        file(
          normal(at, given),
          normal(await fs.readFile(target, "utf8"), given),
          mode,
        ),
      );
  }
  return nodes;
}

const roots: string[] = [];
afterEach(async () => {
  for (const root of roots.splice(0))
    await fs.rm(root, { recursive: true, force: true });
});

async function answer(work: () => Promise<string>): Promise<string> {
  try {
    return await work();
  } catch (error) {
    const failure = error as NodeJS.ErrnoException;
    if (failure.name === "ZodError") return "INVALID";
    if (/^[A-Z][A-Z_]{8,}$/u.test(failure.message)) return failure.message;
    if (failure.code === "EEXIST" && failure.path?.endsWith("mutation.lock"))
      return "EXECUTION_FENCE_MUTATION_HELD";
    if (failure.code) return "IO";
    throw error;
  }
}

const fence: Owner = (root) => {
  let owner = new PrivateExecutionFence({ root });
  let held: (() => Promise<void>) | undefined;
  return ([method, ...args]) =>
    answer(async () => {
      const first = args[0] ?? "";
      switch (method) {
        case "admit":
        case "hold": {
          const lease = await owner.acquireAdmission();
          if (!lease.admitted) return lease.code;
          if (method === "hold") held = () => lease.release();
          else await lease.release();
          return "admitted";
        }
        case "drop":
          await held?.();
          return "done";
        case "raise":
          await owner.raise({ operationId: first, taskId: args[1] ?? "" });
          return "done";
        case "lower":
          await owner.lower(first);
          return "done";
        case "release":
          await owner.release(first);
          return "done";
        case "reconcile":
          await owner.reconcile(
            args.map((pair) => {
              const [operationId = "", taskId = ""] = pair.split("/");
              return { operationId, taskId };
            }),
          );
          return "done";
        case "reserve":
          await owner.reserveShell(first);
          return "done";
        case "clear":
          await owner.clearShell(first);
          return "done";
        case "quarantine":
          owner.quarantineShell(first);
          return "done";
        case "archive":
          return String(await owner.archiveShellHistoryForFreshStart());
        case "drain":
          return owner.withUpdateDrain(async () => "done");
        case "restart":
          owner = new PrivateExecutionFence({ root });
          return "done";
        default:
          throw new Error(`unknown call ${method}`);
      }
    });
};

const lifecycle: Owner = (root) => {
  let owner = new PrivateMcpLifecycle(root);
  let member: Awaited<ReturnType<PrivateMcpLifecycle["join"]>> | undefined;
  return ([method, ...args]) =>
    answer(async () => {
      const first = args[0] ?? "";
      switch (method) {
        case "prepare":
          await owner.prepare(first);
          return "done";
        case "join":
          member = await owner.join(first);
          return "done";
        case "leave":
          await member?.release({ effectsUnresolved: first === "unresolved" });
          return "done";
        case "stop":
          await owner.beginStop();
          return "done";
        case "wait":
          await owner.waitForStop(1);
          return "done";
        case "confirm":
          await owner.confirmStop(1);
          return "done";
        case "observe":
          return `stopping=${await owner.isStopping()} unconfirmed=${await owner.hasUnconfirmedStop()}`;
        case "proof": {
          const proof = owner.confirmedOriginalStop();
          return proof
            ? `stop=${proof.stopRevision} preparation=${proof.preparationRevision}`
            : "none";
        }
        case "fresh":
          return owner.withInactiveForFreshStart(async () => {
            if (first === "fail") throw new Error("FRESH_ADMISSION_FAILED");
            return "done";
          });
        case "notice":
          return String(owner.hasInterruptedShellHistory);
        case "restart":
          owner = new PrivateMcpLifecycle(root);
          return "done";
        default:
          throw new Error(`unknown call ${method}`);
      }
    });
};

const parent = "44444444-4444-4444-8444-444444444444";
const effect = "55555555-5555-4555-8555-555555555555";

const receipt: Owner = (root) => {
  return ([method, ...args]) =>
    answer(async () => {
      switch (method) {
        case "read": {
          const value = await readConnectorVerificationReceipt(root, {
            readOnly: true,
          });
          return value ? JSON.stringify(value) : "absent";
        }
        case "clear":
          await clearConnectorVerificationReceipt(root);
          return "done";
        case "confirm": {
          const proof =
            await clearAndConfirmOriginalConnectorVerificationReceipt(
              root,
              args[0] ?? parent,
              effect,
            );
          const { digest, ...evidence } = proof;
          expect(digest).toBe(sha(JSON.stringify({ schema: 1, ...evidence })));
          return `${proof.readback} prior=${proof.priorReceiptDigest}`;
        }
        case "check": {
          const [generation, challenge, preparedAt, approved, expected] = args;
          const value = await readConnectorVerificationReceipt(root, {
            readOnly: true,
          });
          if (!value) return "absent";
          const verdict = checkConnectorAttachment({
            receipt: value,
            challenge: {
              challengeSha256: challenge ?? "",
              preparedAt: preparedAt ?? "",
            },
            computerGeneration: Number(generation),
            approvedWorkspaceIds: (approved ?? "").split(","),
            expectedWorkspaceId: expected || undefined,
          });
          return verdict.attached ? "attached" : verdict.reason;
        }
        default:
          throw new Error(`unknown call ${method}`);
      }
    });
};

// ---- the fence -------------------------------------------------------------

const F = "execution-fence";
const M = "execution-fence-mutation.lock";
const lock = file(`${F}/admission.lock`, "");
const recordName = (operation: string) => `${F}/${sha(operation)}.json`;
const recordText = (operation: string, task: string) =>
  JSON.stringify({
    schema: 1,
    kind: "summary_only_phase",
    operationId: operation,
    taskId: task,
    raisedAt: time,
  });
const record = (operation: string, task: string) =>
  file(recordName(operation), recordText(operation, task));
const shellName = (operation: string, prefix = "") =>
  `${F}/${prefix}shell-${sha(operation)}.json`;
const shellText = (operation: string) =>
  JSON.stringify({ schema: 1, operationId: operation });
const shell = (operation: string, prefix = "") =>
  file(shellName(operation, prefix), shellText(operation));
const base = [dir(F), lock];
const spoiled = (text: string) => [...base, file(recordName("op-1"), text)];
const first = [[["admit"]], [["drain"]]];

const fenceCases: Case[] = [
  {
    name: "absent",
    tree: [],
    calls: [
      ...first,
      [["archive"]],
      [["lower", "op-1"]],
      [["release", "task-1"]],
      [["reconcile"]],
      [["raise", "op-1", "task-1"], ["admit"], ["lower", "op-1"], ["admit"]],
      [["raise", "op </>&\u2028é", "task-1"]],
      [["raise", "", "task-1"]],
      [
        ["reconcile", "op-1/task-1", "op-2/task-2"],
        ["release", "task-1"],
      ],
      [
        ["admit"],
        ["reserve", "cmd-1"],
        ["admit"],
        ["clear", "cmd-1"],
        ["admit"],
      ],
      [
        ["admit"],
        ["reserve", "cmd-1"],
        ["quarantine", "cmd-1"],
        ["admit"],
        ["clear", "cmd-1"],
      ],
      [["admit"], ["reserve", "cmd-1"], ["reserve", "cmd-1"]],
      [["reserve", "cmd-1"]],
      [["admit"], ["reserve", "no spaces"], ["clear", "cmd-1"]],
      [["hold"], ["raise", "op-1", "task-1"], ["drain"], ["drop"], ["drain"]],
    ],
  },
  { name: "empty", tree: base, calls: [...first, [["archive"]]] },
  {
    name: "raised",
    tree: [...base, record("op-1", "task-1")],
    calls: [
      ...first,
      [["lower", "op-2"], ["admit"]],
      [["release", "task-2"], ["admit"]],
      [["lower", "op-1"], ["admit"]],
      [["release", "task-1"], ["admit"]],
      [["reconcile", "op-1/task-1"]],
      [["reconcile"], ["admit"]],
      [["archive"], ["admit"]],
    ],
  },
  {
    name: "crashed holding the mutation lock before the record",
    tree: [dir(F), lock, dir(M)],
    calls: [...first, [["lower", "op-1"]], [["archive"]]],
  },
  {
    name: "crashed with the temporary written",
    tree: [
      ...base,
      file(`${recordName("op-1")}.4242.tmp`, '{"schema":'),
      dir(M),
    ],
    calls: [...first, [["release", "task-1"]], [["reconcile"]]],
  },
  {
    name: "half-written record",
    tree: spoiled('{"schema":1,'),
    calls: [
      ...first,
      [["release", "task-1"], ["admit"]],
      [["reconcile", "op-1/task-1"], ["admit"]],
      [["reconcile"], ["admit"]],
    ],
  },
  { name: "empty record", tree: spoiled(""), calls: first },
  {
    name: "another schema",
    tree: spoiled(recordText("op-1", "task-1").replace(":1,", ":2,")),
    calls: first,
  },
  {
    name: "extra field",
    tree: spoiled(recordText("op-1", "task-1").replace("{", '{"x":1,')),
    calls: first,
  },
  {
    name: "field in another case",
    tree: spoiled(recordText("op-1", "task-1").replace("taskId", "TaskId")),
    calls: first,
  },
  {
    name: "duplicate field keeps the last",
    tree: spoiled(recordText("op-1", "task-1").replace("{", '{"schema":2,')),
    calls: first,
  },
  {
    name: "identity over the bound",
    tree: spoiled(recordText("o".repeat(161), "task-1")),
    calls: first,
  },
  {
    name: "over the size bound",
    tree: spoiled(recordText("op-1", "task-1") + " ".repeat(4096)),
    calls: [...first, [["release", "task-1"], ["admit"]]],
  },
  {
    name: "record readable by others",
    tree: [
      ...base,
      file(recordName("op-1"), recordText("op-1", "task-1"), "644"),
    ],
    calls: first,
  },
  {
    name: "record is a link",
    tree: [
      ...base,
      file("elsewhere", recordText("op-1", "task-1")),
      link(recordName("op-1"), "../elsewhere"),
    ],
    calls: [
      ...first,
      [["reconcile", "op-1/task-1"], ["admit"]],
      [["release", "task-1"], ["admit"]],
    ],
  },
  {
    name: "record is a directory",
    tree: [...base, dir(recordName("op-1"))],
    calls: [...first, [["lower", "op-1"]], [["reconcile"]]],
  },
  {
    name: "foreign entry",
    tree: [...base, file(`${F}/notes`, "x")],
    calls: [...first, [["reconcile"]]],
  },
  {
    name: "shell reserved",
    tree: [...base, shell("cmd-1")],
    calls: [
      ...first,
      [["raise", "op-1", "task-1"]],
      [["clear", "cmd-1"]],
      [["reconcile"]],
      [["archive"], ["admit"], ["archive"]],
    ],
  },
  {
    name: "shell marker half written",
    tree: [...base, file(shellName("cmd-1"), "")],
    calls: [...first, [["archive"], ["admit"]]],
  },
  {
    name: "shell history",
    tree: [...base, shell("cmd-1", "unresolved-")],
    calls: [...first, [["archive"]], [["reconcile"]]],
  },
  {
    name: "archive half done",
    tree: [...base, shell("cmd-1", "unresolved-"), shell("cmd-2")],
    calls: [...first, [["archive"], ["admit"]]],
  },
  {
    name: "archive would overwrite history",
    tree: [...base, shell("cmd-1"), shell("cmd-1", "unresolved-")],
    calls: [[["archive"]]],
  },
  {
    name: "unknown shell name",
    tree: [...base, file(`${F}/shell-old`, "x")],
    calls: [...first, [["archive"]], [["raise", "op-1", "task-1"]]],
  },
  {
    name: "shell marker readable by others",
    tree: [...base, file(shellName("cmd-1"), shellText("cmd-1"), "644")],
    calls: [[["archive"]]],
  },
  {
    name: "directory open to others",
    tree: [dir(F, "755"), lock],
    calls: [...first, [["raise", "op-1", "task-1"]], [["archive"]]],
  },
  {
    name: "lock open to others",
    tree: [dir(F), file(`${F}/admission.lock`, "", "644")],
    calls: [...first, [["raise", "op-1", "task-1"]]],
  },
];

// ---- the lifetime ----------------------------------------------------------

const L = "mcp-lifecycle";
const a = "a".repeat(64);
const b = "b".repeat(64);
const lifetime = file(`${L}/lifetime.lock`, "");
const marker = (name: string, text = "1\n") => file(`${L}/${name}`, text);
const bare = [dir(L), lifetime];
const prepared = [...bare, marker(`prepared-${a}`)];
const joined = [...prepared, marker(`active-${uuid}`)];
const stopping = [...prepared, marker("stopping")];
const stopped = [...stopping, marker(`revoked-${a}`)];
const stop = [
  ["observe"],
  ["wait"],
  ["observe"],
  ["confirm"],
  ["observe"],
  ["proof"],
];
const open = [
  [["observe"], ["join", a], ["leave"]],
  [["stop"], ...stop],
  [["prepare", b], ["join", b], ["leave"]],
  [["fresh"], ["observe"], ["notice"]],
];

const lifecycleCases: Case[] = [
  {
    name: "absent",
    tree: [],
    calls: [
      [["observe"], ["proof"]],
      [["join", a]],
      [["stop"], ...stop, ["restart"], ["observe"], ["proof"]],
      [["wait"]],
      [["confirm"]],
      [["prepare", a], ["join", a], ["leave"]],
      [
        ["prepare", "short"],
        ["join", "short"],
      ],
      [["fresh"], ["notice"]],
      [
        ["prepare", a],
        ["prepare", a],
        ["join", a],
      ],
      [["prepare", a], ["prepare", b], ["join", a], ["join", b], ["leave"]],
      [
        ["prepare", a],
        ["join", a],
        ["stop"],
        ["wait"],
        ["confirm"],
        ["prepare", b],
        ["fresh"],
        ["leave"],
        ...stop,
        ["prepare", b],
        ["observe"],
        ["proof"],
      ],
      [["prepare", a], ["join", a], ["leave", "unresolved"], ["stop"], ...stop],
      [["stop"], ["confirm"], ["stop"], ["proof"], ["confirm"], ["proof"]],
      [
        ["stop"],
        ["fresh", "fail"],
        ["observe"],
        ["fresh"],
        ["observe"],
        ["proof"],
      ],
    ],
  },
  { name: "prepared", tree: prepared, calls: open },
  { name: "joined by a member that died", tree: joined, calls: open },
  {
    name: "stopping",
    tree: stopping,
    calls: [
      [["observe"], ["join", a]],
      stop,
      [["prepare", b], ["observe"], ["join", b], ["leave"]],
      [["fresh"], ["observe"], ["proof"]],
    ],
  },
  {
    name: "stopped",
    tree: stopped,
    calls: [
      [["join", a]],
      stop,
      [["prepare", a]],
      [["prepare", b], ["join", b], ["leave"]],
      [["fresh"], ["observe"]],
    ],
  },
  {
    name: "stopping as an old maintenance directory",
    tree: [...prepared, dir(`${L}/stopping`)],
    calls: [
      [["observe"], ["join", a]],
      stop,
      [["stop"]],
      [["prepare", b], ["observe"]],
    ],
  },
  {
    name: "stopping as a directory that holds something",
    tree: [...prepared, dir(`${L}/stopping`), marker("stopping/x")],
    calls: [[["observe"]], [["join", a]], [["stop"]], [["prepare", b]]],
  },
  // Crashes between two writes.
  { name: "directory without its lock", tree: [dir(L)], calls: open },
  {
    name: "half-written prepared marker",
    tree: [...bare, marker(`prepared-${a}`, "")],
    calls: [
      [["join", a]],
      [["stop"], ["confirm"]],
      [["prepare", b]],
      [["fresh"]],
    ],
  },
  {
    name: "revoked before the next prepared marker",
    tree: [...prepared, marker(`revoked-${a}`)],
    calls: open,
  },
  {
    name: "prepared while the old stop still stands",
    tree: [...bare, marker(`prepared-${b}`), marker("stopping")],
    calls: [[["join", b]], stop, [["prepare", a], ["observe"]]],
  },
  {
    name: "half-written stopping marker",
    tree: [...prepared, marker("stopping", "")],
    calls: [
      [["observe"]],
      [["join", a]],
      [["stop"], ["observe"]],
      [["wait"]],
      [["confirm"]],
      [["prepare", b]],
    ],
  },
  {
    name: "half-written member marker",
    tree: [...prepared, marker(`active-${uuid}`, "")],
    calls: [
      [["join", a], ["leave"]],
      [["stop"], ["wait"], ["confirm"], ["observe"]],
      [["prepare", b]],
      [["fresh"]],
    ],
  },
  {
    name: "half-written revocation",
    tree: [...prepared, marker(`revoked-${a}`, "")],
    calls: [[["join", a]], [["stop"], ["confirm"]], [["prepare", b]]],
  },
  {
    name: "unknown prepared name",
    tree: [...bare, marker("prepared-old")],
    calls: [[["stop"], ["confirm"]], [["prepare", a]], [["fresh"]]],
  },
  {
    name: "unknown member name",
    tree: [...prepared, marker("active-old")],
    calls: [[["stop"], ["wait"]], [["confirm"]], [["prepare", b]]],
  },
  {
    name: "member marker readable by others",
    tree: [...prepared, file(`${L}/active-${other}`, "1\n", "644")],
    calls: [[["stop"], ["wait"]], [["prepare", b]]],
  },
  {
    name: "stopping marker is a link",
    tree: [
      ...prepared,
      file("elsewhere", "1\n"),
      link(`${L}/stopping`, "../elsewhere"),
    ],
    calls: [[["observe"]], [["join", a]], [["prepare", b]]],
  },
  {
    name: "reconciliation half done",
    tree: [
      ...stopping,
      dir(`${L}/reconciling-${other}`),
      dir(`${L}/retired-${other}`),
      marker(`retired-${other}/active-${uuid}`),
    ],
    calls: [
      [["observe"], ["join", a], ["leave"]],
      [["wait"]],
      [["confirm"]],
      [["prepare", b]],
      [["fresh"]],
    ],
  },
  {
    name: "reconciliation finished",
    tree: [
      ...stopped,
      dir(`${L}/retired-${other}`),
      marker(`retired-${other}/active-${uuid}`),
    ],
    calls: [stop, [["prepare", b], ["join", b], ["leave"]]],
  },
  {
    name: "shell reserved",
    tree: [...stopping, dir(F), lock, shell("cmd-1")],
    calls: [
      [["wait"]],
      [["confirm"]],
      [["prepare", b]],
      [["fresh"], ["notice"], ["observe"], ["confirm"]],
    ],
  },
  {
    name: "shell history",
    tree: [...stopping, dir(F), lock, shell("cmd-1", "unresolved-")],
    calls: [stop, [["fresh"], ["notice"]]],
  },
  {
    name: "shell archive would overwrite",
    tree: [
      ...stopping,
      dir(F),
      lock,
      shell("cmd-1"),
      shell("cmd-1", "unresolved-"),
    ],
    calls: [[["fresh"], ["notice"], ["observe"]]],
  },
  {
    name: "directory open to others",
    tree: [dir(L, "755"), lifetime],
    calls: [
      [["observe"]],
      [["stop"]],
      [["join", a]],
      [["prepare", a]],
      [["confirm"]],
    ],
  },
  {
    name: "lock open to others",
    tree: [dir(L), file(`${L}/lifetime.lock`, "", "644"), marker("stopping")],
    calls: [
      [["join", a]],
      [["prepare", a]],
      [["confirm"]],
      [["wait"]],
      [["fresh"]],
    ],
  },
];

// ---- the receipt -----------------------------------------------------------

const R = "connector-verification-receipt.json";
const participant = `secure-mcp-main-${uuid}`;
const binding = {
  ownerId: "owner-desktop",
  sessionId: `secure-mcp-session-${uuid}`,
  taskId: `secure-mcp-task-${uuid}`,
  taskEpoch: 7,
  participantId: participant,
  turnId: `secure-mcp-turn-${uuid}`,
  generation: 7,
};
const value = {
  ...binding,
  schema: 1,
  challengeSha256: a,
  callIdSha256: b,
  workspaceId: "work <1>",
  operation: "workspace.list",
  entryCount: 2,
  truncated: false,
  recordedAt: time,
};
const written = (changes: object = {}) =>
  `${JSON.stringify({ ...value, ...changes }, null, 2)}\n`;
const stored = (text: string, mode = "600") => [file(R, text, mode)];
const check = (
  generation = "7",
  challenge = a,
  preparedAt = time,
  approved = "work <1>",
  expected = "",
): Call => ["check", generation, challenge, preparedAt, approved, expected];
const all = [[["read"]], [["confirm"], ["read"]], [["clear"], ["read"]]];

const receiptCases: Case[] = [
  { name: "absent", tree: [], calls: [...all, [["confirm", "not-a-uuid"]]] },
  {
    name: "recorded",
    tree: stored(written()),
    calls: [
      ...all,
      [check()],
      [check("8")],
      [check("6")],
      [check("7", b)],
      [check("7", a, "2026-12-01T10:00:00.001Z")],
      [check("7", a, "not a time")],
      [check("7", a, time, "other")],
      [check("7", a, time, "work <1>,other", "other")],
      [check("7", a, time, "work <1>", "work <1>")],
    ],
  },
  {
    name: "another participant",
    tree: stored(written({ participantId: "secure-mcp-main-other" })),
    calls: [[check()]],
  },
  {
    name: "epoch behind the generation",
    tree: stored(written({ taskEpoch: 6 })),
    calls: [[check()]],
  },
  { name: "half written", tree: stored(written().slice(0, 40)), calls: all },
  { name: "empty", tree: stored(""), calls: all },
  { name: "foreign field", tree: stored(written({ x: 1 })), calls: all },
  { name: "another schema", tree: stored(written({ schema: 2 })), calls: all },
  {
    name: "time in another spelling",
    tree: stored(written({ recordedAt: "2026-12-01T10:00:00Z" })),
    calls: [[["read"]]],
  },
  {
    name: "fractional count",
    tree: stored(written({ entryCount: 1.5 })),
    calls: [[["read"]]],
  },
  {
    name: "over the size bound",
    tree: stored(written() + " ".repeat(16 * 1024)),
    calls: all,
  },
  { name: "readable by others", tree: stored(written(), "644"), calls: all },
  {
    name: "a link",
    tree: [file("elsewhere", written()), link(R, "elsewhere")],
    calls: all,
  },
  { name: "a directory", tree: [dir(R)], calls: all },
];

// ---- the runner ------------------------------------------------------------

async function run(owner: Owner, cases: Case[]): Promise<Row[]> {
  const rows: Row[] = [];
  for (const each of cases) {
    const scripts: Script[] = [];
    for (const calls of each.calls) {
      const root = await fs.realpath(
        await fs.mkdtemp(path.join(os.tmpdir(), "farol-mcp-golden-")),
      );
      roots.push(root);
      await materialize(root, each.tree);
      const call = owner(root);
      const answers: string[] = [];
      for (const one of calls) answers.push(await call(one));
      scripts.push({
        calls,
        answers,
        after: await snapshot(root, each.tree),
      });
    }
    rows.push({ name: each.name, tree: each.tree, scripts });
  }
  return rows;
}

describe.skipIf(!["darwin", "linux"].includes(process.platform))(
  "launch root golden rows",
  () => {
    it.each([
      ["fence", fence, fenceCases],
      ["lifecycle", lifecycle, lifecycleCases],
      ["receipt", receipt, receiptCases],
    ] as const)(
      "%s answers as recorded",
      async (name, owner, cases) => {
        const golden = new URL(
          `../integration/computer/testdata/${name}.json`,
          import.meta.url,
        );
        const rows = await run(owner, [...cases]);
        if (process.env["FAROL_GOLDEN"] === "write")
          await fs.writeFile(golden, `${JSON.stringify(rows, null, 2)}\n`);
        expect(rows).toEqual(JSON.parse(await fs.readFile(golden, "utf8")));
      },
      60_000,
    );
  },
);
