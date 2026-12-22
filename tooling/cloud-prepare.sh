#!/usr/bin/env bash
# Prepare a fresh cloud container for the Linux gates, then run a command in the checkout as an ordinary user.
#
#   bash cloud-prepare.sh --root <checkout> -- <command>...
#   bash cloud-prepare.sh --versions <setup-ci action.yml>    print the pins it would install
#
# The tools and their versions are those of .github/actions/setup-ci of the checkout. The log stays in the
# container; a failure names its step in the line `cloud-prepare: stopped at <step>`.
set -euo pipefail

cloud_kernel=$(/bin/uname -s 2>/dev/null || /usr/bin/uname -s 2>/dev/null)
cloud_marker=/root/.ccr/ca-bundle.crt

say() { printf 'cloud-prepare: %s\n' "$*"; }
fail() {
  say "$*" >&2
  exit 1
}

# The one version a line of setup-ci pins. No line, two versions or another shape refuses.
pin() {
  local value
  value=$(sed -nE "s#$2#\\1#p" "$1" | sort -u)
  [[ "$value" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail "setup-ci does not pin one version of $3"
  printf '%s\n' "$value"
}
read_pins() {
  node_version=$(pin "$1" '^ *node-version: *([0-9.]+) *$' Node)
  npm_version=$(pin "$1" '^.*npm install --global npm@([0-9.]+) .*$' npm)
  go_version=$(pin "$1" '^ *archive=go([0-9.]+)\.linux-amd64\.tar\.gz *$' Go)
  task_version=$(pin "$1" '^.*go-task/task/v3/cmd/task@v([0-9.]+) *$' task)
  gitleaks_version=$(pin "$1" '^.*gitleaks/v8@v([0-9.]+) *$' gitleaks)
}
if [ "$#" -eq 2 ] && [ "$1" = --versions ]; then
  read_pins "$2"
  printf 'node=%s\nnpm=%s\ngo=%s\ntask=%s\ngitleaks=%s\n' \
    "$node_version" "$npm_version" "$go_version" "$task_version" "$gitleaks_version"
  exit 0
fi

step=start
stage=''
stopped() {
  local status=$?
  [ -z "$stage" ] || rm -rf -- "$stage"
  if [ "$status" -ne 0 ]; then say "stopped at $step"; fi
}
trap stopped EXIT

# Everything below installs, changes ownership and creates a user: only in a throwaway cloud container.
[ "$cloud_kernel" = Linux ] && [ -e "$cloud_marker" ] || fail "requires a Linux cloud container"
[ "$#" -ge 4 ] && [ "$1" = --root ] && [ "$3" = -- ] || fail "usage: cloud-prepare.sh --root <checkout> -- <command>"
root=$(cd "$2" && pwd -P)
shift 3
[ "$(id -u)" = 0 ] || fail "requires root in the container"
[ "$(uname -m)" = x86_64 ] || fail "requires x86_64"
cd "$root"

step=versions
read_pins .github/actions/setup-ci/action.yml

step=packages
packages=()
for need in gcc:build-essential xz:xz-utils unzip:unzip zip:zip lsof:lsof curl:curl git:git; do
  command -v "${need%:*}" > /dev/null || packages+=("${need#*:}")
done
if [ "${#packages[@]}" -gt 0 ]; then
  timeout 600 apt-get -o Acquire::Retries=2 update
  DEBIAN_FRONTEND=noninteractive timeout 600 apt-get -o Acquire::Retries=2 install -y --no-install-recommends "${packages[@]}"
fi

step=user
# Tests must not run as root: root passes the permission checks that must fail.
user=farolci
cache=/opt/farol-cloud
id -u "$user" > /dev/null 2>&1 || useradd --create-home --shell /bin/bash "$user"
home=$(getent passwd "$user" | cut -d: -f6)
mkdir -p "$cache"
chmod 755 "$cache"
exec 9> "$cache/lock"
flock -n 9 || fail "another preparation is running"
# The user cannot read root's directory, where the proxy CA is.
cat /etc/ssl/certs/ca-certificates.crt "$cloud_marker" > "$cache/ca.crt"
chmod 644 "$cache/ca.crt"

step=git-history
# Root still owns the checkout and holds the access to origin.
if [ "$(git rev-parse --is-shallow-repository)" = true ]; then
  timeout 600 git fetch -q --unshallow origin
fi
timeout 600 git fetch -q --tags origin '+refs/heads/*:refs/remotes/origin/*'
git update-ref refs/heads/main refs/remotes/origin/main

step=node
node_dir="$cache/node-v$node_version"
stage=$(mktemp -d "$cache/stage.XXXXXX")
download() { curl -fsSL --connect-timeout 20 --max-time 600 --retry 2 --retry-max-time 900 -o "$2" "$1"; }
if [ ! -x "$node_dir/bin/node" ]; then
  archive="node-v$node_version-linux-x64.tar.xz"
  download "https://nodejs.org/dist/v$node_version/SHASUMS256.txt" "$stage/sums"
  digest=$(awk -v name="$archive" '$2 == name { print $1 }' "$stage/sums")
  [[ "$digest" =~ ^[0-9a-f]{64}$ ]] || fail "no checksum for $archive"
  download "https://nodejs.org/dist/v$node_version/$archive" "$stage/$archive"
  printf '%s  %s\n' "$digest" "$stage/$archive" | sha256sum --check --quiet -
  mkdir "$stage/node"
  tar -xJf "$stage/$archive" -C "$stage/node" --strip-components=1
  mv -T -- "$stage/node" "$node_dir"
fi
rm -rf -- "$stage"
stage=''

step=ownership
chown -R "$user:" "$root" "$node_dir"
# Product checks accept only ancestors owned by root or the user and writable by their owner alone.
parent=$(dirname "$root")
while [ "$parent" != / ]; do
  [ "$(stat -c %U "$parent")" = "$user" ] || chown root: "$parent"
  chmod go-w,a+rx "$parent"
  parent=$(dirname "$parent")
done

# Downloads go through the cloud's proxy; the command itself runs without it, as a test run must.
network=(SSL_CERT_FILE="$cache/ca.crt" NODE_EXTRA_CA_CERTS="$cache/ca.crt" npm_config_cafile="$cache/ca.crt"
  CURL_CA_BUNDLE="$cache/ca.crt" GIT_SSL_CAINFO="$cache/ca.crt")
for name in HTTP_PROXY HTTPS_PROXY NO_PROXY http_proxy https_proxy no_proxy; do
  [ -z "${!name:-}" ] || network+=("$name=${!name}")
done
system=/usr/local/sbin:/usr/sbin:/usr/bin:/sbin:/bin:/usr/local/bin
base=(HOME="$home" USER="$user" LOGNAME="$user" LANG=C.UTF-8 CI=1)
as_user() { runuser -u "$user" -- env -i "${base[@]}" "$@"; }

step=go
# The pinned toolchain through the module proxy: the checksum database, left on, verifies it.
bootstrap=$(command -v go) || fail "the image has no Go to fetch the toolchain with"
proxy=(GOPROXY=https://proxy.golang.org GOSUMDB=sum.golang.org)
goroot=$(as_user "${network[@]}" "${proxy[@]}" PATH="$system" GOTOOLCHAIN="go$go_version" \
  timeout 900 "$bootstrap" env GOROOT)
path="$node_dir/bin:$goroot/bin:$home/go/bin:$system"
online() { as_user "${network[@]}" "${proxy[@]}" PATH="$path" GOTOOLCHAIN=local timeout 900 "$@"; }
[[ "$(online go version)" == "go version go$go_version "* ]] || fail "Go is not $go_version"

step=npm
online npm install --global "npm@$npm_version" --ignore-scripts --no-audit --no-fund
online npm ci --ignore-scripts --no-audit --no-fund
online node node_modules/esbuild/install.js
online git diff --exit-code -- package-lock.json

step=go-modules
online go mod download
online go -C resources/native/go mod download

step=go-tools
online go install "github.com/go-task/task/v3/cmd/task@v$task_version"
online go install "github.com/zricethezav/gitleaks/v8@v$gitleaks_version"

step=run
say "ready: Node $node_version, npm $npm_version, Go $go_version, task $task_version, gitleaks $gitleaks_version"
trap - EXIT
exec 9>&-
exec runuser -u "$user" -- env -i "${base[@]}" PATH="$path" GOTOOLCHAIN=local GOPROXY=off "$@"
