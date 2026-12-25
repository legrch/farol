// The hosted portable tests in parts, each on a runner of its own. The split is
// derived from the selection itself: every file the whole `cloud` plan runs goes
// to one part, longest first onto the lightest, by the weights of
// tooling/cloud-shards.mjs. Nothing lists the files of a part, so a new test
// file is in one without an edit here.
import { defaultFileSeconds, fileSeconds } from "./cloud-shards.mjs";
import { planTests } from "./test-scope-plan.mjs";

export const portableParts = 3;

// Most groups run two files at a time, so one costs its part about half of its
// seconds. One that lasts minutes outlives what runs beside it and costs all of
// them. The renderer and mixed groups run one at a time, which this estimate
// leaves out: it is off by less than half a minute.
const aloneSeconds = 200;

const filesOf = (plan) => plan.suites.flatMap((suite) => suite.files);

/** The files of each part; names break ties, so every runner agrees. */
export function dividePortableFiles(
  files,
  parts = portableParts,
  seconds = fileSeconds,
) {
  const weight = (file) => {
    const own = seconds[file] ?? defaultFileSeconds;
    return own < aloneSeconds ? own / 2 : own;
  };
  const divided = Array.from({ length: parts }, () => ({
    seconds: 0,
    files: [],
  }));
  for (const file of [...files].sort(
    (a, b) => weight(b) - weight(a) || (a < b ? -1 : a > b ? 1 : 0),
  )) {
    const lightest = divided.reduce((best, part) =>
      part.seconds < best.seconds ? part : best,
    );
    lightest.seconds += weight(file);
    lightest.files.push(file);
  }
  return divided.map((part) => part.files.sort());
}

/** Refuses parts that do not run each file of the whole plan exactly once. */
export function assertEveryFileOnce(whole, plans) {
  const ran = plans.flatMap(filesOf).sort();
  if (JSON.stringify(ran) !== JSON.stringify(filesOf(whole).sort()))
    throw Error("TEST_PART_UNION");
}

/**
 * The plan of one part, `<number>/<parts>`. Every runner plans all parts and
 * checks their union before it runs its own.
 */
export function planPortablePart(files, part) {
  const match = /^([1-9])\/([1-9])$/u.exec(part);
  const number = Number(match?.[1]);
  if (Number(match?.[2]) !== portableParts || number > portableParts)
    throw Error("TEST_PART_INVALID:" + part);
  const whole = planTests("cloud", files);
  const plans = dividePortableFiles(filesOf(whole)).map((own) =>
    planTests("cloud", files, own),
  );
  assertEveryFileOnce(whole, plans);
  return { ...plans[number - 1], part };
}
