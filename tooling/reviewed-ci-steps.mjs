// Reviewed text of the pull request graph and the setup action. The delivery
// policy compares the workflow and the action with these byte for byte: every
// job with each step, name, order, run string (comments inside run blocks
// included), timeout, `needs`, `if` and runner. Change them only in a
// reviewed change that also explains the new behaviour.

// One part of the portable tests (tooling/portable-test-plan.mjs) on its own
// runner, with what is left of `task ci:cloud:portable` beside the tests.
function portablePart(number) {
  return {
    needs: "changes",
    if: "needs.changes.outputs.docs_only != 'true'",
    "runs-on": "ubuntu-24.04",
    "timeout-minutes": 20,
    steps: [
      {
        uses: "actions/checkout@11bd71901bbe5b1630ceea73d27597364c9af683",
        with: { "fetch-depth": 0, "persist-credentials": false },
      },
      { uses: "./.github/actions/setup-ci" },
      {
        name: "Require the checked-out candidate",
        run: 'test "$(git rev-parse HEAD)" = "$GITHUB_SHA"',
      },
      {
        name: "Run one part of the portable tests",
        run: `task ci:portable:${number}`,
      },
      {
        name: "Show the failed portable cases",
        if: "failure()",
        run: "node tooling/print-failed-scope.mjs _output/evidence/test-scopes",
      },
      {
        name: "Require unchanged source",
        run: 'git diff --check\nstatus=$(git status --porcelain=v1)\ntest -z "$status"\ntest "$(git rev-parse HEAD)" = "$GITHUB_SHA"\n',
      },
    ],
  };
}

// A job that holds no work and succeeds only when every job it stands for did:
// failed, cancelled, skipped and missing are all red. `parts` maps a variable
// to the job whose result it carries.
function aggregate(name, parts) {
  const awaited = { CHANGES: "changes", ...parts };
  return {
    needs: Object.values(awaited),
    if: "always() && needs.changes.outputs.docs_only != 'true'",
    "runs-on": "ubuntu-24.04",
    "timeout-minutes": 2,
    steps: [
      {
        name,
        env: Object.fromEntries(
          Object.entries(awaited).map(([variable, job]) => [
            variable,
            `\${{ needs.${job}.result }}`,
          ]),
        ),
        run: Object.keys(awaited)
          .map((variable) => `test "$${variable}" = success\n`)
          .join(""),
      },
    ],
  };
}

// One part of the core gate (tooling/core-test-plan.mjs) on its own runner.
function corePart(part) {
  return {
    needs: "changes",
    if: "needs.changes.outputs.docs_only != 'true'",
    "runs-on": "ubuntu-24.04",
    "timeout-minutes": 25,
    steps: [
      {
        uses: "actions/checkout@11bd71901bbe5b1630ceea73d27597364c9af683",
        with: { "fetch-depth": 0, "persist-credentials": false },
      },
      { uses: "./.github/actions/setup-ci" },
      {
        name: "Require the checked-out candidate",
        run: 'test "$(git rev-parse HEAD)" = "$GITHUB_SHA"',
      },
      {
        name: "Run one part of the portable core gate",
        run: `task test:core:${part}`,
      },
      {
        name: "Require unchanged source",
        run: 'git diff --check\nstatus=$(git status --porcelain=v1)\ntest -z "$status"\ntest "$(git rev-parse HEAD)" = "$GITHUB_SHA"\n',
      },
    ],
  };
}

export const REVIEWED_JOBS = {
  changes: {
    "runs-on": "ubuntu-24.04",
    "timeout-minutes": 10,
    outputs: { docs_only: "${{ steps.paths.outputs.docs_only }}" },
    steps: [
      {
        uses: "actions/checkout@11bd71901bbe5b1630ceea73d27597364c9af683",
        with: { "fetch-depth": 0, "persist-credentials": false },
      },
      {
        id: "paths",
        name: "Classify the complete merge candidate with the base classifier",
        env: { PR_BASE_SHA: "${{ github.event.pull_request.base.sha }}" },
        run: 'if git cat-file -e "$PR_BASE_SHA:tooling/ci-paths.mjs" 2>/dev/null; then\n  git show "$PR_BASE_SHA:tooling/ci-paths.mjs" > "$RUNNER_TEMP/ci-paths.mjs"\n  node "$RUNNER_TEMP/ci-paths.mjs"\nelse\n  echo "docs_only=false" >> "$GITHUB_OUTPUT"\nfi\n',
      },
    ],
  },
  checks: {
    "runs-on": "ubuntu-24.04",
    "timeout-minutes": 10,
    steps: [
      {
        uses: "actions/checkout@11bd71901bbe5b1630ceea73d27597364c9af683",
        with: { "fetch-depth": 0, "persist-credentials": false },
      },
      { uses: "./.github/actions/setup-ci" },
      {
        name: "Require the checked-out candidate",
        run: 'test "$(git rev-parse HEAD)" = "$GITHUB_SHA"',
      },
      {
        name: "Check every candidate including docs-only changes",
        run: "npm run typecheck\nnpm run lint\nnpm run format:check\nnpm run architecture\nnpm run runtime:check\nnpm run docs:check\nnode node_modules/vitest/vitest.mjs run tests/tooling/delivery-policy.test.mjs tests/tooling/ci-policy.test.mjs\ntask scan:secrets\n",
      },
      {
        name: "Require unchanged source",
        run: 'git diff --check\nstatus=$(git status --porcelain=v1)\ntest -z "$status"\ntest "$(git rev-parse HEAD)" = "$GITHUB_SHA"\n',
      },
    ],
  },
  portable_tests_1: portablePart(1),
  portable_tests_2: portablePart(2),
  portable_tests_3: portablePart(3),
  portable: aggregate("Require every part of the portable tests", {
    TESTS_1: "portable_tests_1",
    TESTS_2: "portable_tests_2",
    TESTS_3: "portable_tests_3",
  }),
  portable_core_computer: corePart("computer"),
  portable_core_modules: corePart("modules"),
  portable_core_engine: corePart("engine"),
  portable_core_lasting: corePart("lasting"),
  portable_core_rest: corePart("rest"),
  portable_core: aggregate("Require every part of the core gate", {
    COMPUTER: "portable_core_computer",
    MODULES: "portable_core_modules",
    ENGINE: "portable_core_engine",
    LASTING: "portable_core_lasting",
    REST: "portable_core_rest",
  }),
  native: {
    needs: "changes",
    if: "needs.changes.outputs.docs_only != 'true'",
    "runs-on": "macos-26",
    "timeout-minutes": 60,
    steps: [
      {
        uses: "actions/checkout@11bd71901bbe5b1630ceea73d27597364c9af683",
        with: { "fetch-depth": 0, "persist-credentials": false },
      },
      { uses: "./.github/actions/setup-ci", with: { native: "true" } },
      {
        name: "Require the checked-out candidate",
        run: 'test "$(git rev-parse HEAD)" = "$GITHUB_SHA"',
      },
      {
        name: "Run deferred Darwin cases and Go platform checks",
        run: "/usr/bin/python3 -I scripts/assert-owner-untouched.py -- node tooling/ci-native.mjs\ntask test:core:native\ntask test:witness-inputs\n",
      },
      {
        name: "Run the hermetic hidden Electron e2e lanes",
        run: "task test:e2e:chatgpt-startup-readiness\n/usr/bin/python3 -I scripts/assert-owner-untouched.py -- node tests/e2e/deep-test-ipc-order.e2e.mjs\n",
      },
      {
        name: "Show the failed native cases",
        if: "failure()",
        run: "node tooling/print-failed-scope.mjs _output/evidence/test-scopes",
      },
      {
        name: "Require unchanged source",
        run: 'git diff --check\nstatus=$(git status --porcelain=v1)\ntest -z "$status"\ntest "$(git rev-parse HEAD)" = "$GITHUB_SHA"\n',
      },
    ],
  },
  required: {
    if: "always()",
    needs: ["changes", "checks", "portable", "portable_core", "native"],
    "runs-on": "ubuntu-24.04",
    "timeout-minutes": 2,
    steps: [
      {
        name: "Require successful checks or verified docs-only skips",
        env: {
          CHANGES: "${{ needs.changes.result }}",
          CHECKS: "${{ needs.checks.result }}",
          DOCS_ONLY: "${{ needs.changes.outputs.docs_only }}",
          PORTABLE: "${{ needs.portable.result }}",
          PORTABLE_CORE: "${{ needs.portable_core.result }}",
          NATIVE: "${{ needs.native.result }}",
        },
        run: 'test "$CHANGES" = success\ntest "$CHECKS" = success\ncase "$DOCS_ONLY" in\n  true) heavy=skipped ;;\n  false) heavy=success ;;\n  *) exit 1 ;;\nesac\ntest "$PORTABLE" = "$heavy"\ntest "$PORTABLE_CORE" = "$heavy"\ntest "$NATIVE" = "$heavy"\n',
      },
    ],
  },
};

export const CHANGES_OUTPUTS = REVIEWED_JOBS.changes.outputs;
export const CHANGES_STEPS = REVIEWED_JOBS.changes.steps;
export const CHECKS_STEPS = REVIEWED_JOBS.checks.steps;
export const REQUIRED_RUN = REVIEWED_JOBS.required.steps[0].run;

export const SETUP_CI = {
  name: "Locked CI tools",
  description:
    "Install declared tools and cache downloads without caching build outputs",
  inputs: {
    native: {
      description:
        "Install the Darwin Electron runtime and select Apple developer tools",
      default: "false",
    },
    electron: {
      description: "Install the pinned Linux x64 Electron runtime",
      default: "false",
    },
    "gate-tools": {
      description: "Build task and gitleaks, which the gate jobs run",
      default: "true",
    },
  },
  using: "composite",
  steps: [
    {
      uses: "actions/setup-node@49933ea5288caeca8642d1e84afbd3f7d6820020",
      with: { "node-version": "24.20.0" },
    },
    {
      name: "Provide the local main branch",
      shell: "bash",
      run: "git update-ref refs/heads/main refs/remotes/origin/main",
    },
    {
      name: "Install the official Go SDK",
      shell: "bash",
      run: 'case "$(uname -s)-$(uname -m)" in\n  Darwin-arm64)\n    archive=go1.27.3.darwin-arm64.tar.gz\n    sha256=dd3908cf20959d798c1e06ebe5b72213f0505ce01373b40ce3110975a6cd99c2 ;;\n  Linux-x86_64)\n    archive=go1.27.3.linux-amd64.tar.gz\n    sha256=65efbc80fdc1fa2cd2631cad5b481777a68e8725f34e89f50fc6ac714e379b40 ;;\n  *) echo "GO_SDK_PLATFORM_UNSUPPORTED" >&2; exit 1 ;;\nesac\ncurl -fsSL --retry 3 -o "$RUNNER_TEMP/$archive" "https://go.dev/dl/$archive"\necho "$sha256  $RUNNER_TEMP/$archive" | shasum -a 256 -c -\nmkdir -p "$RUNNER_TEMP/go-sdk"\ntar -xzf "$RUNNER_TEMP/$archive" -C "$RUNNER_TEMP/go-sdk"\nrm "$RUNNER_TEMP/$archive"\necho "$RUNNER_TEMP/go-sdk/go/bin" >> "$GITHUB_PATH"\n"$RUNNER_TEMP/go-sdk/go/bin/go" version\n',
    },
    {
      uses: "actions/cache/restore@5a3ec84eff668545956fd18022155c47e93e2684",
      id: "npm-downloads",
      with: {
        path: "~/.npm",
        key: "npm-${{ runner.os }}-${{ runner.arch }}-${{ hashFiles('package-lock.json') }}",
      },
    },
    {
      uses: "actions/cache/restore@5a3ec84eff668545956fd18022155c47e93e2684",
      id: "go-modules",
      with: {
        path: "~/go/pkg/mod",
        key: "go-mod-${{ runner.os }}-${{ runner.arch }}-${{ hashFiles('go.sum', 'resources/native/go/go.sum') }}",
      },
    },
    {
      uses: "actions/cache/restore@5a3ec84eff668545956fd18022155c47e93e2684",
      id: "electron-downloads",
      with: {
        path: "${{ runner.temp }}/electron-cache",
        key: "electron-${{ runner.os }}-${{ runner.arch }}-${{ hashFiles('package-lock.json') }}",
      },
    },
    {
      name: "Install locked npm dependencies",
      shell: "bash",
      env: {
        electron_config_cache: "${{ runner.temp }}/electron-cache",
        INSTALL_NATIVE: "${{ inputs.native }}",
      },
      run: 'npm install --global npm@11.19.0 --ignore-scripts --no-audit --no-fund\nnpm run check:toolchain\nnpm ci --ignore-scripts --no-audit --no-fund\nnode node_modules/esbuild/install.js\nif [ "$INSTALL_NATIVE" = true ]; then\n  node node_modules/electron/install.js\nfi\ngit diff --exit-code -- package-lock.json\n',
    },
    {
      name: "Install the pinned Linux Electron runtime",
      if: "inputs.electron == 'true'",
      shell: "bash",
      run: 'test "$(uname -s)-$(uname -m)" = Linux-x86_64\nversion=44.4.2\nsha256=ad71063e77da29a647f872b090478f9fa9ccffd67de7b2ae6315409cf1f13436\narchive=electron-v$version-linux-x64.zip\ntest "$(node -p \'require("./node_modules/electron/package.json").version\')" = "$version"\ncurl -fsSL --retry 3 -o "$RUNNER_TEMP/$archive" "https://github.com/electron/electron/releases/download/v$version/$archive"\necho "$sha256  $RUNNER_TEMP/$archive" | shasum -a 256 -c -\nunzip -q "$RUNNER_TEMP/$archive" -d node_modules/electron/dist\nrm "$RUNNER_TEMP/$archive"\nprintf electron > node_modules/electron/path.txt\n',
    },
    {
      name: "Prepare the pinned Tunnel Client build input",
      shell: "bash",
      run: "node tooling/prepare-tunnel-client.mjs --download",
    },
    {
      name: "Install gate tools and resolve Go inputs",
      shell: "bash",
      env: { GATE_TOOLS: "${{ inputs.gate-tools }}" },
      run: 'if [ "$GATE_TOOLS" != false ]; then\n  go install github.com/go-task/task/v3/cmd/task@v3.44.1\n  go install github.com/zricethezav/gitleaks/v8@v8.28.0\n  echo "$(go env GOPATH)/bin" >> "$GITHUB_PATH"\nfi\ngo mod download\n(cd resources/native/go && go mod download)\n',
    },
    {
      name: "Save the npm downloads for main",
      if: "github.ref == 'refs/heads/main' && steps.npm-downloads.outputs.cache-hit != 'true'",
      uses: "actions/cache/save@5a3ec84eff668545956fd18022155c47e93e2684",
      with: {
        path: "~/.npm",
        key: "${{ steps.npm-downloads.outputs.cache-primary-key }}",
      },
    },
    {
      name: "Save the Go module downloads for main",
      if: "github.ref == 'refs/heads/main' && steps.go-modules.outputs.cache-hit != 'true'",
      uses: "actions/cache/save@5a3ec84eff668545956fd18022155c47e93e2684",
      with: {
        path: "~/go/pkg/mod",
        key: "${{ steps.go-modules.outputs.cache-primary-key }}",
      },
    },
    {
      name: "Save the Electron download for main",
      if: "github.ref == 'refs/heads/main' && inputs.native == 'true' && steps.electron-downloads.outputs.cache-hit != 'true'",
      uses: "actions/cache/save@5a3ec84eff668545956fd18022155c47e93e2684",
      with: {
        path: "${{ runner.temp }}/electron-cache",
        key: "${{ steps.electron-downloads.outputs.cache-primary-key }}",
      },
    },
    {
      name: "Select native tools at the existing clean search paths",
      if: "inputs.native == 'true'",
      shell: "bash",
      run: 'test "$(uname -s)" = Darwin\ntest "$(uname -m)" = arm64\ntest -d /Library/Developer/CommandLineTools\nsudo /usr/bin/xcode-select --switch /Library/Developer/CommandLineTools\ntest "$(/usr/bin/xcode-select -p)" = /Library/Developer/CommandLineTools\ntest "$(/usr/bin/xcrun --find python3)" = /Library/Developer/CommandLineTools/usr/bin/python3\ntest "$(/usr/bin/xcrun --find git)" = /Library/Developer/CommandLineTools/usr/bin/git\n# Candidate tools scrub PATH. Expose the selected hosted tools there.\nsudo ln -sf "$(command -v node)" /opt/homebrew/bin/node\nsudo ln -sf "$(command -v go)" /opt/homebrew/bin/go\n',
    },
  ],
};

// The on-demand Linux run of the hidden Electron lanes. No pull request job
// repeats it yet: the Mac job keeps its own copy of the lanes.
export const LINUX_ELECTRON_JOB = {
  name: "linux-dev electron",
  if: "inputs.scope == 'all' || inputs.scope == 'electron'",
  "runs-on": "ubuntu-24.04",
  "timeout-minutes": 15,
  steps: [
    REVIEWED_JOBS.portable_tests_1.steps[0],
    { uses: "./.github/actions/setup-ci", with: { electron: "true" } },
    REVIEWED_JOBS.portable_tests_1.steps[2],
    {
      name: "Give the Chromium sandbox helper its owner and mode",
      run: "sudo chown root:root node_modules/electron/dist/chrome-sandbox\nsudo chmod 4755 node_modules/electron/dist/chrome-sandbox\n",
    },
    {
      name: "Run the hidden Electron lanes on loopback only",
      run: 'xvfb-run -a --server-args="-screen 0 1920x1080x24" node tooling/linux-electron.mjs',
    },
    {
      name: "Keep the logs of the failed lanes",
      if: "failure()",
      uses: "actions/upload-artifact@ea165f8d65b6e75b540449e92b4886f43607fa02",
      with: {
        name: "linux-electron-logs",
        path: "_output/evidence/linux-electron",
        "retention-days": 3,
        "if-no-files-found": "ignore",
      },
    },
    REVIEWED_JOBS.portable_tests_1.steps.at(-1),
  ],
};

// The daily run of main that keeps the Linux downloads in main's cache scope.
export const WARM_JOB = {
  if: "github.repository == 'legrch/farol' && github.ref == 'refs/heads/main'",
  "continue-on-error": true,
  "runs-on": "ubuntu-24.04",
  "timeout-minutes": 10,
  steps: [
    {
      uses: "actions/checkout@11bd71901bbe5b1630ceea73d27597364c9af683",
      with: {
        ref: "${{ github.sha }}",
        "fetch-depth": 0,
        "persist-credentials": false,
      },
    },
    { uses: "./.github/actions/setup-ci" },
  ],
};
