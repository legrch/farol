// A real update of a real package on a disposable hosted Mac. See
// docs/development/ci.md, "A real update on a hosted Mac".
//   node tests/e2e/real-update/journey.mjs probe
import { execFileSync } from "node:child_process";
import fs from "node:fs";
import path from "node:path";
import * as mac from "./mac.mjs";

const OLD = {
  tag: "v0.5.34",
  archiveSha256:
    "7784ba25ee6a16cdf9c1c733304d06ee364609e8eec52d0f63027b7912622d25",
};
const { say, until } = mac;

async function prepare() {
  const work = fs.mkdtempSync(
    path.join(process.env.RUNNER_TEMP, "real-update-"),
  );
  const tool = mac.windowTool(mac.buildWindowTool(work));
  say(`accessibility allowed: ${tool.trusted()}`);
  mac.recordGithub(work, OLD.tag);
  const old = path.join(work, OLD.tag);
  mac.downloadRelease(OLD.tag, old, OLD.archiveSha256);
  const releases = [mac.releaseOf(OLD.tag, old, false)];
  mac.publish(work, { releases });
  // The public command is `curl … install.sh | sh -s -- <version>`; this is the
  // same installer as that release's own tag holds it.
  const installer = path.join(work, "install-release.sh");
  fs.writeFileSync(
    installer,
    execFileSync("/usr/bin/git", [
      "show",
      `${OLD.tag}:scripts/install-release.sh`,
    ]),
  );
  say("installing with the public installer from the real GitHub");
  execFileSync("/bin/sh", [installer, OLD.tag.slice(1)], { stdio: "inherit" });
  mac.sayInstalled();
  mac.sayRecords();
  mac.trustOwnAuthority(work);
  await mac.becomeGithub(work);
  return { work, window: tool, releases, heard: mac.requests(work).length };
}

const askedForReleases = (work, from) =>
  mac
    .requests(work)
    .slice(from)
    .find(
      (event) =>
        event.host === "api.github.com" && event.agent === "Farol-Update/1",
    );

/** Installs the public release, opens it and hears it ask for releases. */
async function probe() {
  const { work, window, heard: before } = await prepare();
  let heard = before;
  const look = async (what, extra) => {
    mac.open(extra);
    await until("the desktop runs", 60, () => mac.desktop());
    await until("it has a window", 120, () =>
      /^windows [1-9]/u.test(window.tree()),
    );
    let asked = null;
    try {
      asked = await until(`${what}: a request for the releases`, 45, () =>
        askedForReleases(work, heard),
      );
    } catch (error) {
      say(error.message);
    }
    window.sayTree(what);
    mac.sayProcesses();
    heard = mac.sayRequests(work, heard);
    return asked;
  };
  if (!(await look("trust of the keychain alone"))) {
    await mac.quit(window);
    const authority = path.join(work, "ca.pem");
    mac.sessionVariable("NODE_EXTRA_CA_CERTS", authority);
    if (!(await look("with NODE_EXTRA_CA_CERTS of the session")))
      throw new Error("NO_REQUEST_REACHED_THE_LOCAL_GITHUB");
  }
  await window.menu("Check for Updates…");
  await mac.pause(8000);
  window.sayTree("the window of updates");
  heard = mac.sayRequests(work, heard);
  await mac.quit(window);
  mac.sayRecords();
}

const journeys = { probe };
const journey = journeys[process.argv[2]];
if (!journey) throw new Error("USAGE: journey.mjs probe");
mac.requireDisposableMac();
try {
  await journey();
  say("JOURNEY ENDED: everything it looks for was seen");
} catch (error) {
  say(`JOURNEY FAILED: ${error.message}`);
  try {
    mac.sayProcesses();
    mac.sayRecords();
  } catch (more) {
    say(`no more to read: ${more.message}`);
  }
  process.exitCode = 1;
}
// The server is another user's process and must not hold the step open.
process.exit();
