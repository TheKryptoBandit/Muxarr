package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/muxarr/muxarr/internal/config"
	"github.com/muxarr/muxarr/internal/db"
	"github.com/muxarr/muxarr/internal/models"
	"github.com/muxarr/muxarr/internal/scanner"
	"github.com/muxarr/muxarr/internal/server"
	"github.com/muxarr/muxarr/internal/worker"
)

func TestDistributedServerAndHTTPWorkerEndToEnd(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed")
	}

	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "data")
	srvScratch := filepath.Join(tmp, "srv-scratch")
	wrkScratch := filepath.Join(tmp, "wrk-scratch")
	mediaDir := filepath.Join(tmp, "media")
	_ = os.MkdirAll(mediaDir, 0o755)
	_ = os.MkdirAll(srvScratch, 0o755)
	_ = os.MkdirAll(wrkScratch, 0o755)

	// 1. Create a real H.264 MP4 with 2 audio tracks (eng + spa).
	srcFile := filepath.Join(mediaDir, "test_clip.mp4")
	gen := exec.Command("ffmpeg",
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc2=size=480x270:rate=24:duration=10",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=10",
		"-f", "lavfi", "-i", "sine=frequency=660:duration=10",
		"-map", "0:v:0", "-map", "1:a:0", "-map", "2:a:0",
		"-c:v", "libx264", "-preset", "ultrafast", "-crf", "14",
		"-c:a", "aac", "-b:a", "192k",
		"-metadata:s:a:0", "language=eng",
		"-metadata:s:a:1", "language=spa",
		srcFile,
	)
	if out, err := gen.CombinedOutput(); err != nil {
		t.Fatalf("generate test clip failed: %v\n%s", err, string(out))
	}

	// 2. Boot Muxarr server on httptest.Server.
	srvCfg := config.Default()
	srvCfg.Mode = models.ModeServer
	srvCfg.DataDir = dataDir
	srvCfg.ScratchDir = srvScratch
	srvCfg.AuthToken = "test-cluster-secret"

	store, err := db.Open(dataDir, srvCfg.AuthToken, srvScratch)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer store.Close()

	srv := server.New(srvCfg, store)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Verify embedded Web UI is served at root.
	uiResp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	uiResp.Body.Close()
	if uiResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for embedded UI, got %d", uiResp.StatusCode)
	}

	// 3. Create a fast deterministic CPU profile (ensures reliable compression on synthetic video).
	prof := models.Profile{
		Name: "E2E Test HEVC",
		Video: models.VideoRules{
			Enabled:           true,
			TargetCodec:       "hevc",
			BitDepth:          "8bit",
			HDRPolicy:         "preserve",
			QualityPreset:     "compact",
			EncoderPreference: "cpu",
			SkipIfTargetCodec: true,
			MinSavingsPercent: 5,
			SampleTest: models.SampleTestRules{
				Enabled:         true,
				ClipCount:       2,
				ClipDurationSec: 3,
				QualityMode:     "fixed",
			},
		},
		Audio: models.AudioRules{
			Enabled:             true,
			KeepLanguages:       []string{"eng"},
			StripOtherLanguages: true,
			TargetCodec:         "copy",
		},
		Container: models.ContainerRules{
			Target:           "mkv",
			PreserveMetadata: true,
			PreserveChapters: true,
			StripCoverArt:    true,
		},
		Safety: models.SafetyRules{
			DurationToleranceSec: 2.5,
			DurationTolerancePct: 2.0,
		},
	}
	createdProf := postJSON[models.Profile](t, ts.URL+"/api/profiles", prof)

	// 4. Create library pointing at mediaDir.
	lib := postJSON[models.Library](t, ts.URL+"/api/libraries", models.Library{
		Name:            "Test Movies",
		Path:            mediaDir,
		ProfileID:       createdProf.ID,
		Enabled:         true,
		ScanIntervalMin: 60,
	})

	// Wait briefly if async initial scan started, then run synchronous scan to verify incremental cache hit.
	time.Sleep(500 * time.Millisecond)
	scan1 := postJSON[scanner.ScanSummary](t, ts.URL+"/api/libraries/"+lib.ID+"/scan?sync=1", nil)
	scan2 := postJSON[scanner.ScanSummary](t, ts.URL+"/api/libraries/"+lib.ID+"/scan?sync=1", nil)
	if scan2.Unchanged != 1 || scan2.Probed != 0 {
		t.Fatalf("expected incremental second scan to skip unchanged file (unchanged=1, probed=0), got scan1=%+v scan2=%+v", scan1, scan2)
	}

	// 5. Launch a remote worker forced into HTTP transfer mode (simulating a remote PC with NO NAS mount!).
	wrkCfg := config.Default()
	wrkCfg.Mode = models.ModeWorker
	wrkCfg.NodeName = "remote-http-worker"
	wrkCfg.ScratchDir = wrkScratch
	wrkCfg.GPUSlots = 1
	wrkCfg.CPUSlots = 1
	wrkCfg.TransferMode = "http"

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	agent := worker.New(wrkCfg, ts.URL, srvCfg.AuthToken, "remote")
	go func() {
		_ = agent.Run(ctx)
	}()

	// 6. Wait for remote HTTP worker to register, claim, sample-test, encode, upload, and complete!
	deadline := time.Now().Add(60 * time.Second)
	var finalStats models.DashboardStats
	for time.Now().Before(deadline) {
		finalStats = getJSON[models.DashboardStats](t, ts.URL+"/api/dashboard")
		if finalStats.CompletedFiles == 1 {
			break
		}
		if finalStats.FailedFiles > 0 {
			t.Fatalf("job failed unexpectedly; recent jobs: %+v", finalStats.RecentJobs)
		}
		time.Sleep(500 * time.Millisecond)
	}

	if finalStats.CompletedFiles != 1 {
		t.Fatalf("timed out waiting for job completion; stats=%+v", finalStats)
	}
	if finalStats.TotalSavedBytes <= 0 {
		t.Fatalf("expected positive saved bytes, got %d", finalStats.TotalSavedBytes)
	}

	// Verify original .mp4 was atomically replaced by .mkv on the server's media folder!
	mkvPath := filepath.Join(mediaDir, "test_clip.mkv")
	if _, err := os.Stat(mkvPath); err != nil {
		t.Fatalf("expected converted .mkv at %s: %v", mkvPath, err)
	}
	if _, err := os.Stat(srcFile); !os.IsNotExist(err) {
		t.Fatalf("expected original .mp4 to be removed after atomic swap")
	}

	t.Logf("Distributed HTTP-transfer E2E passed! Saved %d bytes (%.1f%%) via remote worker",
		finalStats.TotalSavedBytes, finalStats.SavingsPercent)
}

func postJSON[T any](t *testing.T, url string, body any) T {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		_ = json.NewEncoder(&buf).Encode(body)
	}
	resp, err := http.Post(url, "application/json", &buf)
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		t.Fatalf("POST %s HTTP %d", url, resp.StatusCode)
	}
	var out T
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil && !strings.Contains(err.Error(), "EOF") {
		t.Fatalf("decode %s: %v", url, err)
	}
	return out
}

func getJSON[T any](t *testing.T, url string) T {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer resp.Body.Close()
	var out T
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode %s: %v", url, err)
	}
	return out
}
