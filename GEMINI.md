# Mazzi Server — Agent Workflow Rules

## Project Overview
- **Stack:** Go (pure stdlib) + embedded Web UI (`//go:embed web/*`).
- **Repository:** `anasx07/mazzi-server` (public, `main` branch protected).
- **Deployment:** Oracle Cloud Always Free ARM64 (`systemd` service `mazzi.service`, port `8787`, reverse-proxied via Caddy HTTPS).
- **Auto-updates:** Pulls GitHub Releases via `MAZZI_GITHUB_REPO=anasx07/mazzi-server` with SHA-256 verification against `checksums.txt`.

## Security Rules (NEVER violate)
- NEVER commit `*.key`, `*.key.pub`, `*.pem`, `.env`, `auth.json`, `data/`, downloaded audio files, or compiled binaries (`*.exe`, `mazzi-server-arm64`, etc.).
- NEVER hardcode API keys, admin passwords, or VPS IP addresses in tracked source files.

## Mandatory Git Workflow (After EVERY Completed Task)
1. **Verify build first:**
   - `go vet ./...`
   - Cross-compile check (`GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build .` and Windows if applicable).
2. **Branch → Commit → Push → PR → Squash-merge:**
   - `main` is protected on `anasx07/mazzi-server` (no direct pushes, no force pushes, no deletions).
   - Always create a short-lived feature branch (`feat/...`, `fix/...`, `chore/...`), commit with a conventional message, push, open a PR with `gh pr create`, and squash-merge into `main`.
3. **Do NOT auto-deploy to `mazzi-vps` via SCP:**
   - Never overwrite `/opt/mazzi/mazzi-server` on `mazzi-vps` automatically unless the user explicitly asks for a manual SSH deploy.
   - Ship changes via **GitHub Release** so the in-app **Update Banner** appears on `mazzi-vps` and the user chooses when to click **Update Now** (just like `3x-ui`).
4. **NEVER bump version numbers before Release approval:**
   - Do **NOT** change version strings during normal feature/fix PRs.
   - Only bump versions **after** the user explicitly approves a Release.
5. **Always ask about Release after completing work:**
   - Once changes are committed/pushed/merged, **always ask the user:**
     > "Bghiti ndir Release jdida (`vX.Y.Z`) f GitHub?"
   - If the user says **yes**:
     1. **Version Bumping Checklist (update ALL places below):**
        - `handlers.go` → `const serverVersion = "X.Y.Z"`
        - `web/index.html` → `#sidebarVersion` (`vX.Y.Z`) and `#topVersion` (`vX.Y.Z`)
     2. Branch → Commit → Push → PR → Squash-merge the version bump to `main`.
     3. Create and push the tag: `git tag vX.Y.Z && git push origin vX.Y.Z`.
     4. Confirm the GitHub Actions workflow (`.github/workflows/release.yml`) succeeds and publishes `linux-amd64`, `linux-arm64`, `windows-amd64.exe`, and `checksums.txt`.
