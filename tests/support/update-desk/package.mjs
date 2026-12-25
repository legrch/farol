// The package verifier of a slot, without the macOS tools: it measures the
// extracted app the way the manifest of a release names it.
import fs from "node:fs/promises";
import path from "node:path";

import { treeDigest } from "../../../tooling/artifact-digest.mjs";

const [, , , app, , , updateChannel] = process.argv;
const identity = JSON.parse(
  await fs.readFile(
    path.join(app, "Contents/Resources/app/build-identity.json"),
    "utf8",
  ),
);
process.stdout.write(
  JSON.stringify({
    product: identity.product,
    bundleId: identity.bundleId,
    version: identity.version,
    buildVersion: identity.buildVersion,
    buildId: identity.buildId,
    updateChannel,
    sourceCommit: identity.sourceCommit,
    sourceTreeDigest: identity.sourceTreeDigest,
    artifactSha256: await treeDigest(app),
    signing: "unsigned",
    notarized: false,
  }),
);
