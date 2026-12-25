// GitHub as this machine has it for the desktop, which only looks up the release
// that it is itself: a folder of answers, one file for each URL. The engine reads
// the same folder (pkg/trace), and every request of both is written down.
import { appendFileSync, existsSync, readFileSync } from "node:fs";
import path from "node:path";
import { Readable } from "node:stream";

import { deskRoot } from "./root";
import { step } from "./steps";

const root = deskRoot(__dirname);
export const releaseFile = (url: string) => encodeURIComponent(url);

export function get(
  url: string,
  _options: unknown,
  answer: (response: Readable) => void,
) {
  const name = url.slice(url.lastIndexOf("/") + 1);
  step(`request ${name}`);
  appendFileSync(path.join(root, "requests"), `${url}\n`);
  const file = path.join(root, "github", releaseFile(url));
  const found = existsSync(file);
  const bytes = found ? readFileSync(file) : Buffer.from("{}");
  const body = Object.assign(Readable.from([bytes]), {
    statusCode: found ? 200 : 404,
    headers: { "content-length": String(bytes.length) },
    complete: true,
    setTimeout: () => undefined,
  });
  setImmediate(() => answer(body));
  return {
    setTimeout: () => undefined,
    once: () => undefined,
    destroy: () => undefined,
  };
}
