# Changelog

All notable changes to **Muxarr** are automatically documented in this file via [Release Please](https://github.com/googleapis/release-please) using [Conventional Commits](https://www.conventionalcommits.org/).

## [0.1.0] - 2026-12-18

### Features
- **Single-Pass FFmpeg Execution Planner:** Combines video transcoding (HEVC/AV1, 10-bit, HDR10/HLG preservation), audio language filtering & conversion, stereo compatibility tracks, subtitle filtering, cover-art stripping, and container remuxing into a single pass.
- **Pre-Encode Sample Testing:** Multi-clip size prediction (capped at 15% of source duration for short clips) with automatic low-savings skip, remux-only downgrade, and optional adaptive SSIM/VMAF search.
- **Smoke-Tested Hardware Detection:** Startup synthetic probe for NVIDIA NVENC, AMD AMF, Intel Quick Sync (QSV), Linux VAAPI, and CPU encoders (`libx265`, `libsvtav1`, `libx264`) with 10-bit verification.
- **Hybrid Docker + Native Distributed Workers:** Single binary running in `all-in-one`, `server`, or `worker` mode with direct shared path mapping and automatic HTTP transfer fallback.
- **Incremental SQLite Scanner:** Pure-Go SQLite (WAL mode) indexing that skips unchanged files in milliseconds and re-evaluates profile changes using cached `ffprobe` data.
- **Plex / Jellyfin / Emby Stream Guard & Scheduling:** Auto-pauses new jobs or suspends/resumes live FFmpeg processes during active playback and quiet hours.
- **Embedded Web UI:** Live WebSocket dashboard, library & stream inspector, declarative profile editor, cluster node manager, and settings/schedule controls.
