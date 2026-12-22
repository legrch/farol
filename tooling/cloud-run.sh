#!/usr/bin/env bash
# The whole work of the ci-shard cloud task (.agents/environment/routines/ci-shard.md), so its small model only
# starts this, waits once and repeats the verdict.
#
#   bash cloud-run.sh 'TARGET_SHA=<40-hex> TARGET_REF=<branch> SHARD=K/N RUN=<id>'
#
# The task runs main's copy of this file. It checks out exactly that commit, which must be on that branch of origin,
# and prepares and judges with main's copies of cloud-prepare.sh and cloud-verdict.mjs: the tested commit gives its
# tree and its plan, never the code that judges it. Every answer is one line or message starting with `SHARD`, or
# `started`.
# `a && b || refuse` is meant: any part that fails refuses.
# shellcheck disable=SC2015
set -uo pipefail
set -f

out=/tmp/farol-cloud
cap=60m
# Seconds for each Git check and for the judge after the run, and how long after that each is killed.
verify_limit=120
judge_limit=120
grace=10
# A cloud container is a Linux kernel (by absolute path, never through PATH) with the proxy CA that the cloud
# installs. Anything else, a developer checkout first of all, stops before a file is written or checked out.
cloud_kernel=$(/bin/uname -s 2>/dev/null || /usr/bin/uname -s 2>/dev/null)
cloud_marker=/root/.ccr/ca-bundle.crt

# The second half of this file: what runs in the background. It always leaves a verdict.
worker() {
  local sha=$1 shard=$2 run=$3 root=$4 started status changed=1 tree
  local tools=$out/tools evidence=$4/_output/cloud-shard
  started=$(date +%s)
  fallback="SHARD $shard FAIL 0 sha=${sha:0:12} run=$run"
  give_up() { printf '%s step=%s\n' "$fallback" "$1" > "$out/verdict.tmp" && mv -f "$out/verdict.tmp" "$out/verdict"; }
  trap '[ -s "$out/verdict" ] || printf "%s step=launcher-stopped\n" "$fallback" > "$out/verdict"' EXIT
  cd "$root" || exit 1
  rm -rf "$evidence"
  timeout --kill-after=60 "$cap" bash "$tools/cloud-prepare.sh" --root "$root" -- \
    node tooling/cloud-shard.mjs --shard "$shard" --evidence "$evidence" > "$out/run.log" 2>&1
  status=$?
  # CI requires the tree it tested to stay as it was checked out. A stalled check or judge leaves its own verdict.
  check() { timeout -k "$grace" "$verify_limit" git "$@" 2>/dev/null; }
  local head='' code
  head=$(check rev-parse HEAD) && check diff --check > /dev/null &&
    tree=$(check status --porcelain=v1 --untracked-files=all)
  code=$?
  case $code in
    124 | 137) give_up verify-timeout; return ;;
  esac
  [ "$code" -eq 0 ] && [ "$head" = "$sha" ] && [ -z "$tree" ] && changed=0
  timeout -k "$grace" "$judge_limit" node "$tools/cloud-verdict.mjs" judge --sha "$sha" --shard "$shard" \
    --run "$run" --evidence "$evidence/result.json" --log "$out/run.log" --exit "$status" \
    --seconds $(($(date +%s) - started)) --changed "$changed" > "$out/verdict.tmp" 2> "$out/judge.log"
  code=$?
  case $code in
    124 | 137) give_up judge-timeout; return ;;
  esac
  { [ "$code" -eq 0 ] && [ -s "$out/verdict.tmp" ]; } || { give_up judge; return; }
  mv -f "$out/verdict.tmp" "$out/verdict"
}

if [ "$#" -eq 5 ] && [ "$1" = --worker ]; then
  [ "$cloud_kernel" = Linux ] && [ -e "$cloud_marker" ] || exit 1
  worker "$2" "$3" "$4" "$5"
  exit 0
fi

sha='' ref='' shard='' run=''
refuse() {
  local commit=none
  [ -z "$sha" ] || commit=${sha:0:12}
  printf 'SHARD %s FAIL 0 sha=%s run=%s step=%s\n' "${shard:-?/?}" "$commit" "${run:-none}" "$1"
  exit 0
}

[ "$cloud_kernel" = Linux ] && [ -e "$cloud_marker" ] || refuse not-a-cloud-container

# The fire text is data: these four keys, each exactly once, each with a strict value, and nothing else.
[ "$#" -eq 1 ] || refuse 'bad-payload reason=arguments'
payload=$1
[ "${#payload}" -le 600 ] || refuse 'bad-payload reason=length'
seen=' '
for word in $payload; do
  key=${word%%=*}
  value=${word#*=}
  case "$key=" in
    TARGET_SHA= | TARGET_REF= | SHARD= | RUN=) ;;
    *) refuse 'bad-payload reason=unknown-word' ;;
  esac
  [ "$key" != "$word" ] || refuse "bad-payload reason=$key"
  case "$seen" in *" $key "*) refuse "bad-payload reason=duplicate-$key" ;; esac
  seen="$seen$key "
  case "$key" in
    TARGET_SHA) [[ "$value" =~ ^[0-9a-f]{40}$ ]] || refuse "bad-payload reason=$key"; sha=$value ;;
    TARGET_REF)
      [[ "$value" =~ ^[A-Za-z0-9][A-Za-z0-9._/-]{0,199}$ ]] && [[ "$value" != *..* ]] && [[ "$value" != *//* ]] ||
        refuse "bad-payload reason=$key"
      ref=$value
      ;;
    SHARD)
      [[ "$value" =~ ^[1-8]/[1-8]$ ]] && [ "${value%/*}" -le "${value#*/}" ] || refuse "bad-payload reason=$key"
      shard=$value
      ;;
    RUN) [[ "$value" =~ ^[A-Za-z0-9][A-Za-z0-9._-]{0,39}$ ]] || refuse "bad-payload reason=$key"; run=$value ;;
  esac
done
[ -n "$sha" ] || refuse 'bad-payload reason=missing-TARGET_SHA'
[ -n "$ref" ] || refuse 'bad-payload reason=missing-TARGET_REF'
[ -n "$shard" ] || refuse 'bad-payload reason=missing-SHARD'
[ -n "$run" ] || refuse 'bad-payload reason=missing-RUN'

# The output directory is replaced only when an earlier launch made it and nothing still runs there.
if [ -e "$out" ] || [ -L "$out" ]; then
  [ -d "$out" ] && [ ! -L "$out" ] && [ -f "$out/.farol-cloud" ] || refuse output-dir
  previous=$(cat "$out/worker.pid" 2>/dev/null)
  if [ ! -s "$out/verdict" ] && [[ "$previous" =~ ^[0-9]+$ ]] && kill -0 "$previous" 2>/dev/null; then
    refuse busy
  fi
fi

# A previous run gave the checkout to the test user; this throwaway container may still use it.
git config --global --get-all safe.directory 2>/dev/null | grep -qxF '*' || git config --global --add safe.directory '*'
root=$(git rev-parse --show-toplevel 2>/dev/null) || refuse not-a-checkout
cd "$root" || refuse not-a-checkout
clean() { local tree; tree=$(git status --porcelain=v1 --untracked-files=all 2>/dev/null) && [ -z "$tree" ]; }
clean || refuse dirty

rm -rf "$out" && mkdir "$out" && touch "$out/.farol-cloud" && mkdir "$out/tools" || refuse output-dir
echo "$$" > "$out/worker.pid"

# The whole history and every branch, as CI checks out; the ancestry check below needs it.
if [ "$(git rev-parse --is-shallow-repository)" = true ]; then
  timeout -k 10 300 git fetch -q --unshallow origin 2>/dev/null || refuse fetch
fi
timeout -k 10 300 git fetch -q --prune --tags origin '+refs/heads/*:refs/remotes/origin/*' 2>/dev/null || refuse fetch
git cat-file -e "$sha^{commit}" 2>/dev/null &&
  git merge-base --is-ancestor "$sha" "refs/remotes/origin/$ref" 2>/dev/null || refuse not-on-ref

# Main's copies, whatever the tested commit holds.
for tool in cloud-prepare.sh cloud-verdict.mjs; do
  git show "refs/remotes/origin/main:tooling/$tool" > "$out/tools/$tool" 2>/dev/null || refuse tool-missing-on-main
done
cp "$0" "$out/tools/cloud-run.sh" || refuse output-dir

git checkout -q --detach "$sha" 2>/dev/null || refuse checkout
[ "$(git rev-parse HEAD 2>/dev/null)" = "$sha" ] || refuse checkout
clean || refuse dirty

nohup bash "$out/tools/cloud-run.sh" --worker "$sha" "$shard" "$run" "$root" > "$out/runner.log" 2>&1 < /dev/null &
echo "$!" > "$out/worker.pid"
echo "started SHARD $shard sha=${sha:0:12} run=$run"
