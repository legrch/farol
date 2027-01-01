import { generateKeyPairSync } from "node:crypto";
import { signArchive, signFeed } from "../../../tooling/sparkle-signature.mjs";

export const identifier = "io.github.legrch.farol.updatejourney";
// Sparkle names its installer jobs and caches after the bundle ID, so every
// case is an application of its own.
export const bundleId = (name) => identifier + "." + name;
export const cases = [
  "update",
  "savedfeed",
  "unconfirmed",
  "noframe",
  "nonzero",
  "killed",
  "early",
  "offline",
  "lower",
  "badarchive",
  "wrongkey",
  "unsignedfeed",
  "logout",
  "logoutplain",
  "ask",
  "restart",
];
// The cases in which the desktop reads the status and speaks up itself.
export const desktopCases = ["ask", "restart"];
export const stagedCases = new Set([
  ...desktopCases,
  "update",
  "savedfeed",
  "unconfirmed",
  "noframe",
  "nonzero",
  "killed",
  "logout",
]);
// The cases that replace the application.
export const installing = new Set([
  "update",
  "savedfeed",
  "logout",
  ...desktopCases,
]);
export const immediate = new Set(["early", "logoutplain"]);

export function offer(name, base, bytes, key) {
  const signingKey =
    name === "wrongkey" ? generateKeyPairSync("ed25519").privateKey : key;
  const signature = signArchive(bytes, signingKey);
  const archive = Buffer.from(bytes);
  if (name === "badarchive") archive[Math.floor(archive.length / 2)] ^= 1;
  const xml = `<?xml version="1.0" encoding="utf-8"?>
<rss version="2.0" xmlns:sparkle="http://www.andymatuschak.org/xml-namespaces/sparkle">
<channel><title>Farol</title>
<sparkle:bundleIdentifier>${bundleId(name)}</sparkle:bundleIdentifier>
<item><title>Farol 1.0.1</title><sparkle:version>${name === "lower" ? "99" : "101"}</sparkle:version>
<sparkle:shortVersionString>1.0.1</sparkle:shortVersionString>
<sparkle:minimumSystemVersion>14.0</sparkle:minimumSystemVersion>
<sparkle:hardwareRequirements>arm64</sparkle:hardwareRequirements>
<enclosure url="${base}/Farol.zip" type="application/octet-stream" length="${archive.length}" sparkle:edSignature="${signature}"/>
</item></channel></rss>
`;
  return { archive, feed: name === "unsignedfeed" ? xml : signFeed(xml, key) };
}

export function verdict(name, e) {
  const failures = [];
  const installs = installing.has(name);
  const logout = name === "logout" || name === "logoutplain";
  const killed = name === "killed";
  const expectedCode = name === "nonzero" ? 7 : 0;
  if (!e.verified) failures.push("codesign verification failed");
  if (e.version !== (installs ? "1.0.1/101" : "1.0.0/100"))
    failures.push("unexpected installed version");
  const restart = name === "restart";
  if (name === "ask" && (!e.asked || !(e.duration < 60000)))
    failures.push("missing early order or slow installation");
  if (desktopCases.includes(name) && !e.ready)
    failures.push("missing ready version");
  if (Boolean(e.restart) !== restart) failures.push("unexpected restart wish");
  if (
    e.starts.length !== (restart ? 2 : 1) ||
    e.starts[0] !== "1.0.0" ||
    (restart && e.starts[1] !== "1.0.1") ||
    e.running.length
  )
    failures.push("unexpected start or live process");
  if (
    killed
      ? e.code !== null || e.signal !== "SIGKILL" || !e.eof
      : e.code !== expectedCode || e.signal !== null
  )
    failures.push("unexpected exit");
  if (logout && !e.forwarded) failures.push("missing forwarded SIGTERM");
  const frame =
    killed || name === "noframe"
      ? null
      : name === "unconfirmed"
        ? "false"
        : "true";
  if (e.frame !== frame) failures.push("unexpected Quit frame");
  if ((logout || name === "early") && e.elapsed > 10000)
    failures.push("slow termination");
  if (e.staged !== stagedCases.has(name))
    failures.push("unexpected staging state");
  const check = !immediate.has(name) && name !== "offline";
  if (e.feed !== check) failures.push("unexpected feed request");
  if (
    e.archive !==
    (stagedCases.has(name) || name === "badarchive" || name === "wrongkey")
  )
    failures.push("unexpected archive request");
  if (name === "offline") {
    if (
      !/domain=SUSparkleErrorDomain code=2001 .*cause=NSURLErrorDomain:-1004\b/u.test(
        e.errors,
      )
    )
      failures.push("missing connection failure");
  } else if (name === "unsignedfeed") {
    if (!/domain=SUSparkleErrorDomain code=1000\b/u.test(e.errors))
      failures.push("missing feed rejection");
  } else if (name === "badarchive" || name === "wrongkey") {
    // The installer wraps the failed signature check in its general error.
    if (!/ cause=SUSparkleErrorDomain:3002\b/u.test(e.errors))
      failures.push("missing archive rejection");
  } else if (e.errors) failures.push("unexpected updater diagnostic");
  return failures;
}
