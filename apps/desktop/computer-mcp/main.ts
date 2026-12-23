import process from "node:process";
import { runGoComputerMcp } from "./entry";

function launchContractArgument(arguments_: readonly string[]): string {
  if (
    arguments_.length !== 2 ||
    arguments_[0] !== "--launch-contract" ||
    arguments_[1] === undefined
  ) {
    throw new Error("COMPUTER_MCP_ARGUMENTS_INVALID");
  }
  return arguments_[1];
}

async function main(): Promise<void> {
  // The loader refuses any launch file but the Go one, including a leftover
  // of an older version: there is no second route to fall back to.
  await runGoComputerMcp(launchContractArgument(process.argv.slice(2)));
}

void main().catch(() => {
  process.stderr.write("Farol Computer MCP failed to start.\n");
  process.exit(1);
});
