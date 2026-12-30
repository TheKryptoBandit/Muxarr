package transcode

import (
	"context"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/muxarr/muxarr/internal/ffprobe"
	"github.com/muxarr/muxarr/internal/hardware"
	"github.com/muxarr/muxarr/internal/models"
	"github.com/muxarr/muxarr/internal/planner"
)

func TestPlanSampleClips(t *testing.T) {
	cases := []struct {
		name      string
		total     float64
		count     int
		dur       float64
		wantCount int
		wantDur   float64
	}{
		{"2h movie unchanged", 7200, 3, 10, 3, 10},
		{"22min episode unchanged", 1320, 3, 10, 3, 10},
		{"60s clip shrinks to 3x3s", 60, 3, 10, 3, 3},
		{"20s clip drops to 1x2s", 20, 3, 10, 1, 2},
		{"10s clip too short to sample", 10, 3, 10, 0, 2},
		{"unknown duration", 0, 3, 10, 0, 0},
	}
	for _, tc := range cases {
		gotCount, gotDur := PlanSampleClips(tc.total, tc.count, tc.dur)
		if gotCount != tc.wantCount || (gotCount > 0 && math.Abs(gotDur-tc.wantDur) > 1e-9) {
			t.Errorf("%s: PlanSampleClips(%v, %d, %v) = (%d, %v), want (%d, %v)",
				tc.name, tc.total, tc.count, tc.dur, gotCount, gotDur, tc.wantCount, tc.wantDur)
		}
		if gotCount > 0 && float64(gotCount)*gotDur > tc.total*maxSampleFraction+1e-9 {
			t.Errorf("%s: sampled %.1fs exceeds %.0f%% budget of %.0fs source",
				tc.name, float64(gotCount)*gotDur, maxSampleFraction*100, tc.total)
		}
	}
}

func TestRealFFmpegSinglePassPipeline(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not available")
	}

	ctx := context.Background()
	tmpDir := t.TempDir()
	srcPath := filepath.Join(tmpDir, "sample_movie.mp4")

	// Generate a 40-second H.264 MP4 with two audio tracks (eng + fre). 40s keeps 2x3s
	// sample clips within the 15% sampling budget so the sampler actually runs.
	genCmd := exec.CommandContext(ctx, "ffmpeg",
		"-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "testsrc2=size=426x240:rate=24:duration=40",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=40",
		"-f", "lavfi", "-i", "sine=frequency=880:duration=40",
		"-map", "0:v:0", "-map", "1:a:0", "-map", "2:a:0",
		"-c:v", "libx264", "-preset", "ultrafast", "-crf", "14",
		"-c:a", "aac", "-b:a", "192k",
		"-metadata:s:a:0", "language=eng",
		"-metadata:s:a:1", "language=fre",
		srcPath,
	)
	if out, err := genCmd.CombinedOutput(); err != nil {
		t.Fatalf("generate synthetic test video failed: %v\n%s", err, string(out))
	}

	probe, err := ffprobe.Probe(ctx, "ffprobe", srcPath)
	if err != nil {
		t.Fatalf("ffprobe failed: %v", err)
	}
	if probe.PrimaryVideo == nil || probe.PrimaryVideo.CodecName != "h264" {
		t.Fatalf("expected h264 primary video, got %+v", probe.PrimaryVideo)
	}

	caps := hardware.Detect(ctx, "ffmpeg")
	if len(caps.Encoders) == 0 {
		t.Fatalf("expected at least one detected encoder")
	}

	prof := models.Profile{
		Video: models.VideoRules{
			Enabled:           true,
			TargetCodec:       "hevc",
			BitDepth:          "8bit",
			HDRPolicy:         "preserve",
			QualityPreset:     "compact",
			EncoderPreference: "cpu", // deterministic across CI/dev machines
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
			BackupOriginals:      true,
			BackupDir:            filepath.Join(tmpDir, "backups"),
			DurationToleranceSec: 2.5,
			DurationTolerancePct: 2.0,
		},
	}

	plan, err := planner.Plan(probe, prof, caps)
	if err != nil {
		t.Fatalf("Plan failed: %v", err)
	}
	if plan.Action != "transcode" || plan.DroppedAudio != 1 {
		t.Fatalf("expected transcode + 1 dropped audio, got action=%s dropped=%d", plan.Action, plan.DroppedAudio)
	}

	// 1. Run pre-encode sample testing.
	sampleRes, err := SampleTest(ctx, "ffmpeg", srcPath, probe, plan, prof, caps, tmpDir, false, nil, nil)
	if err != nil {
		t.Fatalf("SampleTest failed: %v", err)
	}
	if !sampleRes.Ran || len(sampleRes.Clips) == 0 {
		t.Fatalf("expected sample test to run clips, got %+v", sampleRes)
	}
	t.Logf("Sample test result: projectedSavings=%.1f%% pass=%v decision=%s (%dms)",
		sampleRes.ProjectedSavingsPct, sampleRes.Pass, sampleRes.Decision, sampleRes.ElapsedMillis)

	// 2. Run single-pass encode.
	outTmp := filepath.Join(tmpDir, "encoded.mkv")
	var progressUpdates int
	logTail, err := RunEncode(ctx, "ffmpeg", srcPath, outTmp, plan, probe.DurationSec, 0, false, nil, func(m ProgressMetrics) {
		progressUpdates++
	})
	if err != nil {
		t.Fatalf("RunEncode failed: %v\n%s", err, logTail)
	}
	if progressUpdates == 0 {
		t.Fatalf("expected progress callbacks during encode")
	}

	// 3. Verify output integrity, duration & stream counts.
	ver, err := VerifyOutput(ctx, "ffprobe", probe, plan, outTmp, prof.Safety)
	if err != nil {
		t.Fatalf("VerifyOutput failed: %v", err)
	}
	if ver.Probe.PrimaryVideo.CodecName != "hevc" {
		t.Fatalf("expected output video codec hevc, got %s", ver.Probe.PrimaryVideo.CodecName)
	}
	audioCount := 0
	for _, s := range ver.Probe.Streams {
		if s.CodecType == "audio" {
			audioCount++
		}
	}
	if audioCount != 1 {
		t.Fatalf("expected 1 audio stream after stripping fre, got %d", audioCount)
	}

	// 4. Atomic replace (.mp4 -> .mkv) + backup check.
	finalPath, _, err := AtomicReplace(srcPath, outTmp, ".mkv", prof.Safety)
	if err != nil {
		t.Fatalf("AtomicReplace failed: %v", err)
	}
	if filepath.Ext(finalPath) != ".mkv" {
		t.Fatalf("expected final .mkv path, got %s", finalPath)
	}
	if _, err := os.Stat(srcPath); !os.IsNotExist(err) {
		t.Fatalf("expected original .mp4 to be removed after .mkv swap")
	}
	if _, err := os.Stat(filepath.Join(tmpDir, "backups", "sample_movie.mp4")); err != nil {
		t.Fatalf("expected backup original file to exist: %v", err)
	}
	t.Logf("Single-pass pipeline verified: %d bytes -> %d bytes (%.1f%% saved)",
		probe.SizeBytes, ver.OutputBytes, float64(probe.SizeBytes-ver.OutputBytes)/float64(probe.SizeBytes)*100.0)
}
