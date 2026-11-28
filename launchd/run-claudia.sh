#!/bin/sh
# Start `claudia broker serve` for launchd. Homebrew Cellar only
# on the shared socket: a PATH lookup can resolve ~/go/bin and
# serve an unreleased tree build to every consumer. CLAUDIA_BIN is the
# explicit pin for a bisect; otherwise prefer brew --prefix/opt, run from the
# daemon-pin copy when that tool exists.
set -e

if [ -z "${HOME:-}" ]; then
  HOME="$(eval echo ~"$(id -un)")"
  export HOME
fi
export USER="${USER:-$(id -un)}"
export PATH="/opt/homebrew/bin:/opt/homebrew/sbin:/usr/local/bin:${HOME}/.bun/bin:${HOME}/.cargo/bin:${HOME}/.local/bin:${HOME}/.py/bin:${HOME}/go/bin:${HOME}/.grok/bin:/usr/bin:/bin:/usr/sbin:/sbin"
export TERM="${TERM:-xterm-256color}"
export LANG="${LANG:-en_US.UTF-8}"

# Go's runtime.Caller path can point at a throwaway clean build worktree.
# Resolve the compiled OMP helpers from this launchd checkout instead.
ROOT="$(CDPATH='' cd "$(dirname "$0")/.." && pwd)"
export CLAUDIA_OMP_SERVER="${CLAUDIA_OMP_SERVER:-$ROOT/bin/claudia-omp-server}"
export CLAUDIA_OMP_AUTH="${CLAUDIA_OMP_AUTH:-$ROOT/bin/claudia-omp-auth}"

BIN=""
# 🎯T212: a pin is best-effort. A pinned tree build that is missing, not
# executable, or not a working claudia (2026-10-22: a root-level `go build`
# left bin/claudia as a Go package archive, three times) falls back to the
# Homebrew binary with a loud line instead of leaving every seat without
# its backend.
if [ -n "${CLAUDIA_BIN:-}" ]; then
  if [ -x "$CLAUDIA_BIN" ] && "$CLAUDIA_BIN" --version >/dev/null 2>&1; then
    BIN="$CLAUDIA_BIN"
  else
    echo "claudia: WARNING CLAUDIA_BIN=$CLAUDIA_BIN is not a working claudia binary; falling back to the Homebrew install (🎯T212)" >&2
  fi
fi
if [ -z "$BIN" ]; then
  if command -v brew >/dev/null 2>&1; then
    BIN="$(brew --prefix)/opt/claudia/bin/claudia"
    # macOS keys a privacy grant to a program's real path, and Homebrew's contains the
    # version, so each upgrade asked again; an unanswered dialog blocks /Volumes/Storage.
    # Where the owner's daemon-pin tool exists, run the same release from its fixed,
    # signed copy (~/.local/libexec/pinned/claudia). Elsewhere the Homebrew binary runs
    # as before. daemon-pin falls back to Homebrew's copy on any failure.
    if command -v daemon-pin >/dev/null 2>&1; then
      BIN="$(daemon-pin path claudia bin/claudia com.marcelocantos.claudia)"
    fi
  fi
  if [ -z "$BIN" ] || [ ! -x "$BIN" ]; then
    echo "claudia: no Homebrew install at \$brew --prefix/opt/claudia." >&2
    echo "claudia: brew install marcelocantos/tap/claudia" >&2
    exit 1
  fi
fi

if [ "${1:-}" = "--print-bin" ]; then
  echo "$BIN"
  exit 0
fi

for helper in "$CLAUDIA_OMP_SERVER" "$CLAUDIA_OMP_AUTH"; do
  if [ ! -x "$helper" ]; then
    echo "claudia: compiled helper missing: $helper; run make build-sidecar in $ROOT" >&2
    exit 1
  fi
done

# 🎯T233.2: pin the Jevons consumer state ROOT so the broker enforces,
# before AutoStart resume and before Grant/Adopt, the UNION of the two
# distinct files the consumer owns under it: fleet/intent.json (genuine
# parked/reaped agent intent ONLY) and fleet/policy-hold.json (transient
# policy-held auto seats ONLY — frontier_consume_disabled |
# target_achieved). The two files are not interchangeable and neither is
# a union of both meanings; only this root path is pinned here — the
# broker reads each file from it. Override with CLAUDIA_CONSUMER_STATE_DIR.
#
# NOT YET LIVE (🎯T233.2 land-hold): this flag is wired in source but the
# installed LaunchAgent is not activated with it until the Jevons writer
# publishes a validated both-files SHA and the overseer gives explicit
# rollout GO. Do not treat this script existing as evidence of rollout.
CONSUMER_STATE_DIR="${CLAUDIA_CONSUMER_STATE_DIR:-$HOME/.jevons/claudia-consumer}"

echo "claudia: running $BIN broker serve --consumer-state-dir=$CONSUMER_STATE_DIR" >&2
exec "$BIN" broker serve --consumer-state-dir="$CONSUMER_STATE_DIR"
