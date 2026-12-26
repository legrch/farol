import { createHash } from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import {
  INNER_COMPONENTS,
  OUTER_COMPONENT,
} from "../../tooling/signing-policy.mjs";

// A scripted stand-in for Apple's tools: it keeps a "signature" at the end of a
// program and a seal beside it, so that a changed byte breaks both. It proves
// the order and the refusals of the signing stage, and nothing about a real
// certificate, codesign, the notary service or Gatekeeper.
const MARK = "\n#scripted-signature#";
const TICKET = "Contents/CodeResources";
// What Go's test of the package claims too.
export const SUBMISSION = JSON.parse(
  fs.readFileSync(
    new URL("../fixtures/release-signed-cases.json", import.meta.url),
    "utf8",
  ),
).submission;
const sha256 = (bytes) => createHash("sha256").update(bytes).digest("hex");
const ok = (stdout = "", stderr = "") => ({ status: 0, stdout, stderr });
const bad = (stderr) => ({ status: 1, stdout: "", stderr });

function placeOf(target) {
  if (!fs.statSync(target).isDirectory())
    return { executable: target, seal: null };
  const component = INNER_COMPONENTS.filter(
    (entry) => entry.path !== entry.executable,
  ).find((entry) => target.endsWith(`/${entry.path}`));
  const executable = component
    ? target.slice(0, -component.path.length) + component.executable
    : path.join(target, OUTER_COMPONENT.executable);
  const directory = path.dirname(executable);
  return {
    executable,
    seal: path.join(
      path.basename(directory) === "MacOS"
        ? path.dirname(directory)
        : directory,
      "_CodeSignature/CodeResources",
    ),
  };
}
function split(file) {
  const bytes = fs.readFileSync(file);
  const at = bytes.indexOf(MARK);
  return at === -1
    ? { code: bytes, signature: null }
    : {
        code: bytes.subarray(0, at),
        signature: JSON.parse(bytes.subarray(at + MARK.length).toString()),
      };
}
function sealOf(target, { executable, seal }) {
  const lines = [];
  const visit = (directory) => {
    for (const entry of fs
      .readdirSync(directory, { withFileTypes: true })
      .sort((left, right) => (left.name < right.name ? -1 : 1))) {
      const file = path.join(directory, entry.name);
      if (
        [executable, seal, path.join(target, TICKET)].includes(file) ||
        entry.isSymbolicLink()
      )
        continue;
      if (entry.isDirectory()) visit(file);
      else
        lines.push(
          `${path.relative(target, file)} ${sha256(fs.readFileSync(file))}`,
        );
    }
  };
  visit(target);
  return lines.join("\n");
}
// codesign's own spelling of a requirement.
const spelled = (requirement) =>
  requirement
    .replaceAll("6.2.6]", "6.2.6] /* exists */")
    .replaceAll("6.1.13]", "6.1.13] /* exists */")
    .replace(/= "([A-Z0-9]+)"$/u, "= $1");

/**
 * `faults`: sign(facts, target) changes what a signature says, before(call) and
 * after(call)
 * runs behind every call, notary is the list of answers to `info`, and
 * submission is how the notary spells its answer, and unanswered(tool, arguments) names a failure of the call itself.
 */
export function scriptedSigner(faults = {}) {
  const calls = [];
  const id = faults.submission ?? SUBMISSION;
  const statuses = [...(faults.notary ?? ["Accepted"])];
  function sign(arguments_) {
    const target = arguments_.at(-1);
    const value = (name) => arguments_[arguments_.indexOf(name) + 1];
    const entitlements = arguments_.includes("--entitlements")
      ? fs.readFileSync(value("--entitlements"), "utf8")
      : "";
    const facts = {
      identifier: value("--identifier"),
      team: /\(([A-Z0-9]{10})\)$/u.exec(value("--sign"))[1],
      flags: value("--options"),
      timestamp: arguments_.includes("--timestamp"),
      requirement: arguments_
        .find((argument) => argument.startsWith("-r="))
        .slice("-r=designated => ".length),
      entitlements,
      ...faults.sign?.(target),
    };
    if (faults.sign?.(target) === null) return ok();
    const place = placeOf(target);
    const { code } = split(place.executable);
    if (place.seal) {
      fs.mkdirSync(path.dirname(place.seal), { recursive: true });
      fs.writeFileSync(place.seal, sealOf(target, place));
      facts.seal = sha256(fs.readFileSync(place.seal));
    }
    facts.code = sha256(code);
    const { mode } = fs.statSync(place.executable);
    fs.chmodSync(place.executable, 0o700);
    fs.writeFileSync(
      place.executable,
      Buffer.concat([code, Buffer.from(MARK + JSON.stringify(facts))]),
    );
    fs.chmodSync(place.executable, mode & 0o777);
    return ok();
  }
  function codesign(arguments_) {
    if (arguments_.includes("--sign")) return sign(arguments_);
    const target = arguments_.at(-1);
    const place = placeOf(target);
    const { code, signature } = split(place.executable);
    if (!signature) return bad(`${target}: code object is not signed at all`);
    if (arguments_.includes("--verify")) {
      const asked = arguments_.find((argument) => argument.startsWith("-R="));
      return signature.code === sha256(code) &&
        asked === `-R=${signature.requirement}` &&
        (!place.seal ||
          (signature.seal === sha256(fs.readFileSync(place.seal)) &&
            sealOf(target, place) === fs.readFileSync(place.seal, "utf8")))
        ? ok()
        : bad(`${target}: a sealed resource is missing or invalid`);
    }
    if (arguments_.includes("--entitlements"))
      return ok(signature.entitlements);
    if (arguments_.includes("-r-"))
      return ok(`designated => ${spelled(signature.requirement)}\n`);
    return ok(
      "",
      [
        `Identifier=${signature.identifier}`,
        `CodeDirectory v=20500 size=1 flags=0x10000(${signature.flags}) hashes=1+7`,
        ...(signature.adhoc ? ["Signature=adhoc"] : ["Signature size=9000"]),
        ...(signature.timestamp ? ["Timestamp=26 Dec 2026 at 10:00:00"] : []),
        `TeamIdentifier=${signature.team}`,
        "",
      ].join("\n"),
    );
  }
  function notarytool([verb]) {
    if (verb === "submit") return faults.submit ?? ok(JSON.stringify({ id }));
    if (verb === "wait") return ok();
    const status = statuses.length > 1 ? statuses.shift() : statuses[0];
    return status === null
      ? bad("no network")
      : ok(JSON.stringify({ id, status }));
  }
  function run(tool, arguments_) {
    calls.push([tool, ...arguments_]);
    faults.before?.(tool, arguments_);
    let answer;
    const failure = faults.unanswered?.(tool, arguments_);
    if (failure) answer = { status: null, failure, stdout: "", stderr: "" };
    else if (tool === "codesign") answer = codesign(arguments_);
    else if (tool === "notarytool") answer = notarytool(arguments_);
    else if (tool === "ditto") {
      fs.writeFileSync(arguments_.at(-1), "archive");
      answer = ok();
    } else if (arguments_[0] === "validate") answer = ok();
    else if (faults.staple) answer = faults.staple;
    else {
      fs.writeFileSync(path.join(arguments_[1], TICKET), "ticket");
      answer = ok();
    }
    faults.after?.(tool, arguments_);
    return answer;
  }
  return {
    run,
    calls,
    count: (tool, verb) =>
      calls.filter(([name, first]) => name === tool && first === verb).length,
    signed: () =>
      calls
        .filter(([tool, first]) => tool === "codesign" && first === "--force")
        .map((call) => call.at(-1)),
  };
}
