// What GitHub answers to an updater, made from its real answers: the release
// list and the headers are recorded from GitHub first, and the releases that
// exist only on this machine are added in the shape of the newest real one.
export const API_HOST = "api.github.com";
export const SITE_HOST = "github.com";
export const ASSET_HOST = "release-assets.githubusercontent.com";
export const HOSTS = [API_HOST, SITE_HOST, ASSET_HOST];
const REPOSITORY = "legrch/farol";
const LIST_PATH = `/repos/${REPOSITORY}/releases`;
const DOWNLOADS = `/${REPOSITORY}/releases/download/`;
const ASSET_PATH = "/github-production-release-asset/";
const PAGE = 100;

// They describe one transfer, so a recorded value would be false here.
const OF_ONE_TRANSFER = new Set([
  "accept-ranges",
  "age",
  "connection",
  "content-encoding",
  "content-length",
  "content-range",
  "date",
  "etag",
  "last-modified",
  "location",
  "set-cookie",
  "transfer-encoding",
]);

/** The header block of `curl --dump-header`, last answer only. */
export function recordedHeaders(dump) {
  const last = dump
    .split(/\r?\n\r?\n/u)
    .filter((block) => block.trim())
    .at(-1);
  const headers = {};
  for (const line of (last ?? "").split(/\r?\n/u).slice(1)) {
    const at = line.indexOf(":");
    if (at < 1) continue;
    const name = line.slice(0, at).toLowerCase();
    if (!OF_ONE_TRANSFER.has(name)) headers[name] = line.slice(at + 1).trim();
  }
  return headers;
}

const downloadUrl = (tag, name) =>
  `https://${SITE_HOST}${DOWNLOADS}${tag}/${name}`;

/** One release of this machine as GitHub lists it. */
function entry(shape, id, { tag, notes, files }) {
  const asset = shape.assets[0];
  return {
    ...shape,
    id,
    url: `https://${API_HOST}${LIST_PATH}/${id}`,
    html_url: `https://${SITE_HOST}/${REPOSITORY}/releases/tag/${tag}`,
    tag_name: tag,
    name: `Farol ${tag}`,
    draft: false,
    prerelease: false,
    body: notes ?? "",
    assets: files.map((file, index) => ({
      ...asset,
      id: id * 10 + index,
      url: `https://${API_HOST}${LIST_PATH}/assets/${id * 10 + index}`,
      name: file.name,
      size: file.size,
      digest: `sha256:${file.sha256}`,
      state: "uploaded",
      browser_download_url: downloadUrl(tag, file.name),
    })),
  };
}

/** The real list with the listed releases of this machine before it. */
export function releaseList(real, releases) {
  const shape = real[0];
  if (!shape?.assets?.length) throw new Error("REAL_RELEASE_LIST_REQUIRED");
  const known = new Set(real.map((release) => release.tag_name));
  const highest = Math.max(...real.map((release) => release.id));
  return [
    ...releases
      .filter((release) => release.listed)
      .map((release, index) => {
        if (known.has(release.tag)) throw new Error("RELEASE_ALREADY_PUBLIC");
        return entry(shape, highest + 1 + index, release);
      })
      .reverse(),
    ...real,
  ];
}

const json = (value) => Buffer.from(JSON.stringify(value));

/**
 * The answer to one request: a status, headers and either bytes or a file.
 * Anything an updater has no reason to ask for is 404.
 */
export function answer({ host, method, url }, { recorded, releases }) {
  const missing = {
    status: 404,
    headers: { "content-type": "application/json; charset=utf-8" },
    body: json({ message: "Not Found", status: "404" }),
  };
  if (method !== "GET") return missing;
  const asked = new URL(url, `https://${host}`);
  const file = (tag, name) =>
    releases
      .find((release) => release.tag === tag)
      ?.files.find((candidate) => candidate.name === name);

  if (host === API_HOST && asked.pathname === LIST_PATH) {
    const page = Number(asked.searchParams.get("page") ?? "1");
    const list = releaseList(recorded.list, releases);
    return {
      status: 200,
      headers: recorded.api,
      body: json(list.slice((page - 1) * PAGE, page * PAGE)),
    };
  }
  if (host === SITE_HOST && asked.pathname.startsWith(DOWNLOADS)) {
    const [tag, name, ...rest] = asked.pathname
      .slice(DOWNLOADS.length)
      .split("/");
    if (rest.length || !file(tag, name)) return missing;
    const disposition = encodeURIComponent(`attachment; filename=${name}`);
    return {
      status: 302,
      headers: {
        ...recorded.site,
        location: `https://${ASSET_HOST}${ASSET_PATH}${tag}/${name}?sp=r&spr=https&response-content-disposition=${disposition}&response-content-type=application%2Foctet-stream`,
      },
      body: Buffer.alloc(0),
    };
  }
  if (host === ASSET_HOST && asked.pathname.startsWith(ASSET_PATH)) {
    const [tag, name, ...rest] = asked.pathname
      .slice(ASSET_PATH.length)
      .split("/");
    const found = rest.length ? undefined : file(tag, name);
    if (found)
      return {
        status: 200,
        headers: { ...recorded.asset, "content-length": String(found.size) },
        file: found,
      };
  }
  return missing;
}
