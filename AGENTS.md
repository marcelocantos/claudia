# claudia

Go library for embedding Claude, Grok, Codex, Bedrock, Ollama, and Cursor agents,
and for asking TypeSafe's Jev typed questions (Judge mode).
Consumer API: [`agents-guide.md`](agents-guide.md). This file is for
agents working *in* this repo.

```bash
make gate                      # hermetic owner gate; attests the tree for pre-push
make live                      # real backends; each live env is opt-in
make build                     # broker + compiled sidecar/auth helpers
make launchd-install           # render and load the dev-host LaunchAgent
```

## Delivery

Owner ships to `master` by gated push (`make gate`, then
`git push origin master`). Ship only when asked. Do not open an owner
release-prep PR. Inbound PRs from others stay. After clone:
`make hooks` (or `git config core.hooksPath scripts/hooks`).
Flow: [docs/gate.md](docs/gate.md).

Dev-host service: `launchd/install.sh` renders
`launchd/com.marcelocantos.claudia.plist` into `~/Library/LaunchAgents`.
Use `launchctl kickstart -k gui/$(id -u)/com.marcelocantos.claudia` to restart
and `launchctl print gui/$(id -u)/com.marcelocantos.claudia` for status.
The owner's `svc restart claudia` helper is equivalent. Logs remain at
`~/.local/var/log/claudia.log`. `LAUNCHD_SKIP_LOAD=1` renders only.
The wrapper uses `bin/claudia-omp-server` and `bin/claudia-omp-auth` plus
their pinned native addon, built by `make build-sidecar`. Bun is a build
dependency, not a separate runtime process. Until the installed Homebrew
broker supports compiled helpers, build this tree and explicitly pin it
with `CLAUDIA_BIN="$PWD/bin/claudia" make launchd-install`; an unpinned
install retains the Homebrew broker default. Live migration/rollback is
coordinated by the owner; preparing this repo does not authorize a restart.

## Daemon runs from a pinned, signed copy

macOS keys privacy grants to a program's real path and signature, and
Homebrew's real path contains the version, so each `brew upgrade` made
the daemon a new program and raised every dialog again. `launchd/run-claudia.sh`
therefore runs the Homebrew release through `daemon-pin path claudia
bin/claudia com.marcelocantos.claudia`, which keeps a signed copy of the
keg at `~/.local/libexec/pinned/claudia` and refreshes it only when the
installed version or binary changes. Rules:

- Never point a LaunchAgent, plist or script at
  `/opt/homebrew/opt/claudia/bin/claudia` or the Cellar. Start the daemon
  through `launchd/run-claudia.sh`; it falls back to Homebrew's copy where
  `daemon-pin` is absent.
- `CLAUDIA_BIN` remains the explicit bisect pin and takes precedence.
- Restart with `launchctl kickstart -k gui/$(id -u)/com.marcelocantos.claudia`
  (or `svc restart claudia`). The daemon owns live seats for other programs;
  check `claudia broker status` first and do not restart while seats are owned.
- Verify with `ps -o comm= -p <pid>` (must show the pinned path) and
  `codesign -dvv` (identifier `com.marcelocantos.claudia`, team N29CRQ669R).

## Shared checkout: stage through the index only, never write the working tree

This repo's checkout is shared: several seats routinely hold
uncommitted work in it at once. When you need to commit only *some* of
a path's content — a subset of a file's lines, or your own entries in
a file others are also appending to — stage that content through the
git **index**, and never run a command that overwrites the **working
tree** on a path you do not own.

Safe pattern (content-scoped staging, working tree untouched):

```bash
# build the exact bytes you want committed for the path, e.g. into /tmp/content
git hash-object -w /tmp/content                 # -> blob SHA
git update-index --cacheinfo 100644 <blob-sha> path/to/file
git commit -m "..."                              # working tree never touched
```

If a first attempt at this goes wrong, back it out by re-staging
(`git update-index --cacheinfo` again, or `git reset` the index entry),
**not** by restoring the file from disk or from the index.

**Never run these on a path you do not own**, in a checkout other
seats are working in:

- `git checkout-index` (with or without `-f`)
- `git restore`
- `git checkout -- <path>`
- `git stash` (touches every unstaged path, not just yours)

Each of these overwrites the **working tree**, not just the index.
`git checkout-index -f -- <path>` in particular writes the index's
version of a file over whatever is sitting in the working tree —
it is not an "unstage", and if the working-tree content was never
committed, there is no reflog and no built-in way to get it back.

This bit for real (🎯T102, 2026-09-21): a seat committing its own three
entries in a shared JSON file, while another seat's two uncommitted
entries sat in the same file, used the index trick correctly to select
only its own content — then, backing out a first attempt that had
reformatted the file, ran `git checkout-index -f -- <path>`. That
overwrote the working tree and destroyed the other seat's uncommitted
entries. They were recovered only because a scratch copy happened to
exist elsewhere on disk (`/private/tmp/...`) and matched an earlier
`git diff` capture — luck, not a property of the process. See 🎯T102's
ledger context for the full incident writeup, including a subsequent
correction of who the destroyed work actually belonged to.

## Live tests (backend changes)

Hermetic `go test` cannot decide spawn, submit, auth, or turn-loop
behaviour. A fake that always answers is the world in which a host
loop looks perfect.

**This is a hard gate, not a suggestion.** When you change how a
provider is started, spoken to, or observed, you run the live tests
before calling the work done.

Applies to:

- `Start` / `Send` / `WaitForResponse` / `Interrupt` / `Stop`
- Event mapping, turn identity, terminal detection
- Goal continuation, sandbox, auth preflight, binary discovery
- MCP attach (`LoadMCP`, `Config.MCPServers`)
- app-server / ACP / exec / tmux paste-submit framing

**Run every backend whose wire you touched.** A Session-wide change
(Goal, `Send`, events) is every Session backend you can authenticate,
not just the one you had in mind. T39: hermetic journeys plus live
Grok and Codex were green while Claude hung on a multi-line
continuation that only the live TUI paste path could show.

**Backend wires.** Each row is one gate variable and the tests it
un-skips. If you touched the surface, the row is what you must run.

| Gate | Surfaces | Must include |
|------|----------|--------------|
| `CLAUDIA_LIVE=1` | Claude Session and Pool | `TestModelObservableLive`, `TestModelNotFoundLiveFailLoud`, `TestAgentReadinessSmoke`, `TestAgentReadinessUntrustedGitWorkdirLive`, `TestAgentReadinessFailureOnDeadProcess`, `TestAgentSendAndWaitForResponse`, `TestT110PastedBriefIsActedOnLive`, `TestAgentMultiTurn`, `TestRunHelper`, `TestCrashSurvival`, `TestRewindSessionLive`, `daemon.TestRewindLive`, `daemon.TestGoalCompleteCheckLive`, `daemon.TestAcquireLive`, `TestPoolAgentEventsLive`, `TestAcquireColdAndReturn`, `TestAcquireDropKillsWindow`, `TestAcquireKeepAliveFor`, `TestAcquireConcurrentDifferentKeys`, `TestAcquireHeldWindowNotReused`, `TestAcquirePoolCapEviction`, `TestAcquireErrorPolicy`, `TestPoolCrashSurvival`, `TestGoalJourneyLiveBackends/claude`, `TestMCPLiveLoadAndSessionSeesMnemo/claude`, `TestMCPHostLiveSeatsSeeMnemo/claude` |
| `CLAUDIA_GROK_LIVE=1` | Grok Session, xAI Realtime | `TestGrokSessionLiveSmoke`, `TestGrokSessionLiveSmokeSteer`, `TestGrokPlanUsageLive`, `grok.TestLiveConnect` (also needs `XAI_API_KEY`), `TestGoalJourneyLiveBackends/grok`, `TestMCPLiveLoadAndSessionSeesMnemo/grok`, `TestMCPHostLiveSeatsSeeMnemo/grok`, `TestMCPExclusiveSessionRoundTrip` |
| `CLAUDIA_CODEX_LIVE=1` | Codex Session | `TestCodexBrokerGrantWriteDefaultLiveSmoke`, `TestCodexSessionLiveSmoke`, `TestCodexGitWriteLiveSmoke`, `TestGoalJourneyLiveBackends/codex`, `TestMCPLiveLoadAndSessionSeesMnemo/codex`, `TestMCPHostLiveSeatsSeeMnemo/codex`, `TestMCPCodexSeatCallsToolLive` |
| `CLAUDIA_BEDROCK_LIVE=1` | Bedrock Task | `TestBedrockTaskLiveSmoke` |
| `CLAUDIA_OLLAMA_LIVE=1` | Ollama Task | `TestOllamaTaskLiveSmoke` |
| `CLAUDIA_JEV_LIVE=1` | Judge (TypeSafe Jev) | `TestJudgeLiveSmoke` |
| `CLAUDIA_CURSOR_LIVE=1` | Cursor Session | `TestCursorSessionLiveSmoke`, `TestCursorSessionLiveSmokeSteer`, `TestCursorSavedSessionResumeLive`, `TestGoalJourneyLiveBackends/cursor`, `TestMCPLiveLoadAndSessionSeesMnemo/cursor`, `TestMCPHostLiveSeatsSeeMnemo/cursor`, `TestMCPExclusiveCursorSessionRoundTrip` |
| `CLAUDIA_OMP_LIVE=1` | Subscription sidecar + broker | `TestT865LiveNonBrokerCannotRead`, `TestT170LiveDirectKeychainACL`, `TestT865LiveBrokerRefreshPlans`, `TestT865LiveRebuiltBrokerRefused`, `TestT865LiveBrokerSmokeLaunchVerbs`, `TestT865LiveSidecarSurvivesJevonsdBounce`, `TestT195LiveSidecarSwitchKeepsConversation` |
| `CLAUDIA_RECOVERY_KEYCHAIN_LIVE=1` | Disposable Keychain recovery | `TestRecoverPlanDisposableKeychainAfterMissedRead` |

**Shared surfaces.** Some wires are not a backend — they are one
mechanism several backends run through, and the table above cannot
carry them: an agent that changed plan-usage fetching or the tmux
paste-submit path would read six backend rows and find nothing about
what it touched. That is exactly the silence T100 was filed for, so
those surfaces get rows keyed by the surface, naming the gate that
un-skips each one.

| Surface | Gate | Must include |
|---------|------|--------------|
| Plan-usage fetching (`PlanUsage`, pacing, the direct-caller path) | `CLAUDIA_GROK_LIVE=1` | `TestGrokPlanUsageLive` — the only backend with a live plan-usage oracle; Claude, Codex and Cursor usage paths are hermetic-only residue |
| Goal continuation across backends | the gate of each backend you touched | `TestGoalJourneyLiveBackends` (per-backend subtests) |
| Broker seat grant, death and reclaim | the gate of each backend you touched, plus `CLAUDIA_NO_BROKER=0` and a running `claudia broker serve` | `TestBrokerReclaimLiveBackends` |
| tmux paste-submit framing for large payloads | `CLAUDIA_LIVE_SEND=1` | `TestT30LargePayloadSubmitsOnRealPath` — its own gate because it spends a turn on a 6400-byte send; `CLAUDIA_LIVE=1` alone does not un-skip it |
| A pasted brief is acted on, not refused as foreign paste (the typed attribution line, `pasteAttribution`) | `CLAUDIA_LIVE=1` | `TestT110PastedBriefIsActedOnLive` — the seat writes a sentinel file named in a brief that reached it wrapped in `<pasted_content>`; the oracle is what the model DID, which no pane frame or hermetic fake can decide |
| MCP attach and host seats | the gate of each backend you touched | `TestMCPLiveLoadAndSessionSeesMnemo`, `TestMCPHostLiveSeatsSeeMnemo`, `TestMCPExclusiveSessionRoundTrip`, `TestMCPExclusiveCursorSessionRoundTrip` |
| The turn-silence bound (`turnSilenceBound`, `cursorPromptSilenceBound`) | `CLAUDIA_LIVE=1`, `CLAUDIA_GROK_LIVE=1`, `CLAUDIA_CURSOR_LIVE=1` | `TestT96MeasureSilenceClaude`, `TestT96MeasureSilenceGrok`, `TestT96MeasureSilenceCursor` — measurement probes that assert nothing, deliberately outside `make live`; run them by hand when the constant is questioned |
| MCP OAuth discovery against a real server | `CLAUDIA_MCP_OAUTH_LIVE=1` | `TestProbeMCPLiveAtlassian` — a vendor probe, deliberately outside `make live`; see `live-gate-exclusions.json` |
| Sidecar tool policy across providers and switching | `CLAUDIA_TOOL_POLICY_LIVE=1` | `TestSidecarToolPolicyLive` — bounded tool effects on all four subscription providers plus a read-only Codex-to-Cursor switch; run `make live-tool-policy` against an explicitly activated isolated broker with `CLAUDIA_TOOL_POLICY_ROOT`, both socket paths, `CLAUDIA_OMP_SPOOL_DIR` under the isolate root, `CLAUDIA_NO_BROKER=0` and `CLAUDIA_OMP_NO_REFRESH=1`. Never use the owner's broker. |
| Physical usage observations and canonical replay | `CLAUDIA_USAGE_LIVE=1` | `TestUsageAccountingLive` — one tiny no-tool prompt on each of Anthropic, Codex, Grok and Cursor, live events/SDK totals and direct/broker history replay. `make live-usage` requires an already activated isolated current-build broker and operator artifact declaration; see `docs/usage-live.md`. Never starts a broker or repairs authentication. |

This table is not maintained by hand alone. `internal/livegate` reads
every live test out of the source under `make gate` and fails when one
is missing from either this table or `make live`'s `-run` expression —
so a live test added without a row here turns the hermetic gate red
(T100). A test that genuinely should not be in one of the two is
recorded, with its reason, in `live-gate-exclusions.json`.

```bash
# the backend you just changed
CLAUDIA_CODEX_LIVE=1 make live

# Session-wide change — all authed Session backends
CLAUDIA_LIVE=1 CLAUDIA_GROK_LIVE=1 CLAUDIA_CODEX_LIVE=1 CLAUDIA_CURSOR_LIVE=1 make live
```

Unset gates skip. CI never sets them. **You are the gate.**

`make live` is exclusive across checkouts on this host (🎯T88). Before
starting any backend tests it locks `$XDG_STATE_HOME/claudia/live.lock`
(or `~/.local/state/claudia/live.lock`). A concurrent invocation refuses
with `live gate busy` and a nonzero exit; it does not report a live RED.
The winner prints `wait 0s`, then holds the lock through the entire
`go test ./...` run. Do not remove the lockfile: an unlocked file is
normal, and deleting it while held defeats the lock. Direct env-gated
`go test` does not participate; use `make live` for the gate.

**Host load is a first-class variable for the Claude row.** The Claude
gate drives a real TUI through tmux, so it is the one row whose result
depends on how busy this machine is. Measured on the live path at load
average ~200 (🎯T101, 2026-09-20):

| Step | Latency |
|------|---------|
| `Start` → `WaitReady` (composer drawn) | **16.6s** |
| `send-keys -l` → the text echoed in the composer | up to **2.4s** |
| `Enter` → the first spinner frame | **1.6s** |

Cold readiness at higher load, measured by `cmd/t108ready` (spawn to a
live composer, no prompt submitted; 🎯T108, 2026-09-21). Load is the
1-minute average at spawn and at ready:

| Load | Spawn → live composer | Longest unchanged pane before live |
|------|------------------------|------------------------------------|
| 200–249 (5 seats) | 15.6s – 23.3s | 5.7s |
| 250–480 (8 seats) | 34.3s – **63.7s** | 12.5s |
| 583 (1 seat) | never: splash held for 126s of a 180s probe | — |

At every load the pane is blank until Claude Code paints its banner and
composer in one frame; most of the latency is before first paint.
`readyOverallTimeout` is **2m**, 1.9x the worst healthy sample. It was
30s, which refused all eight seats above 250.

Read those tables before blaming the submit or readiness path. A
readiness timeout names what the whole wait saw, not only its last
frame:

| Token | Meaning | Whose problem |
|-------|---------|---------------|
| `still_drawing` | pane changed within 30s of the bound, or a composer was drawn | the host |
| `not_started` | pane blank for the whole wait, process alive | the host, if load is high |
| `splash` / `rc_connecting` | composer drawn, not yet live | the host |
| `window_gone` | tmux lost the window mid-startup; the wait ends at once | claude exited or was killed |
| `no_composer` | pane drew something, then sat unchanged 30s+ with no composer ever | a defect: another screen |

Live Claude turns are what this fleet runs on, so load is largely
self-inflicted — `uptime` before the run, and record the number next to
the result.

🎯T101 is why these numbers are here. The submit path used to allow the
pane two samples, 800ms, to show either the payload or turn chrome, and
refused the send as `composer empty after paste (brief never reached
pane)` on the second empty frame — for turns the model went on to run.
Sub-400-byte messages take the typed branch and were the only ones
affected, which is why `TestAgentSendAndWaitForResponse` ("respond with:
ok", 16 bytes) failed while briefs of real size pasted fine. Fixed by
`submitEvidenceTimeout` and by the typed branch taking the same `landed`
evidence the paste branch takes; pinned by `TestT101*` in
`internal/tmuxagent`, against verbatim frames in
`testdata/frame_t101_*.txt`.

**Done is not hermetic green.** Do not achieve a backend-behavior
target, and do not say the work is finished, until the live run is
green — or you have named the skip as residue (no binary, no auth).
A skipped live test is not a pass.

Not this rule: parser fixtures, capability-census tables, docs-only.

## Scratch files stay invisible to the toolchain

Your harness gives you a scratchpad outside this repo. Use it. When
something must live in the checkout, it goes under `_scratchpad/` —
never at the module root, never in a new plain-named directory.

The leading underscore is the whole mechanism: `go vet ./...` and
`go test ./...` skip directories whose names begin with `_` or `.`
(and `testdata`). `.gitignore` does nothing here — the go command does
not read it, so an ignored-but-plainly-named directory is still
compiled. A scratch copy of a library file at the module root declares
`package claudia` a second time and fails vet for every other seat:

```
vet: scratchpad/agent-head.go:62:11: undefined: Provider
```

That is a RED gate that is nobody's defect, and it cost a clean
full-suite citation on 2026-09-20 (T99).

Programs under `_scratchpad/` still build and run by explicit path —
`go run ./_scratchpad/tui-structure-exp` — but wildcards do not reach
them: `./_scratchpad/...` matches no packages. Name the package. A
scratch program carrying its own `go.mod` builds from inside its own
directory with `GOWORK=off`, because the parent `go.work` claims the
directory for this module; that is the workspace, not the underscore,
and it was true under the old name too.

Tree-walking tests use `internal/gowalk.IgnoredDir` rather than a
hand-kept list of directory names, so the suite reads exactly the files
the toolchain compiles. `scratch_invisible_test.go` pins the property:
it drops the incident's file at the scratch root and asserts the gate
stays green, with a throwaway module proving the same file in a
plainly-named directory still goes RED.

## Gates

profile: library
override:
  - pr-workflow: skip
  - ci-green: skip

The owner gate is local `make gate`. It attests the tree it passed on
only from clean committed inputs, running Go and Bun sidecar checks in a
private checkout with `GOWORK=off` and a frozen dependency install. Use
`make gate-checks` for non-attesting WIP diagnosis. Concurrent gate attempts
refuse; a failed run revokes old evidence. The full-runtime profile rejects
legacy attestations that omitted the sidecar tests. See `docs/gate.md`.
The attestation lives in `.git/gate-attestation` (per clone, untracked);
`scripts/hooks/pre-push`
builds, vets, and refuses a push unless that attestation names the tree of
the tip commit going out (earlier commits are not checked; the attestation
is never committed) — it does not re-run the gate, which takes ~25
minutes, longer than GitHub keeps an idle SSH connection.
There is no GitHub Actions CI. `make live` remains a
release-time owner gate for backend-behaviour changes. `/release` on
this repo: commit prep on master, `make gate` (and `make live` if the
diff touched a provider wire), `git push origin master`,
`gh release create`. No prep PR.
