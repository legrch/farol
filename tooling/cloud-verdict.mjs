// The verdict of one cloud shard, and the join of N of them. Node built-ins only:
// the launcher takes this file from main and runs it with whatever Node the
// container has, also when the preparation failed.
//
//   node tooling/cloud-verdict.mjs payloads --sha <40-hex> --ref <branch> [--shards N] [--run <id>]
//   node tooling/cloud-verdict.mjs join --sha <40-hex> [--shards N] <file>...
//   node tooling/cloud-verdict.mjs judge --sha .. --shard K/N --run .. --evidence <json>
//       --log <file> --exit <status> --seconds <n> --changed 0|1
import { randomBytes } from "node:crypto";
import fs from "node:fs";
import { pathToFileURL } from "node:url";

export const verdictLimit = 1000;
const defaultShards = 4;
const maximumShards = 8;
const shaName = /^[0-9a-f]{40}$/u;
const runName = /^[A-Za-z0-9][A-Za-z0-9._-]{0,39}$/u;
const refName = /^(?!.*(?:\.\.|\/\/))[A-Za-z0-9][A-Za-z0-9._/-]{0,199}$/u;
const header =
  /^SHARD ([1-8])\/([1-8]) (PASS|FAIL) (\d{1,4}) sha=([0-9a-f]{12}|none) run=([A-Za-z0-9._-]{1,40})(?: plan=([0-9a-f]{16}))?(?: items=(\d{1,5})\+(\d{1,5})\+(\d{1,5}))?$/u;

// The only free text that leaves the container: home paths, addresses and
// anything shaped like a credential are cut out of it.
export function redact(text) {
  return String(text)
    .replace(/[\p{Cc}]+/gu, " ")
    .replace(/(:\/\/)[^/\s@]+@/gu, "$1<redacted>@")
    .replace(/[\w.+-]+@[\w-]+(?:\.[\w-]+)+/gu, "<email>")
    .replace(/(?<![\w.-])(?:\/(?:home|Users)\/[^/\s:]+|\/root\b)/gu, "~")
    .replace(/eyJ[\w-]{6,}\.[\w-]+\.[\w-]+/gu, "<redacted>")
    .replace(
      /\b(?:gh[pousr]_|github_pat_|sk-|xox[abprs]-|AKIA|AIza)[A-Za-z0-9_-]{8,}/gu,
      "<redacted>",
    )
    .replace(/\b(Bearer|Basic) +[A-Za-z0-9._~+/=-]{8,}/gu, "$1 <redacted>")
    .replace(
      /((?:token|secret|password|passwd|api[_-]?key|authorization)["']?\s*[=:]\s*["']?)(?!<)[^\s"',]{6,}/giu,
      "$1<redacted>",
    )
    .replace(/(?=[A-Za-z+=]*\d)[A-Za-z0-9+=]{32,}/gu, "<redacted>");
}

const clip = (text, length) =>
  text.length > length ? text.slice(0, length - 1) + "~" : text;

export function formatVerdict({
  shard,
  status,
  minutes,
  sha,
  run,
  plan,
  items,
  steps = [],
  failures = [],
  timings = [],
}) {
  const lines = [
    `SHARD ${shard} ${status} ${minutes} sha=${sha.slice(0, 12)} run=${run}` +
      (plan ? ` plan=${plan}` : "") +
      (items ? ` items=${items.join("+")}` : ""),
  ];
  if (status !== "PASS") {
    lines.push(clip("failed: " + redact(steps.join(", ") || "unknown"), 200));
    for (const { where, test } of failures.slice(0, 5))
      lines.push(clip(`- ${redact(where)}: ${redact(test)}`, 130));
    if (failures.length > 5) lines.push(`(+${failures.length - 5} more)`);
  }
  // What is left of the message carries the slowest items, for the weights.
  let times = "";
  const room = verdictLimit - lines.join("\n").length - "\ntimes:".length;
  for (const [name, seconds] of timings) {
    const entry = ` ${redact(name)}=${Math.round(seconds)}`;
    if (times.length + entry.length > room) break;
    times += entry;
  }
  if (times) lines.push("times:" + times);
  return clip(lines.join("\n"), verdictLimit);
}

function readBounded(file, limit) {
  try {
    if (fs.statSync(file).size > limit) return "";
    return fs.readFileSync(file, "utf8");
  } catch {
    return "";
  }
}

const list = (value) => (Array.isArray(value) ? value : []);

// The three parts of an assignment and the name each fails under.
const kinds = [
  ["gates", (id) => id],
  ["packages", () => "go-packages"],
  ["files", () => "test-files"],
];

// The record must hold one PASS or FAIL for each assigned item and nothing else.
// The assignment is the tested commit's own, so this cannot tell that it is the
// whole share of the gate; it refuses one with a kind of work missing.
function reckon(evidence) {
  const assigned = kinds.map(([kind]) => list(evidence.assigned?.[kind]));
  const wanted = assigned.flat();
  const statuses = new Map();
  for (const one of list(evidence.results))
    statuses.set(one?.id, [...(statuses.get(one?.id) ?? []), one?.status]);
  const problems = [];
  if (assigned.some((ids) => !ids.length)) problems.push("empty-assignment");
  const known = new Set(wanted);
  if (
    known.size !== wanted.length ||
    [...statuses].some(
      ([id, found]) =>
        !known.has(id) ||
        found.length !== 1 ||
        !["PASS", "FAIL"].includes(found[0]),
    )
  )
    problems.push("results-mismatch");
  const red = kinds.flatMap(([, name], index) =>
    assigned[index]
      .filter((id) => statuses.get(id)?.join() !== "PASS")
      .map((id) => String(name(id))),
  );
  if (!red.length && list(evidence.failures).length)
    problems.push("failures-listed");
  return {
    items: assigned.map((ids) => ids.length),
    steps: [...new Set([...red, ...problems])],
  };
}

// Missing, cut or timed-out evidence is a failure: PASS needs a finished run, a
// PASS record for every assigned item and an unchanged checkout.
export function judge({
  sha,
  shard,
  run,
  evidence,
  log = "",
  exit,
  seconds,
  changed,
}) {
  const [index, count] = shard.split("/").map(Number);
  const own =
    evidence?.schema === "farol-cloud-shard/1" &&
    evidence.sha === sha &&
    evidence.shard === index &&
    evidence.shards === count &&
    /^[0-9a-f]{16}$/u.test(evidence.plan ?? "");
  const found = own ? reckon(evidence) : { steps: [] };
  const steps = found.steps;
  if (!own) {
    const stopped = [
      ...log.matchAll(/^cloud-prepare: stopped at ([a-z0-9-]{1,40})$/gmu),
    ].at(-1)?.[1];
    steps.push(stopped ? "prepare-" + stopped : "no-evidence");
  } else if (evidence.complete !== true) steps.push("incomplete");
  if (exit === 124 || exit === 137) steps.push("timeout");
  else if (exit !== 0 && !steps.length) steps.push("exit-" + exit);
  if (changed) steps.push("changed-source");
  return formatVerdict({
    shard,
    status: steps.length ? "FAIL" : "PASS",
    minutes: Math.ceil(seconds / 60),
    sha,
    run,
    plan: own ? evidence.plan : undefined,
    items: found.items,
    steps,
    failures: own
      ? list(evidence.failures).filter((one) => one?.where && one.test)
      : [],
    timings: own
      ? list(evidence.timings).filter(
          (one) => Array.isArray(one) && Number.isFinite(one[1]),
        )
      : [],
  });
}

// Every line that starts with SHARD is a verdict or a broken one: a launcher
// refusal or a cut line must fail the join even beside passing verdicts.
function parseVerdicts(text) {
  const verdicts = [];
  const broken = [];
  let current;
  for (const raw of text.split("\n")) {
    const line = raw.trim();
    const match = header.exec(line);
    if (match) {
      const [, shard, shards, status, minutes, sha, run, plan, ...items] =
        match;
      current = {
        shard: Number(shard),
        shards: Number(shards),
        status,
        minutes: Number(minutes),
        sha,
        run,
        plan,
        items: items[0] === undefined ? undefined : items.map(Number),
        body: [],
        times: [],
      };
      verdicts.push(current);
    } else if (line.startsWith("SHARD")) {
      broken.push(clip(redact(line), 160));
      current = undefined;
    } else if (current && /^(?:failed: |- |\(\+)/u.test(line))
      current.body.push(line);
    else if (current && line.startsWith("times: "))
      current.times.push(...line.slice(7).split(" "));
  }
  return { verdicts, broken };
}

function shardCount(value) {
  const count = Number(value ?? defaultShards);
  if (!Number.isInteger(count) || count < 1 || count > maximumShards)
    throw Error("CLOUD_SHARD_COUNT_INVALID");
  return count;
}

/** PASS only when each of the shards passed on one commit, run and plan. */
export function joinVerdicts({ sha, shards, texts }) {
  if (!shaName.test(sha ?? "")) throw Error("CLOUD_SHA_INVALID");
  const count = shardCount(shards);
  const parsed = texts.map(parseVerdicts);
  const verdicts = parsed.flatMap((one) => one.verdicts);
  const refusals = parsed
    .flatMap((one) => one.broken)
    .map((line) => `not a verdict: "${line}"`);
  for (let shard = 1; shard <= count; shard++) {
    const found = verdicts.filter((one) => one.shard === shard).length;
    if (found === 0) refusals.push(`shard ${shard}/${count} is missing`);
    if (found > 1) refusals.push(`shard ${shard}/${count} reported twice`);
  }
  for (const one of verdicts) {
    const name = `shard ${one.shard}/${one.shards}`;
    if (one.shards !== count) refusals.push(`${name} is from another split`);
    if (one.sha !== sha.slice(0, 12))
      refusals.push(`${name} ran another commit`);
    if (one.status !== "PASS") refusals.push(`${name} failed`);
    else if (!one.plan) refusals.push(`${name} has no plan digest`);
    else if (!one.items?.every((found) => found > 0))
      refusals.push(`${name} has no item counts`);
  }
  if (new Set(verdicts.map((one) => one.run)).size > 1)
    refusals.push("the shards are from different runs");
  if (new Set(verdicts.map((one) => one.plan).filter(Boolean)).size > 1)
    refusals.push("the shards followed different plans");
  const ok = refusals.length === 0;
  const first = verdicts[0];
  const lines = [
    ok
      ? `PASS ${count}/${count} sha=${sha.slice(0, 12)} run=${first.run} plan=${first.plan}`
      : `FAIL sha=${sha.slice(0, 12)}: ${refusals.join("; ")}`,
  ];
  for (const one of verdicts.sort((a, b) => a.shard - b.shard))
    lines.push(
      `shard ${one.shard}/${one.shards} ${one.status} ${one.minutes} min` +
        (one.items ? ` items=${one.items.join("+")}` : ""),
      ...one.body,
    );
  const [gates, packages, files] = [0, 1, 2].map((kind) =>
    verdicts.reduce((sum, one) => sum + (one.items?.[kind] ?? 0), 0),
  );
  lines.push(`items: gates=${gates} packages=${packages} files=${files}`);
  const times = verdicts
    .flatMap((one) => one.times)
    .map((entry) => entry.split("="))
    .filter((entry) => entry.length === 2)
    .sort((a, b) => Number(b[1]) - Number(a[1]));
  if (times.length)
    lines.push(
      "seconds, for tooling/cloud-shards.mjs:",
      ...times.map(([name, seconds]) => `  ${seconds} ${name}`),
    );
  return { ok, refusals, text: lines.join("\n") };
}

/** The fire texts of one run, one line per shard. */
export function payloads({
  sha,
  ref,
  shards,
  run = "r" + randomBytes(5).toString("hex"),
}) {
  if (!shaName.test(sha ?? "")) throw Error("CLOUD_SHA_INVALID");
  if (!refName.test(ref ?? "")) throw Error("CLOUD_REF_INVALID");
  if (!runName.test(run)) throw Error("CLOUD_RUN_INVALID");
  const count = shardCount(shards);
  return Array.from(
    { length: count },
    (_, index) =>
      `TARGET_SHA=${sha} TARGET_REF=${ref} SHARD=${index + 1}/${count} RUN=${run}`,
  );
}

function options(args, names) {
  const found = {};
  const rest = [];
  for (let index = 0; index < args.length; index++) {
    const name = args[index].startsWith("--") ? args[index].slice(2) : null;
    if (name === null) rest.push(args[index]);
    else if (names.includes(name) && !(name in found))
      found[name] = args[++index];
    else throw Error("CLOUD_ARGUMENT_INVALID:" + args[index]);
  }
  return [found, rest];
}

export function main([command, ...args], write = (text) => console.log(text)) {
  if (command === "payloads") {
    const [found, rest] = options(args, ["sha", "ref", "shards", "run"]);
    if (rest.length) throw Error("CLOUD_ARGUMENT_INVALID:" + rest[0]);
    write(payloads(found).join("\n"));
    return 0;
  }
  if (command === "join") {
    const [found, files] = options(args, ["sha", "shards"]);
    const joined = joinVerdicts({
      ...found,
      texts: files.map((file) => fs.readFileSync(file, "utf8")),
    });
    write(joined.text);
    return joined.ok ? 0 : 1;
  }
  if (command === "judge") {
    const [found] = options(args, [
      "sha",
      "shard",
      "run",
      "evidence",
      "log",
      "exit",
      "seconds",
      "changed",
    ]);
    let evidence = null;
    try {
      evidence = JSON.parse(readBounded(found.evidence, 4 * 1024 * 1024));
    } catch {
      // Absent or cut evidence is judged as a failure.
    }
    write(
      judge({
        ...found,
        evidence,
        log: readBounded(found.log, 16 * 1024 * 1024),
        exit: Number(found.exit),
        seconds: Number(found.seconds),
        changed: found.changed !== "0",
      }),
    );
    return 0;
  }
  throw Error("CLOUD_COMMAND_INVALID");
}

// The launcher runs a copy below a temporary directory, which may be a link.
const entry = process.argv[1] ? fs.realpathSync(process.argv[1]) : "";
if (import.meta.url === pathToFileURL(entry).href) {
  try {
    process.exitCode = main(process.argv.slice(2));
  } catch (error) {
    console.error(error.message);
    process.exitCode = 2;
  }
}
