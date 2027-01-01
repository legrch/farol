import { generateKeyPairSync, verify } from "node:crypto";
import { expect, test } from "vitest";
import { verifyFeed } from "../../tooling/sparkle-signature.mjs";
import { bundleId, cases, offer, verdict } from "../native/update/cases.mjs";

const { privateKey, publicKey } = generateKeyPairSync("ed25519");
const base = "http://127.0.0.1:1234";

test.each(["update", "lower", "unsignedfeed", "badarchive", "wrongkey"])(
  "%s offers the intended feed and archive",
  (name) => {
    const bytes = Buffer.from("original zip bytes");
    const { feed, archive } = offer(name, base, bytes, privateKey);
    expect(verifyFeed(feed, publicKey)).toBe(name !== "unsignedfeed");
    expect(feed).toContain(
      `<sparkle:bundleIdentifier>${bundleId(name)}</sparkle:bundleIdentifier>`,
    );
    expect(feed).toContain(
      `<sparkle:version>${name === "lower" ? "99" : "101"}</sparkle:version>`,
    );
    expect(feed).toContain(`url="${base}/Farol.zip"`);
    const signature = Buffer.from(
      feed.match(/sparkle:edSignature="([^"]+)"/u)[1],
      "base64",
    );
    expect(verify(null, archive, publicKey, signature)).toBe(
      !["badarchive", "wrongkey"].includes(name),
    );
    expect(verify(null, bytes, publicKey, signature)).toBe(name !== "wrongkey");
  },
);

test.each(cases)(
  "%s needs an intact signed app and the expected termination",
  (name) => {
    const desktop = ["ask", "restart"].includes(name);
    const restart = name === "restart";
    const installed =
      desktop || ["update", "savedfeed", "logout"].includes(name);
    const staged = [
      "ask",
      "restart",
      "update",
      "savedfeed",
      "unconfirmed",
      "noframe",
      "nonzero",
      "killed",
      "logout",
    ].includes(name);
    const error = {
      unsignedfeed: "1000",
      wrongkey: "4005 cause=SUSparkleErrorDomain:3002",
      badarchive: "4005 cause=SUSparkleErrorDomain:3002",
      offline: "2001 cause=NSURLErrorDomain:-1004",
    }[name];
    const evidence = {
      starts: restart ? ["1.0.0", "1.0.1"] : ["1.0.0"],
      asked: name === "ask",
      ready: desktop,
      restart,
      duration: 5000,
      running: [],
      verified: true,
      version: installed ? "1.0.1/101" : "1.0.0/100",
      staged,
      code: name === "killed" ? null : name === "nonzero" ? 7 : 0,
      signal: name === "killed" ? "SIGKILL" : null,
      eof: name === "killed",
      forwarded: name.startsWith("logout"),
      frame: ["killed", "noframe"].includes(name)
        ? null
        : name === "unconfirmed"
          ? "false"
          : "true",
      elapsed: 250,
      feed: !["early", "logoutplain", "offline"].includes(name),
      archive: staged || ["badarchive", "wrongkey"].includes(name),
      errors: error ? `domain=SUSparkleErrorDomain code=${error}` : "",
    };
    expect(verdict(name, evidence)).toEqual([]);
    for (const changed of [
      { verified: false },
      { restart: !restart },
      { starts: ["1.0.0", ...(restart ? [] : ["1.0.1"])] },
      { starts: ["1.0.0", "1.0.1", "1.0.1"] },
      ...(desktop ? [{ ready: false }] : []),
      ...(name === "ask" ? [{ asked: false }, { duration: 60000 }] : []),
      { version: installed ? "1.0.0/100" : "1.0.1/101" },
      { staged: !staged },
      { code: 42 },
      { frame: "invalid" },
      { running: [123] },
    ]) {
      expect(verdict(name, { ...evidence, ...changed })).not.toEqual([]);
    }
    if (error)
      expect(verdict(name, { ...evidence, errors: "" })).not.toEqual([]);
    if (evidence.forwarded) {
      expect(verdict(name, { ...evidence, forwarded: false })).not.toEqual([]);
      expect(verdict(name, { ...evidence, elapsed: 10001 })).not.toEqual([]);
    }
  },
);
