// The Computer MCP process as the package bundles it, for the long run of the
// engine. Linux has no /private/tmp: its shared temporary directory stands in
// for the connector's parent, in this bundle only.
import path from "node:path";
import process from "node:process";
import { build } from "esbuild";

await build({
  entryPoints: [path.resolve("apps/desktop/mcp/main.ts")],
  outfile: process.argv[2],
  bundle: true,
  platform: "node",
  format: "cjs",
  target: "node24",
  logLevel: "error",
  plugins: [
    {
      name: "connector-parent",
      setup(setup) {
        setup.onLoad({ filter: /[\\/]mcp[\\/]engine[\\/]parent\.ts$/ }, () => ({
          contents: 'export const connectorParent = "/tmp";',
          loader: "ts",
        }));
      },
    },
  ],
});
