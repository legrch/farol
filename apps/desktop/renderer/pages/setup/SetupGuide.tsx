import { useState } from "react";
import type { RendererFacade } from "../../contract/facade";
// The overview's guide link. A refusal is said until the section goes.
export function SetupGuide({ facade }: { facade: RendererFacade }) {
  const [refused, setRefused] = useState(false);
  return (
    <>
      <button
        type="button"
        className="text-button"
        onClick={() => {
          setRefused(false);
          void facade
            .configure(
              { kind: "onboarding.open-help", destination: "setup-guide" },
              "setup:guide",
            )
            .then((result) => setRefused(result.state === "refused"));
        }}
      >
        Read the setup guide
      </button>
      {refused && (
        <p role="alert">
          Farol could not open the setup guide in your browser.
        </p>
      )}
    </>
  );
}
