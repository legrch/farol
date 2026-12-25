import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import {
  lstat,
  mkdtemp,
  readdir,
  readFile,
  realpath,
  rm,
} from "node:fs/promises";
import type { RequestOptions } from "node:https";
import type { AddressInfo } from "node:net";
import { tmpdir } from "node:os";
import path from "node:path";
import { createServer, type Server } from "node:tls";
import { afterAll, afterEach, beforeAll, expect, it, vi } from "vitest";
import { z } from "zod";
import {
  GITHUB_RELEASE_REPOSITORY,
  GITHUB_RELEASES_API,
} from "../../src/modules/release/domain/github";
import { createGithubUpdateTransport } from "../../src/modules/release/infra/native/transport";

// Replays the language-neutral table of how an update request ends through the
// real HTTPS client. Every name resolves to a local TLS server; its certificate
// is made here and trusted only by the options this file adds to a request.
const local = vi.hoisted(() => ({
  ca: "",
  port: 0,
  // Called when the reader takes bytes of an answer.
  took: () => undefined as void,
}));
vi.mock("node:https", async (original) => {
  const actual = await original<typeof import("node:https")>();
  type Get = (
    url: string,
    options: RequestOptions,
    answered: Parameters<typeof actual.get>[2],
  ) => ReturnType<typeof actual.get>;
  const get: Get = (url, options, answered) =>
    actual.get(
      url,
      {
        ...options,
        ca: local.ca,
        port: local.port,
        lookup: (_name, asked, found) =>
          asked.all
            ? found(null, [{ address: "127.0.0.1", family: 4 }])
            : found(null, "127.0.0.1", 4),
      },
      (response) => {
        const read = response.read.bind(response);
        response.read = (size) => {
          const bytes: unknown = read(size);
          if (bytes !== null) local.took();
          return bytes;
        };
        answered?.(response);
      },
    );
  return { ...actual, get };
});

const Case = z.strictObject({
  name: z.string(),
  url: z.string(),
  limit: z.number(),
  replies: z.array(
    z.strictObject({
      status: z.number(),
      headers: z.array(z.tuple([z.string(), z.string()])),
      chunks: z.array(z.string()),
    }),
  ),
  asked: z.array(z.string()),
  end: z.union([
    z.strictObject({
      refusal: z.string(),
      reason: z.string(),
      retryAt: z.number().optional(),
    }),
    z.strictObject({
      finalUrl: z.string(),
      redirects: z.array(z.string()),
      text: z.string().optional(),
    }),
  ]),
  left: z.enum(["none", "empty", "whole"]).optional(),
});
const Table = z.strictObject({
  schema: z.literal("farol.release-transport-cases/1"),
  about: z.array(z.string()),
  now: z.number(),
  headers: z.record(z.string(), z.string()),
  cases: z.array(Case),
});
const files = `github.com/${GITHUB_RELEASE_REPOSITORY}/releases/download/v0.1.1`;
const table = Table.parse(
  JSON.parse(
    readFileSync(
      path.join(__dirname, "../fixtures/release-transport-cases.json"),
      "utf8",
    )
      .replaceAll("<page>", GITHUB_RELEASES_API)
      .replaceAll("<manifest>", `https://${files}/farol-release.json`)
      .replaceAll("<archive>", `https://${files}/archive.zip`)
      .replaceAll("<insecure>", `http://${files}/archive.zip`)
      .replaceAll("<product>", "Farol"),
  ),
);

let server: Server;
let replies: z.infer<typeof Case>["replies"] = [];
let asked: string[] = [];
let sent: Record<string, string>[] = [];

beforeAll(async () => {
  const folder = mkdtempSync(path.join(tmpdir(), "release-transport-"));
  const [key, certificate] = ["key.pem", "certificate.pem"].map((name) =>
    path.join(folder, name),
  ) as [string, string];
  const names = [
    "api.github.com",
    "github.com",
    "release-assets.githubusercontent.com",
  ];
  execFileSync(
    "openssl",
    [
      ...["req", "-x509", "-newkey", "ec", "-nodes", "-days", "2"],
      ...["-pkeyopt", "ec_paramgen_curve:prime256v1"],
      ...["-subj", "/CN=update fixture", "-keyout", key, "-out", certificate],
      ...["-addext", `subjectAltName=${names.map((n) => `DNS:${n}`).join()}`],
    ],
    { stdio: "pipe" },
  );
  local.ca = readFileSync(certificate, "utf8");
  server = createServer(
    { key: readFileSync(key), cert: local.ca },
    (socket) => {
      let head = "";
      socket.on("error", () => undefined);
      socket.on("data", (data) => {
        const complete = head.includes("\r\n\r\n");
        head += data.toString("latin1");
        if (complete || !head.includes("\r\n\r\n")) return;
        const [line, ...lines] = head.split("\r\n\r\n")[0]!.split("\r\n");
        const headers = Object.fromEntries(
          lines.map((entry) => {
            const colon = entry.indexOf(":");
            return [
              entry.slice(0, colon).toLowerCase(),
              entry.slice(colon + 2),
            ];
          }),
        );
        const { host, ...rest } = headers;
        asked.push(
          `https://${host!.replace(/:\d+$/u, "")}${line!.split(" ")[1]!}`,
        );
        sent.push(rest);
        const reply = replies.shift();
        if (!reply || reply.status === 0) {
          socket.destroy();
          return;
        }
        socket.write(
          [
            `HTTP/1.1 ${reply.status} Fixture`,
            ...reply.headers.map(([name, value]) => `${name}: ${value}`),
            "connection: close",
            "\r\n",
          ].join("\r\n"),
        );
        // A cut must reach a reader that already took the bytes before it: Node
        // drops what is still buffered, and the cut then reads as a lost request.
        local.took = () => void socket.end();
        for (const chunk of reply.chunks) socket.write(chunk);
        if (reply.chunks.length === 0) socket.end();
      });
    },
  );
  rmSync(folder, { recursive: true });
  await new Promise<void>((resolve) =>
    server.listen(0, "127.0.0.1", () => resolve()),
  );
  local.port = (server.address() as AddressInfo).port;
});
afterAll(() => new Promise<void>((resolve) => server.close(() => resolve())));

let root = "";
afterEach(async () => {
  vi.restoreAllMocks();
  await rm(root, { recursive: true, force: true });
});

async function leftIn(folder: string, whole: string) {
  let names: string[];
  try {
    names = await readdir(folder);
  } catch {
    return "none";
  }
  expect(names).toHaveLength(1);
  const file = path.join(folder, names[0]!);
  expect((await lstat(file)).mode & 0o777).toBe(0o600);
  const text = await readFile(file, "utf8");
  if (text === "") return "empty";
  expect(text).toBe(whole);
  return "whole";
}

it.each(table.cases)("$name", async (row) => {
  vi.spyOn(Date, "now").mockReturnValue(table.now);
  root = await realpath(await mkdtemp(path.join(tmpdir(), "release-stage-")));
  replies = [...row.replies];
  asked = [];
  sent = [];
  const transport = createGithubUpdateTransport({
    privateStateDirectory: root,
    verifyPackage: () => Promise.reject(new Error("no package here")),
  });
  const whole = row.replies.at(-1)?.chunks.join("") ?? "";
  if (row.left === undefined) {
    const got = await transport.fetchJson(row.url, row.limit);
    expect(got).toEqual(
      expectedEnd(row.end, (end) => ({
        value: JSON.parse(end.text!) as unknown,
      })),
    );
  } else {
    const got = await transport.download(row.url, row.limit);
    expect(got).toEqual(
      expectedEnd(row.end, () => ({
        handle: expect.stringContaining(path.join(root, "github-updates")),
        size: whole.length,
        sha256: createHash("sha256").update(whole).digest("hex"),
      })),
    );
    expect(await leftIn(path.join(root, "github-updates"), whole)).toBe(
      row.left,
    );
  }
  expect(asked).toEqual(row.asked);
  expect(replies).toEqual([]);
  for (const headers of sent) expect(headers).toEqual(table.headers);
});

type End = z.infer<typeof Case>["end"];
type Read = Extract<End, { finalUrl: string }>;
function expectedEnd(end: End, value: (end: Read) => object) {
  if ("refusal" in end) {
    const { refusal, ...rest } = end;
    return { ok: false, kind: refusal, certainty: "known", ...rest };
  }
  const { finalUrl, redirects } = end;
  return { ok: true, value: { ...value(end), finalUrl, redirects } };
}
