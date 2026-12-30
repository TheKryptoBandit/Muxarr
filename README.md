# Muxarr

A lean, single-binary, Docker-first replacement for Tdarr written in **Go + embedded React/Tailwind**.

### Why Muxarr?
- **Single-Pass FFmpeg Execution:** Combines video transcoding, audio language filtering & conversion, stereo compatibility tracks, subtitle filtering, cover-art stripping, HDR10/HLG preservation, and container remuxing into **one** `ffmpeg` pass — zero multi-pass temp rewrites.
- **Pre-Encode Sample Testing:** Encodes 3 short representative clips (~3–8 seconds) before committing to a full encode. Skips files predicted to save less than your threshold (or automatically downgrades to fast stream-copy remux). Optional **adaptive SSIM / VMAF search** finds the highest compression that stays visually transparent. Sampling is capped at 15% of a file's runtime, so short clips get fewer/shorter samples (or skip sampling and rely on the post-encode size check), while full-length movies and episodes are unaffected.
- **Tiny Footprint & Instant Incremental Scans:** ~15–25 MB idle RAM with pure-Go SQLite (WAL mode). Unchanged files matching `(size, mtime, rule_hash)` are skipped in milliseconds without re-probing your NAS.
- **Hybrid Docker + Native Multi-OS Cluster:** Run the Server (and embedded local worker) in Docker on Linux (with effortless Intel QSV/Arc/VAAPI via `/dev/dri` or NVIDIA NVENC), and attach extra Windows or Linux desktops as **zero-dependency native binaries** — completely avoiding Windows Docker Intel GPU passthrough pain.
- **Dual File-Access Modes:** Uses direct shared NAS paths (with per-worker path mapping) when mounted, or falls back seamlessly to **HTTP streaming transfer** for remote PCs without NAS mounts.
- **Plex / Jellyfin / Emby Stream Guard & Scheduling:** Automatically holds new jobs or suspends/resumes active `ffmpeg` processes (`SIGSTOP`/`SIGCONT` on Linux, `NtSuspendProcess`/`NtResumeProcess` on Windows) while users are watching.

---

## Quick Start

### 1. Docker (Recommended for Linux / Unraid / TrueNAS)
Edit the `/media` mount in `docker-compose.yml` and run:
```bash
docker compose up -d --build
```
Open **http://localhost:8265**.

- **Intel Quick Sync (iGPU / Arc) & AMD VAAPI on Linux:** Enabled by default via `/dev/dri:/dev/dri` using `jellyfin-ffmpeg7`.
- **NVIDIA NVENC:** Uncomment the `deploy.resources.reservations.devices` block in `docker-compose.yml`.

### 2. Native Windows or Linux (Server or Remote Worker)
Build cross-platform binaries (`dist/muxarr-windows-amd64.exe`, `dist/muxarr-linux-amd64`, `dist/muxarr-linux-arm64`):
```powershell
.\scripts\build.ps1
```

**Inspect detected hardware encoders (smoke-tested):**
```powershell
.\dist\muxarr-windows-amd64.exe probe
```

**Run All-in-One locally:**
```powershell
.\dist\muxarr-windows-amd64.exe --mode=all-in-one --listen=:8265
```

**Join a Windows PC as a Remote Worker (uses local Intel QSV / NVIDIA NVENC / AMD AMF directly!):**
```powershell
# With NAS mounted at Z:\media:
.\dist\muxarr-windows-amd64.exe --mode=worker `
  --server=http://192.168.1.10:8265 `
  --token=<TOKEN_FROM_NODES_PAGE> `
  --gpu-slots=2 --cpu-slots=1 `
  --path-map="/media=Z:\media"

# Or without mounting the NAS (automatic HTTP transfer fallback):
.\dist\muxarr-windows-amd64.exe --mode=worker `
  --server=http://192.168.1.10:8265 `
  --token=<TOKEN_FROM_NODES_PAGE> `
  --transfer=http
```

## Built-In Optimization Profiles
1. **Balanced 10-bit HEVC (Default)** — Auto-HW 10-bit HEVC, HDR10 preserved, 3-clip sample test (10% min savings), keep `eng`/`und` audio & subs, clean MKV remux.
2. **Max Compression AV1** — 10-bit AV1 (`av1_qsv` / `av1_nvenc` / `libsvtav1`), Opus cleanup for lossless audio, 15% savings gate.
3. **Quality-Targeted HEVC (SSIM 0.985)** — Adaptive SSIM calibration on sample clips to maximize savings without visible loss.
4. **Fast Remux & Stream Cleanup** — Zero video re-encode (`-c:v copy`), strips extra languages & cover art at disk speed.
5. **Dry-Run Savings Audit** — Scans & sample-tests your library to project exact GB savings without modifying any files on disk.

---

## Automated Builds, Releases & Changelogs

This repository uses **GitHub Actions** + **Release Please** with [Conventional Commits](https://www.conventionalcommits.org/):

- **CI (`.github/workflows/ci.yml`):** Runs on every push/PR to `main` — builds the embedded React UI, runs `go vet`, executes unit + real-FFmpeg E2E tests (`-race`), and validates `docker/Dockerfile`.
- **Automatic Changelogs & Releases (`.github/workflows/release-please.yml`):**
  1. Commit using Conventional Commits (`feat: ...`, `fix: ...`, `perf: ...`, `docs: ...`).
  2. Release Please automatically opens & maintains a **Release PR** that bumps `internal/config/config.go`, `web/package.json`, and updates `CHANGELOG.md`.
  3. Merging the Release PR automatically tags the release, publishes the GitHub Release notes, cross-compiles **Windows amd64 / Linux amd64 / Linux arm64** binaries + `SHA256SUMS.txt`, and pushes multi-arch Docker images to `ghcr.io/<owner>/<repo>:latest` & `:vX.Y.Z`.
- **Manual Tag Fallback (`.github/workflows/tag-release.yml`):** Pushing any `v*.*.*` tag (e.g., `git tag v0.1.0 && git push origin v0.1.0`) also builds and publishes all binaries, checksums, release notes, and multi-arch Docker images.

> **One-time GitHub repo setting:** Under **Settings → Actions → General → Workflow permissions**, enable **Read and write permissions** and check **Allow GitHub Actions to create and approve pull requests**.

