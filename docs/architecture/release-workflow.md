# Release workflow

Moved out of `CLAUDE.md`.

## CI/CD (GitHub Actions)

On pull requests and pushes to `main`, the workflow runs sharded Go tests, Go checks (including SDK checks and builds), `go vet`, lint and ratchet jobs. Cross-repository contract conformance is gated to `workflow_dispatch`; it is not part of ordinary PR CI and currently requires repository-scoped consumer access secrets.

On tag push (`v*`): builds binaries for linux/darwin (amd64/arm64), categorizes commits into Features/Fixes/Security/Improvements/Docs, creates a GitHub Release with download links and SHA256 checksums.

## Creating a Release

A release goes through a pull request, never a direct push to `main` (see Branch Rules). Run from a checkout of the current `main`:

```bash
make release TAG=v1.0.1 TICKET=123   # 1. opens a PR bumping VERSION and CHANGELOG.md
# ... merge the PR once Go and Lint are green ...
make release-tag TAG=v1.0.1          # 2. tags the merged commit and pushes the tag
```

`scripts/release.py` does both steps (`prepare`, `tag`; tests in `scripts/test_release.py`, run by CI):

| Step | What it does |
|------|-------------|
| `prepare` | Requires a clean checkout at the remote's `main` and an unused tag, builds, groups the commits since the previous tag by type (feat, fix, security, refactor/perf, docs) into a `CHANGELOG.md` entry, bumps `VERSION`, pushes `release/<tag>` and opens the PR |
| `tag` | Requires the bump merged, a `CHANGELOG.md` entry for the tag and the `Go` and `Lint` jobs green on the merge commit (advisory jobs do not gate), then creates the annotated tag and pushes it |

The release helper uses the remote named by `UNDAKIT_RELEASE_REMOTE` (default `undakit-upstream`) and derives the GitHub repository from that remote, rather than using `origin`. In a normal clone, configure that remote before running the helper:

```bash
git remote add undakit-upstream https://github.com/Senumi-Systems/undakit-engine.git
```

If it already exists, verify its URL with `git remote -v` instead of adding a duplicate.

Pushing the tag starts the Release workflow:
- Builds `undakit-linux-amd64`, `undakit-darwin-amd64`, `undakit-darwin-arm64` with SHA256 checksums
- Creates a GitHub Release with categorized release notes and download links
- Builds the Engine-only Docker image and publishes `ghcr.io/senumi-systems/undakit-engine:<version>`, `:v<version>` and `:latest`

## Version File

`VERSION` at the repo root holds the current version (e.g., `0.2.0`). `make release` bumps it in the release PR. The `go.mod` uses `go 1.25.0` (gin v1.12.0 requires it). CI uses `golangci-lint run ./...` for linting across all packages.

## Branch Rules (set in GitHub Settings → Rules → Rulesets)

- Require PR before merging to `main`
- Require status checks (`Go`) to pass
- Block force pushes
- Require linear history (rebase/squash, no merge commits)

No ruleset or branch protection is configured on GitHub today; the merge rule in Agent Rules is enforced by process.

## Container Release

On a `v*` tag, the GitHub Release workflow builds and publishes the image to GitHub Container Registry.

```bash
# 1. Build with version injected via ldflags
VSN=$(cat VERSION)
docker build --build-arg VERSION=$VSN -t undakit:$VSN .

# 2. Test locally
docker run -d --name undakit-test -p 8001:8000 \
  -e UNDAKIT_DB_TYPE=mysql \
  -e CONSOLE_EMAIL=admin@undakit.local -e CONSOLE_PASSWORD=undakit123 \
  undakit:$VSN
curl -s http://localhost:8001/api/v1/ping
# {"message":"pong","version":"0.5.0-alpha.3"}
docker stop undakit-test && docker rm undakit-test

docker tag undakit:$VSN ghcr.io/senumi-systems/undakit-engine:$VSN
```

**Image:** `ghcr.io/senumi-systems/undakit-engine` — MySQL is the primary self-host path; PostgreSQL and LibSQL have partial coverage. Tag releases from the repository workflow to publish versioned and `latest` tags.

**Dockerfile** (`/Dockerfile`): Multi-stage — Go build (CGO_ENABLED=0, ldflags for version), then Alpine runtime. The image contains the Engine only; the UI is deployed separately. `build-arg VERSION` sets the version string returned by `/api/v1/ping`.
