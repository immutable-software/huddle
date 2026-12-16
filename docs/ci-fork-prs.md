# CI and fork pull requests (IMM-2818, IMM-2945)

Owner decision (2026-12-02, "route 2"): once huddle-go is public, its **pull
request checks run on GitHub Actions hosted runners**. Woodpecker (server
3.21.0, repo 9) runs only pushes to `main` and the manual deploys. A fork PR
then runs on a throwaway VM with no secrets and a read-only token, and never on
the homelab.

Why not keep fork PRs on Woodpecker: a fork PR ships its own `.woodpecker.yml`,
so nothing in the file can restrict it, and Woodpecker 3.21 has no way to keep a
fork PR off the shared trusted agents (task labels can pin an agent to a repo,
but nothing makes the system agents refuse one repo's PRs, and
`require_org_agents` would stall every repo in org 1). Pipeline pods also run in
the `woodpecker` namespace, where a fork chooses its own volumes and
`serviceAccountName` (see IMM-2829's blocker comment: the Woodpecker server
database PVC, the deployer service accounts). The fallback, an admission guard
plus a dedicated agent, is written on the homelab branch
`ci/imm-2945-isolated-agent` (commit 126f6d2) and stays unapplied.

## The workflow

`.github/workflows/pr.yml` holds the 12 pull request checks, carried over from
the Woodpecker `pull_request` steps that IMM-2984 removed, with the same
commands, shards and tool versions (Go from `go.mod`, Node 22.23.4,
pnpm through corepack at each lockfile's `packageManager`). The job name equals
the Woodpecker step name, because branch protection requires checks by job name.

| Former Woodpecker step | Actions job | Notes |
|---|---|---|
| `test-db-1`, `test-db-2` | same names | `scripts/ci-go-shard.sh ./db N 2` |
| `test-server-1`, `test-server-2` | same names | `scripts/ci-go-shard.sh ./server N 2` |
| `test`, `test-race` | same names | |
| `lint`, `sqlc-drift` | same names | sqlc binary built into the runner temp dir |
| `ui-test-1`, `ui-test-2`, `ui-check` | same names | `ui` and `proto` copied to the runner temp dir first, as Woodpecker does |
| `harness-claude` | same name | `WIRE_TS_MODE=compare` |

The `cline-scripts` and `check-coding-image` checks left with the catalog images (IMM-3091): they run in [huddle-containers](https://github.com/andrewmyhre/huddle-containers) now. If branch protection is turned on, it must not require them here.

Differences from Woodpecker, all deliberate:

- The Woodpecker main pipeline has a `warm-go` step (IMM-3473, no Actions
  job: `cache-warm.yml` below does the same job there). It runs
  `scripts/ci-go-warm.sh`, which compiles the db, server and `-race` db test
  binaries once into the shared `ci-cache` Go cache, and test-db-1/2,
  test-server-1/2 and test-race wait for it, so they only link and run instead
  of each compiling the same packages at the same time. `test` and `lint` do
  not wait, and publish-charts' `depends_on` is unchanged. Before it, the
  last ten green main pipelines (392-425) spent 92-148s compiling before the
  first test line in those steps; the saving is unmeasured until new main
  pipelines run.
- No `ci-cache` volume and no `ci-cache-guard.sh`. The Go module and build
  caches are warmed from main (IMM-3426): `.github/workflows/cache-warm.yml`
  runs on push to main (and `workflow_dispatch`), builds, compiles every test
  binary (`go test -run XXX_NONE ./...`), vets and compiles `-race` for `./db`,
  and saves `~/.cache/go-build` plus `~/go/pkg/mod` with `actions/cache/save`,
  one cache per flavor so they do not evict each other: `mod` (the `changes`
  job), `plain` (every other Go job) and `race` (`test-race`). Key
  `go-<os>-<go version>-<flavor>-<go.sum hash>-<sha>`. The PR Go jobs use
  `setup-go` with `cache: false` and `actions/cache/restore` (never save),
  matching the newest entry by prefix; caches saved on main are readable by
  PRs, and PR scopes no longer save 100 MB each. A push that changed no `*.go`,
  `go.mod` or `go.sum` skips the warm steps. A miss only costs a compile.
  The saving is unmeasured until a PR runs after the first main push (expected
  70-110s off the median, ci-speed-review section 6 item 1). The pnpm store is
  not cached (each job installs fresh).
- Postgres 18.6-alpine and Redis 8.10-alpine are started by
  `scripts/ci-actions-services.sh` with `docker run`, not as `services:`,
  because service containers cannot take `max_connections=300` or
  `--requirepass`. `HUDDLE_TEST_*` point at them with a fixed throwaway
  password. They are plain `env:` values, not secrets: the runner VM is
  discarded.
- Every job has `if: github.event.repository.private == false ||
  github.event_name == 'workflow_dispatch'`, so the private repo spends no
  Actions minutes until publish, and a manual run still works.
- Jobs pass quickly on what a PR did not change (IMM-3341, IMM-3345,
  IMM-3429). There is no serial `changes` job: each job decides by itself.
  After checkout (`fetch-depth: 2`, the merge commit and its base) and, for
  the Go groups that need `go list`, `setup-go`, its `Changes` step runs
  `scripts/ci-changes.sh` for the job's own group (`CI_CHANGES_GROUPS`) and
  writes `<group>=true|false` to `$GITHUB_OUTPUT`. The script diffs the merge
  commit against its base (`HEAD^1`, the same base IMM-3365 keeps for
  Woodpecker). Then `Unaffected` runs only when the group is `false`, and
  every later step (cache restore, services, the real work) only when it is
  not, so an unaffected job concludes Success in seconds and shows green
  rather than skipped, and every required check name stays reported. The
  `Changes` step has `continue-on-error: true` and the gates are `!= 'false'`,
  so a failed decision (empty output) runs every step. An unaffected Go job
  pays checkout and `setup-go` (about 12s) instead of waiting for a prefix
  job. The Go test groups (`server`, `db`, `test`, `rest`) are the local
  packages in `go list -deps -test` of the packages the job tests, computed at
  run time, plus fixed lists of the non-Go files those tests read; the
  script's header says what selects each group. A change to a workflow or a
  `scripts/ci-*` file, and every `workflow_dispatch`, runs everything
  (`.woodpecker.yml` does not: only the root package's pipeline tests read
  it, so it selects `test`; IMM-3430). There is no workflow-level `paths:`,
  since a required check that never starts blocks the merge.
- The `test` job's inputs are narrow (IMM-3430). It is one job (one required
  name) with two groups: `test` is its whole input list and `rest` is the
  packages other than the root one. A docs-only change, or `llms.txt` or a
  root file no test reads, selects neither, so the job succeeds in seconds;
  only the docs a test reads select it (`docs/public/`, `docs/install.md`,
  `docs/roles.md`). A chart or `deploy/` change selects `test` but not
  `rest`, so the job runs only `go test .` (the root package's chart render
  and pipeline tests); `rest` is selected only by the few chart and deploy
  files other packages read. When nothing selects `test`, the job still
  runs the scrub test (`go test -run '^TestScrub' .`), which scans the whole
  tree, so a docs-only PR cannot bring a scrubbed value back.
  `TestCIChangesCoversTestReads` (`ci_changes_test.go`) fails when a Go test
  reads a non-Go path that would not select its job: add the path to the
  group's list in the script. `TestCIChangesSelection` pins the selection
  rules and `TestPRWorkflowChanges` pins each job's group and step gating.
- The Woodpecker check steps on a push to `main` do the same (IMM-3345):
  after the cache guard each runs
  `if sh scripts/ci-unchanged.sh <group>; then exit 0; fi`, which asks
  `ci-changes.sh` about the range from a base commit to this one. The base is
  the last commit where this step passed (IMM-3365), not the previous
  pipeline, which is often still running or aborted when pushes come in quick
  succession. The last command of each such step is `sh scripts/ci-pass.sh`;
  it runs only if every earlier command passed and, on a push to `main`,
  writes `CI_COMMIT_SHA` atomically to
  `/ci-cache/ci-pass/<repo>/<step name>` (`CI_PASS_DIR` overrides the
  directory), so the shards are tracked separately. Base order: (1) that
  record, if it is an ancestor of this commit (Woodpecker clones shallow, `depth: 50`,
  IMM-3472; when the record is older, `ci-unchanged.sh` runs `git fetch
  --deepen=50` up to four times, then `--unshallow`, and the step runs if the
  commit still cannot be found. Recent bases are 1-8 commits back. The fetch is
  anonymous, since the clone plugin's credentials do not reach later steps
  and the repository is public); (2) else the previous pipeline's commit
  (`CI_PREV_COMMIT_SHA`) if it was a successful push; (3) else the step runs.
  An early exit moves the record to this commit; a step that runs, fails or
  is cancelled leaves it alone; parallel pipelines are last writer wins.
  Each step logs the base used and why. The `build-*`, `publish-charts` and
  `bump-prod-pins` steps never exit early, so every main commit still builds
  and publishes its images and charts. `TestCheckStepsSucceedEarly`,
  `TestCIUnchangedScript` (`pipeline_test.go`), `TestCIUnchangedPassRecord`
  and `TestCIPassScript` (`ci_pass_test.go`) pin this.

Security properties, pinned by `TestPRWorkflowSecurity` in
`pr_workflow_test.go`: triggers are exactly `pull_request` and
`workflow_dispatch` (never `pull_request_target`, which runs fork code with a
write token); top-level `permissions: contents: read` and no per-job override; no
`secrets.` reference; every `uses:` pinned to a 40-hex commit SHA with a version
comment; the public-or-dispatch condition on every job; and superseded runs per
PR are cancelled. `TestPRWorkflowJobs` pins the job names (the 14 checks plus `changes`), so a check cannot
be dropped or renamed unnoticed, and `TestNoWoodpeckerPullRequestTrigger` pins
that `.woodpecker.yml` names no `pull_request` event.
Updating a pinned action means looking up the new tag's SHA
(`git ls-remote https://github.com/<owner>/<repo> refs/tags/<tag>`) and
changing both the SHA and the comment.

## CI images and their mirrors (IMM-3210)

Docker Hub outages (HTTP 500 from `registry-1.docker.io`, then `auth.docker.io`
timeouts) failed the database jobs of PR #173 three times on 2026-12-11. Owner
decision (2026-12-11): the PR checks pull their Docker Hub images from **GHCR**,
and Woodpecker from **the cluster registry**.

**The list.** `ci/mirror-images.txt` holds every Docker Hub image CI pulls, one
per line:

```
<Docker Hub source>:<tag>  <source digest>  <mirror repository>
docker.io/library/postgres:18.6-alpine sha256:9ba5... ghcr.io/andrewmyhre/ci-mirror/postgres
```

The mirror is `<mirror repository>:<tag>`, copied from `<source>@<digest>` (not
the moving tag) with `crane copy`, which keeps the manifest bytes, so the
mirror's digest is the source digest. CI names it as
`<mirror repository>:<tag>@<digest>`.

| Mirror prefix | Used by | Images | Filled by |
|---|---|---|---|
| `ghcr.io/andrewmyhre/ci-mirror/` (public packages, anonymous pull) | `pr.yml`, `scripts/ci-actions-services.sh`, the kind node image of `chart-install` | postgres, redis, kindest-node | `.github/workflows/ci-mirror.yml` |
| `registry.registry.svc.cluster.local:5000/ci-mirror/` (plain HTTP) | `.woodpecker.yml` step images | golang, node, buildkit, plugin-git | Woodpecker step `mirror-ci-images` |

The references were switched in a second change, after the mirror jobs, so
that change must merge only once the first `ci-mirror` run and the one-time
steps below are done; before that, CI cannot pull its images.

GitHub-hosted runners cannot reach the cluster registry (LAN only, plain
HTTP), hence two mirrors. The cluster name is the one the nodes' containerd
already maps to the registry NodePort over HTTP (the homelab `k8s_node` role's
`registry_aliases`), so the kubelet pulls it with no credential and the public
repo names no LAN address.

**Both mirrors** run `scripts/ci-mirror-images.sh <mirror prefix>`, which copies
the lines under that prefix, reads each mirror's digest back and fails on a
mismatch. A failed copy or digest read is reported and the script goes on to
the next image, then exits non-zero once the whole list has been tried. It
also prints a note when a Docker Hub tag has moved past the pinned
digest; it never follows a tag.

- `ci-mirror.yml` (GitHub): `workflow_dispatch`, weekly (Monday 05:23 UTC) and a
  push to `main` that changes the list, the script or the workflow. Never on a
  pull request. Its one job has `contents: read` and `packages: write` (the
  built-in token, no secret), runs only in `andrewmyhre`'s repository, installs
  crane with `go install` (checksummed by the Go module mirror) and logs in to
  GHCR with the job token. `TestCIMirrorWorkflowSecurity` pins this and
  `TestCIWorkflowSet` pins that pr.yml and ci-mirror.yml are the only workflows.
- `mirror-ci-images` (Woodpecker): runs on a push to `main` that changes the
  list or the script (`path:` filter), beside the other steps
  (`depends_on: []`); nothing waits for it, so it does not change what
  `publish-charts` publishes. It has `failure: ignore`: a failed mirror (Docker
  Hub down, say) shows as failed but blocks nothing, so the later stages,
  `build-harness-cli` and `publish-charts` included, still run. It
  builds crane into `ci-cache` once, as `publish-charts` does helm, and pushes
  with `--insecure` (plain HTTP, no credential). It cannot run on a manual
  event, because the manual pipeline is the prod gate (`bump-prod-pins`).
  **Bootstrap:** its own image is `docker.io/library/golang:1.26@<digest>`
  straight from Docker Hub, never the mirror it fills, so the first run on an
  empty registry works; the node keeps that image cached after the first pull.

`ci_mirror_test.go` checks the list's format and that no CI file
(`.woodpecker.yml`, `.github/workflows/*`, `scripts/ci-*.sh`, by `image:`,
`node_image:` and `docker run`) pulls a Docker Hub image the list does not
mirror, or a mirror reference that is not `<mirror>:<tag>@<digest>` of a line.

**Adding or bumping an image** is two merges, because a reference to a mirror
that does not exist yet fails CI:

1. Add the line (for a bump, a second line with the new tag and digest; keep
   the old one). Find the digest with `crane digest docker.io/<path>:<tag>`
   (or the `Docker-Content-Digest` header of the registry API). Merge to main:
   `ci-mirror.yml` and `mirror-ci-images` copy it. For a GHCR image, run
   `ci-mirror` by hand if the push run was skipped.
2. Switch the reference in pr.yml, the script or .woodpecker.yml to
   `<mirror>:<tag>@<digest>` and drop the old line.

**One-time steps (owner)**

1. **GHCR package visibility.** A package pushed by a workflow in a personal
   account starts private, and there is no API to change a package's
   visibility, so after the first `ci-mirror` run: github.com, your profile,
   Packages, each of `ci-mirror/postgres`, `ci-mirror/redis` and
   `ci-mirror/kindest-node`, Package settings, Change visibility, Public. Then
   check an anonymous pull: `docker logout ghcr.io; docker pull
   ghcr.io/andrewmyhre/ci-mirror/redis:8.10-alpine`. A package created by
   this repository's workflow is linked to it with write access; if a later
   run gets `403`, add the repository under Package settings, Manage Actions
   access, with the Write role. Do the same for any image added later.
2. **Seed the cluster registry.** `mirror-ci-images` runs when a push to main
   changes the list or the script, so the merge that adds the list seeds it.
   A failed run is ignored by the pipeline, so check its log. If it failed or
   the registry was wiped, push any change to the list (a comment is
   enough). By hand from a host that reaches the registry, the same works
   with `sh scripts/ci-mirror-images.sh
   registry.registry.svc.cluster.local:5000/ci-mirror/ --insecure` (crane
   on PATH). Check with
   `curl http://registry.registry.svc.cluster.local:5000/v2/ci-mirror/golang/tags/list`.
3. **The Woodpecker clone image stays on Docker Hub.** Woodpecker passes the
   repository's credentials only to trusted clone plugins
   (`WOODPECKER_PLUGINS_TRUSTED_CLONE`, whose default names Docker Hub's
   `plugin-git`; unverified on this server), so the clone keeps
   `docker.io/woodpeckerci/plugin-git:2.12.1` until the server setting names the
   mirror too (homelab Woodpecker values). The mirror is filled now so that
   switch is a one-line change.

Not mirrored yet: the Dockerfile base images under `deploy/` (`golang`, `node`,
`busybox`, `nginx-unprivileged`), which the shared buildkitd pulls during the
`build-*` steps, and the `deploy/test-services` images, which the cluster
pulls when they are deployed.

## Publish-time checklist (owner)

Do these before, or at the moment of, making the repo public. Items 1 to 4 are
settings that nothing in the repo can do; 5 to 8 are follow-ups and checks.
Item 5 is done (IMM-2984).

1. **Turn off pull request events for Woodpecker repo 9.** The 3.21 UI has no
   "Pipeline events" section; the owner found none on 2026-12-03. Use the API:
   `PATCH /api/repos/9` with `{"allow_pr": false}`, then read it back with
   `GET /api/repos/9`. `GET` returned `"allow_pr": true` on 2026-12-03, so the
   field exists under that name. Do this only once the GitHub Actions checks
   are green, because until then the Woodpecker PR pipelines are the only PR
   checks. Keep `require_approval` at `forks` or stricter; never `none`, which
   would run a fork's PR with the test secrets unapproved. This is the real
   gate: a fork controls its own
   `.woodpecker.yml`, so file-side `when:` filters protect nothing.
   Woodpecker has no variable telling a fork PR from a same-repo PR.
2. **GitHub, Settings, Actions, General, "Fork pull request workflows from
   outside collaborators":** "Require approval for all outside collaborators".
3. **Same page, "Workflow permissions":** "Read repository contents and
   packages permissions" (read-only default `GITHUB_TOKEN`), and leave "Allow
   GitHub Actions to create and approve pull requests" off.
4. **Branch protection on `main`:** require status checks, by job name: the 14
   jobs in the table above. Require branches up to date if wanted.
   `.github/CODEOWNERS` names `andrewmyhre` as owner of every path, so with
   "Require review from Code Owners" on, only that account's approval counts.
   That rule also blocks the `kit-pai-app` bot's own merges, so either leave
   reviews unrequired (CODEOWNERS then only requests the review) or add the
   app to the rule's bypass list.
5. **Follow-up PR (done, IMM-2984):** every `event: pull_request` entry is gone
   from `.woodpecker.yml` and `TestNoWoodpeckerPullRequestTrigger` guards it
   (replacing `TestPullRequestStepsExposure`), so a later re-enable of PR events
   cannot run any step. Woodpecker keeps push to `main` and manual only. The
   check steps remain as push-to-main checks.
6. **Keep the fallback:** homelab branch `ci/imm-2945-isolated-agent`, if PRs are
   ever to run on Woodpecker again.
7. **Land tooling:** the dispatcher's land tooling switches from Woodpecker PR
   pipelines to GitHub checks (outside this repo).
8. **Verify:** run the workflow by hand (`workflow_dispatch` on `main`) and
   confirm every job passes. The issue is done when that run is green.

## Until publish (history)

This section describes the period before IMM-2984, when the repo was private and
the Woodpecker `pull_request` steps were the PR checks. It no longer applies:
those steps are removed. Kept as the record of what they could reach
(`TestPullRequestStepsExposure`, since replaced by
`TestNoWoodpeckerPullRequestTrigger`).

- Steps on `pull_request`: the 14 listed above. No `build-*` or `deploy-*` step.
- Secrets read: `HUDDLE_TEST_DATABASE_URL`, `HUDDLE_TEST_REDIS_ADDR`,
  `HUDDLE_TEST_REDIS_PASSWORD` (throwaway test services,
  `deploy/test-services`). Repo secrets are limited to the `push` event on the server.
- They mounted the shared `ci-cache` volume read-write; `build-*` and `publish-charts`
  do not. (There are no deploy steps since IMM-3126; dev and prod deploy
  through ArgoCD from the published charts.)
- Read on 2026-11-26 through the API: `require_approval: "forks"`,
  `trusted: {network: false, volumes: true, security: false}`. Keep approval on
  while any outside PR can arrive; an approver must read the PR's
  `.woodpecker.yml` diff, not only the code.
