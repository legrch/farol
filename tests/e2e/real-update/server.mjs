// The HTTPS side of github.mjs. It runs only on a disposable hosted Mac, whose
// hosts file and certificate trust send the updater here.
//   node server.mjs <folder>   (cert.pem, key.pem, recorded.json, state.json)
// state.json is read for every request, so a release can be published and the
// line can be made slow while an app runs. One JSON line is printed per event.
import fs from "node:fs";
import https from "node:https";
import path from "node:path";
import { answer } from "./github.mjs";

const folder = process.argv[2];
const read = (name) => fs.readFileSync(path.join(folder, name));
const recorded = JSON.parse(read("recorded.json"));
const say = (event) =>
  console.log(JSON.stringify({ at: new Date().toISOString(), ...event }));
const pause = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

async function send(file, response, bytesPerSecond) {
  let sent = 0;
  const chunk = bytesPerSecond ? Math.ceil(bytesPerSecond / 10) : 1 << 20;
  const source = fs.createReadStream(file.path, { highWaterMark: chunk });
  for await (const part of source) {
    if (response.destroyed) break;
    if (!response.write(part))
      await Promise.race([
        new Promise((resolve) => response.once("drain", resolve)),
        new Promise((resolve) => response.once("close", resolve)),
      ]);
    sent += part.length;
    if (bytesPerSecond) await pause(100);
  }
  response.end();
  return sent;
}

const server = https.createServer(
  { cert: read("cert.pem"), key: read("key.pem") },
  (request, response) => {
    void (async () => {
      const host = request.headers.host ?? "";
      const state = JSON.parse(read("state.json"));
      const got = answer(
        { host, method: request.method, url: request.url },
        { recorded, releases: state.releases },
      );
      const about = {
        host,
        path: request.url.split("?")[0],
        query:
          host === "api.github.com" ? request.url.split("?")[1] : undefined,
        agent: request.headers["user-agent"],
        tls: request.socket.getProtocol(),
        status: got.status,
      };
      response.writeHead(got.status, {
        ...got.headers,
        "content-length": String(got.file ? got.file.size : got.body.length),
        connection: "close",
      });
      if (!got.file) {
        response.end(got.body);
        say({ event: "answered", ...about, bytes: got.body.length });
        return;
      }
      say({ event: "sending", ...about, bytes: got.file.size });
      const sent = await send(got.file, response, state.bytesPerSecond);
      say({
        event: sent === got.file.size ? "sent" : "cut",
        path: about.path,
        bytes: sent,
      });
    })().catch((error) => {
      say({ event: "failed", code: error.code ?? error.message });
      response.destroy();
    });
  },
);
// A client that does not trust this machine's authority ends here.
server.on("tlsClientError", (error) =>
  say({ event: "tls-refused", code: error.code ?? error.message }),
);
server.listen(443, "127.0.0.1", () => say({ event: "listening" }));
