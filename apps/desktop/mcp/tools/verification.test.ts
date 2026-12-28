import { expect, it, vi } from "vitest";
import { toolBench } from "../../../../tests/fixtures/mcp-tools.ts";
import { registerVerificationTools } from "./verification.ts";

it("verifies with the given challenge under the call's request ID", async () => {
  const verify = vi.fn(async () => ({}) as never);
  const verifyCatalogue = vi.fn(async () => ({}) as never);
  const bench = toolBench({ verification: { verify, verifyCatalogue } });
  registerVerificationTools(bench.context);
  expect(bench.names()).toEqual([
    "farol_connector_verify_catalogue",
    "farol_connector_verify",
  ]);
  await bench.call("farol_connector_verify_catalogue", { challenge: "c" });
  await bench.call("farol_connector_verify", {
    challenge: "c",
    workspaceId: "w",
  });
  expect(verifyCatalogue).toHaveBeenCalledExactlyOnceWith("c", "request");
  expect(verify).toHaveBeenCalledExactlyOnceWith("c", "w", "request");
});
