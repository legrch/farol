// GitHub as this machine has it: a folder of answers, one file for each URL.
// Every request is written down.
import { appendFileSync, existsSync, readFileSync } from "node:fs";
import path from "node:path";
import { Readable } from "node:stream";

import { deskRoot } from "./root";
import { step } from "./steps";

const root = deskRoot(__dirname);
export const releaseFile = (url: string) => encodeURIComponent(url);

/** An archive comes in three pieces. The last is asked for when the second is
 * taken, so the first is in the file by the step before it. */
function* pieces(name: string, bytes: Buffer): Generator<Buffer, void> {
  if (!name.endsWith(".zip")) {
    yield bytes;
    return;
  }
  const third = Math.ceil(bytes.length / 3);
  yield bytes.subarray(0, third);
  yield bytes.subarray(third, 2 * third);
  step(`body ${name}`);
  yield bytes.subarray(2 * third);
}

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
  const body = Object.assign(Readable.from(pieces(name, bytes)), {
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
