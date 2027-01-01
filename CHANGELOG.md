# Changelog

All notable changes to **Muxarr** are automatically documented in this file via [Release Please](https://github.com/googleapis/release-please) using [Conventional Commits](https://www.conventionalcommits.org/).

## [0.1.1](https://github.com/TheKryptoBandit/Muxarr/compare/v0.1.0...v0.1.1) (2027-01-01)


### Bug Fixes

* prevent Intel QSV/VAAPI transcode hangs and add stall recovery ([260bb66](https://github.com/TheKryptoBandit/Muxarr/commit/260bb663df0981d76729fea8adebe9ca231b60a5))

## [Unreleased]

### Bug Fixes
- **Intel QSV / VAAPI Pipeline Stability & 4K Performance:** Fixed Intel Quick Sync (`hevc_qsv` / `av1_qsv`) and VAAPI FFmpeg flag generation to initialize hardware devices based on the worker's OS (not the server's OS), derive Linux QSV cleanly from VAAPI (`vaapi -> qsv`), allocate explicit GPU surface pools (`hwupload=extra_hw_frames=64`), bound async queue depth (`-async_depth 4`), signal `main10` for 10-bit HEVC QSV, and enable safe QSV hardware decoding (excluding 10-bit H.264 Hi10P) to eliminate single-digit FPS CPU bottlenecks and mid-encode Intel Arc A310 surface deadlocks.
- **FFmpeg Stall Watchdog & Pipe/Process-Group Safety:** Added a pause-aware inactivity watchdog to `RunEncode` (5-minute stall timeout) and a 10-minute timeout to `runSimpleFFmpeg` (sample testing, SSIM, VMAF) that forcefully terminates the entire FFmpeg process group/tree on hang or cancellation. Fixed `wg.Wait()` ordering before `cmd.Wait()` per Go's `os/exec` pipe contract and decoupled HTTP progress reporting into a non-blocking latest-update dispatcher so slow server responses cannot backpressure FFmpeg's stdout pipe.
- **Completion Retries & Server-Side Stuck-Job Recovery:** Added exponential-backoff retries (5 attempts) to worker job completion reporting, added an `updated_at` timestamp column to the `jobs` table (with automatic SQLite migration), extended the server reaper to fail and requeue stalled jobs with no progress updates for 20 minutes (respecting Stream Guard pauses), and widened the canceled-job delivery window from 2 to 30 minutes.

## [0.1.0] - 2026-12-18

### Features
- **Single-Pass FFmpeg Execution Planner:** Combines video transcoding (HEVC/AV1, 10-bit, HDR10/HLG preservation), audio language filtering & conversion, stereo compatibility tracks, subtitle filtering, cover-art stripping, and container remuxing into a single pass.
- **Pre-Encode Sample Testing:** Multi-clip size prediction (capped at 15% of source duration for short clips) with automatic low-savings skip, remux-only downgrade, and optional adaptive SSIM/VMAF search.
- **Smoke-Tested Hardware Detection:** Startup synthetic probe for NVIDIA NVENC, AMD AMF, Intel Quick Sync (QSV), Linux VAAPI, and CPU encoders (`libx265`, `libsvtav1`, `libx264`) with 10-bit verification.
- **Hybrid Docker + Native Distributed Workers:** Single binary running in `all-in-one`, `server`, or `worker` mode with direct shared path mapping and automatic HTTP transfer fallback.
- **Incremental SQLite Scanner:** Pure-Go SQLite (WAL mode) indexing that skips unchanged files in milliseconds and re-evaluates profile changes using cached `ffprobe` data.
- **Plex / Jellyfin / Emby Stream Guard & Scheduling:** Auto-pauses new jobs or suspends/resumes live FFmpeg processes during active playback and quiet hours.
- **Embedded Web UI:** Live WebSocket dashboard, library & stream inspector, declarative profile editor, cluster node manager, and settings/schedule controls.
