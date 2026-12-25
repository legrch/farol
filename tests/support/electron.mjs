// What the hidden Electron fixtures need from a Linux virtual display, where
// macOS needs nothing, and how a cancelled run stops what it started.

// A fixture gets a clean environment. An X client also has to be told where the
// virtual display is.
export function displayEnvironment(
  environment = process.env,
  platform = process.platform,
) {
  if (platform !== "linux") return {};
  const { DISPLAY, XAUTHORITY } = environment;
  return { ...(DISPLAY && { DISPLAY }), ...(XAUTHORITY && { XAUTHORITY }) };
}

// macOS spells with the system checker. On Linux, Electron fetches a dictionary
// from a vendor host for every session that spells, so its source is pointed at
// a closed loopback port before the first session exists.
export function keepDictionaryLocal(app, platform = process.platform) {
  if (platform !== "linux") return;
  app.on("session-created", (created) =>
    created.setSpellCheckerDictionaryDownloadURL("http://127.0.0.1:9/"),
  );
}

// The application opens the provider's page by itself. A journey signs in
// nowhere, so on Linux no outside name resolves; loopback stays.
export function keepNamesLocal(app, platform = process.platform) {
  if (platform !== "linux") return;
  app.commandLine.appendSwitch(
    "host-resolver-rules",
    "MAP * ~NOTFOUND, EXCLUDE localhost, EXCLUDE 127.0.0.1",
  );
}

// A lane passes on the hosted runner with only its `LINUX_ELECTRON_` lines
// kept, so what did not run there is named on one of those.
export function notRunLine(rows) {
  const absent = rows.map(({ name, reason }) => ({ name, reason }));
  return absent.length
    ? `LINUX_ELECTRON_NOT_RUN ${JSON.stringify(absent)}\n`
    : "";
}

// A cancelled run stops the child it owns and lets the fixture reach its own
// cleanup, instead of dying with the child and its profile left behind.
export function cancellable(source = process) {
  let cancelled = false,
    owned;
  const stop = () => {
    cancelled = true;
    owned?.kill("SIGTERM");
  };
  source.on("SIGINT", stop);
  source.on("SIGTERM", stop);
  return {
    own(child) {
      owned = child;
      if (cancelled) child.kill("SIGTERM");
    },
  };
}
