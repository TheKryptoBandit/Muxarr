package transcode

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/muxarr/muxarr/internal/ffprobe"
	"github.com/muxarr/muxarr/internal/models"
	"github.com/muxarr/muxarr/internal/planner"
	"github.com/muxarr/muxarr/internal/procprio"
)

// Watchdog timeouts guarding against hung GPU/FFmpeg processes.
var (
	EncodeStallTimeout  = 5 * time.Minute
	SimpleFFmpegTimeout = 10 * time.Minute
)

// ProgressMetrics represents parsed real-time metrics from FFmpeg's -progress pipe.
type ProgressMetrics struct {
	Percent     float64
	FPS         float64
	Speed       float64
	BitrateKbps float64
	ETASec      int64
	OutTimeSec  float64
}

// SampleTest runs pre-encode multi-clip sampling (and optional SSIM/VMAF search)
// to predict output size and avoid wasting hours on files that barely shrink.
func SampleTest(
	ctx context.Context,
	ffmpegPath string,
	inputPath string,
	probe *models.ProbeResult,
	plan *models.ExecutionPlan,
	profile models.Profile,
	caps models.HardwareCapabilities,
	scratchDir string,
	lowPriority bool,
	pauseCtrl *procprio.PauseController,
	onProgress func(pct float64, msg string),
) (*models.SampleResult, error) {
	startWall := time.Now()
	rules := profile.Video.SampleTest

	if !plan.VideoTranscode {
		return &models.SampleResult{
			Ran:           false,
			SkippedReason: "Video stream copy (no video transcode)",
			Pass:          true,
			Decision:      "remux_only",
		}, nil
	}
	if !rules.Enabled {
		return &models.SampleResult{
			Ran:           false,
			SkippedReason: "Sample testing disabled in profile",
			QualityUsed:   plan.QualityValue,
			Pass:          true,
			Decision:      "transcode",
		}, nil
	}

	clipCount := rules.ClipCount
	if clipCount <= 0 {
		clipCount = 3
	}
	if clipCount > 5 {
		clipCount = 5
	}
	clipDur := float64(rules.ClipDurationSec)
	if clipDur <= 0 {
		clipDur = 10
	}

	// For short clips, adapt clip count/duration gracefully.
	totalDur := probe.DurationSec
	if totalDur <= 0 {
		return &models.SampleResult{
			Ran:           false,
			SkippedReason: "Unknown source duration",
			QualityUsed:   plan.QualityValue,
			Pass:          true,
			Decision:      "transcode",
		}, nil
	}
	clipCount, clipDur = PlanSampleClips(totalDur, clipCount, clipDur)
	if clipCount < 1 {
		return &models.SampleResult{
			Ran:           false,
			SkippedReason: fmt.Sprintf("Video too short (%.1fs) to sample cheaply; relying on post-encode size check", totalDur),
			QualityUsed:   plan.QualityValue,
			Pass:          true,
			Decision:      "transcode",
		}, nil
	}

	sampleDir, err := os.MkdirTemp(scratchDir, "muxarr-sample-*")
	if err != nil {
		return nil, fmt.Errorf("create sample scratch dir: %w", err)
	}
	defer os.RemoveAll(sampleDir)

	offsets := computeSampleOffsets(totalDur, clipCount, clipDur)
	quality := plan.QualityValue
	mode := strings.ToLower(rules.QualityMode)
	measureSSIM := mode == "target_ssim" && caps.HasSSIM
	measureVMAF := mode == "target_vmaf" && caps.HasVMAF

	var (
		clips   []models.SampleClipResult
		avgSSIM float64
		avgVMAF float64
	)

	// Optional adaptive quality search (binary search on 3 iterations over middle clip, then verify across all clips).
	if measureSSIM || measureVMAF {
		bestQ, err := searchAdaptiveQuality(ctx, ffmpegPath, inputPath, probe, plan, sampleDir, offsets[len(offsets)/2], clipDur, rules, measureVMAF, lowPriority, pauseCtrl, onProgress)
		if err == nil && bestQ > 0 {
			quality = bestQ
		}
	}

	clips = make([]models.SampleClipResult, 0, len(offsets))
	var sumBytes int64
	var sumDur float64
	var sumSSIM, sumVMAF float64
	var ssimN, vmafN int

	for i, startSec := range offsets {
		if onProgress != nil {
			onProgress(float64(i)/float64(len(offsets))*100.0, fmt.Sprintf("Encoding sample clip %d/%d (q=%d)", i+1, len(offsets), quality))
		}
		clipStart := time.Now()
		outClip := filepath.Join(sampleDir, fmt.Sprintf("clip_%d.mkv", i))
		args := planner.BuildSampleArgs(plan, inputPath, outClip, startSec, clipDur, probe.PrimaryVideo.Index, quality)
		if _, err := runSimpleFFmpeg(ctx, ffmpegPath, args, lowPriority, pauseCtrl); err != nil {
			return nil, fmt.Errorf("sample clip %d failed: %w", i+1, err)
		}
		st, err := os.Stat(outClip)
		if err != nil {
			return nil, err
		}

		cr := models.SampleClipResult{
			StartSec:      startSec,
			DurationSec:   clipDur,
			OutputBytes:   st.Size(),
			BitrateKbps:   (float64(st.Size()) * 8.0 / clipDur) / 1000.0,
			ElapsedMillis: time.Since(clipStart).Milliseconds(),
		}

		if measureSSIM || measureVMAF {
			refClip := filepath.Join(sampleDir, fmt.Sprintf("ref_%d.mkv", i))
			if err := extractRefClip(ctx, ffmpegPath, inputPath, refClip, startSec, clipDur, probe.PrimaryVideo.Index, lowPriority, pauseCtrl); err == nil {
				if measureSSIM {
					if score, err := computeSSIM(ctx, ffmpegPath, outClip, refClip, lowPriority, pauseCtrl); err == nil {
						cr.SSIM = score
						sumSSIM += score
						ssimN++
					}
				}
				if measureVMAF {
					if score, err := computeVMAF(ctx, ffmpegPath, outClip, refClip, lowPriority, pauseCtrl); err == nil {
						cr.VMAF = score
						sumVMAF += score
						vmafN++
					}
				}
			}
		}

		sumBytes += st.Size()
		sumDur += clipDur
		clips = append(clips, cr)
	}

	if ssimN > 0 {
		avgSSIM = sumSSIM / float64(ssimN)
	}
	if vmafN > 0 {
		avgVMAF = sumVMAF / float64(vmafN)
	}

	// Extrapolate sample video bitrate across full duration + add kept audio/subtitle overhead + 1% container overhead.
	avgVideoBytesPerSec := float64(sumBytes) / sumDur
	projectedVideo := int64(avgVideoBytesPerSec * totalDur)
	projectedTotal := int64(float64(projectedVideo+plan.EstimatedAudioB+plan.EstimatedSubB) * 1.01)

	origSize := probe.SizeBytes
	if origSize <= 0 {
		if st, err := os.Stat(inputPath); err == nil {
			origSize = st.Size()
		}
	}

	var savingsPct float64
	if origSize > 0 {
		savingsPct = (float64(origSize-projectedTotal) / float64(origSize)) * 100.0
	}

	minSavings := profile.Video.MinSavingsPercent
	pass := savingsPct >= minSavings
	decision := "transcode"
	if !pass {
		// Check if audio/subtitle/container cleanup still justifies a fast remux-only pass.
		remuxPlan, err := planner.DowngradeToRemuxOnly(probe, profile, caps)
		if err == nil && remuxPlan.Action == "remux" {
			decision = "remux_only"
		} else {
			decision = "skip"
		}
	}

	return &models.SampleResult{
		Ran:                 true,
		Clips:               clips,
		QualityUsed:         quality,
		AvgSSIM:             round4(avgSSIM),
		AvgVMAF:             round2(avgVMAF),
		ProjectedVideoBytes: projectedVideo,
		ProjectedTotalBytes: projectedTotal,
		ProjectedSavingsPct: round2(savingsPct),
		Pass:                pass,
		Decision:            decision,
		ElapsedMillis:       time.Since(startWall).Milliseconds(),
	}, nil
}

const (
	// maxSampleFraction caps total sampled time relative to the source runtime, so a
	// 60s clip doesn't spend half its runtime in sampling. Long movies are unaffected.
	maxSampleFraction = 0.15
	// minSampleClipSec is the shortest clip that still gives a meaningful bitrate estimate.
	minSampleClipSec = 2.0
)

// PlanSampleClips scales clip count/duration down for short sources so total sampled
// time stays within maxSampleFraction of the runtime. Returns count < 1 when the source
// is too short to sample usefully.
func PlanSampleClips(totalDur float64, clipCount int, clipDur float64) (int, float64) {
	if totalDur <= 0 || clipCount <= 0 || clipDur <= 0 {
		return 0, 0
	}
	budget := totalDur * maxSampleFraction
	if float64(clipCount)*clipDur <= budget {
		return clipCount, clipDur
	}
	clipDur = budget / float64(clipCount)
	if clipDur < minSampleClipSec {
		clipCount = int(budget / minSampleClipSec)
		clipDur = minSampleClipSec
	}
	return clipCount, clipDur
}

func computeSampleOffsets(totalDur float64, count int, clipDur float64) []float64 {
	if count <= 1 {
		mid := math.Max(0, (totalDur-clipDur)/2)
		return []float64{mid}
	}
	// Sample evenly between 15% and 85% (avoids intros/credits skewing bitrate!).
	start := totalDur * 0.15
	end := math.Max(start, totalDur*0.85-clipDur)
	offsets := make([]float64, count)
	step := (end - start) / float64(count-1)
	for i := 0; i < count; i++ {
		offsets[i] = math.Max(0, start+step*float64(i))
	}
	return offsets
}

func searchAdaptiveQuality(
	ctx context.Context,
	ffmpegPath, inputPath string,
	probe *models.ProbeResult,
	plan *models.ExecutionPlan,
	sampleDir string,
	startSec, clipDur float64,
	rules models.SampleTestRules,
	useVMAF bool,
	lowPriority bool,
	pauseCtrl *procprio.PauseController,
	onProgress func(pct float64, msg string),
) (int, error) {
	refClip := filepath.Join(sampleDir, "search_ref.mkv")
	if err := extractRefClip(ctx, ffmpegPath, inputPath, refClip, startSec, clipDur, probe.PrimaryVideo.Index, lowPriority, pauseCtrl); err != nil {
		return plan.QualityValue, err
	}

	// Quality range: lower number = higher quality, higher number = smaller file.
	lowQ, highQ := 16, 32
	if plan.TargetCodec == "av1" {
		lowQ, highQ = 20, 42
	}
	target := rules.TargetSSIM
	if useVMAF {
		target = rules.TargetVMAF
	}
	if target <= 0 {
		if useVMAF {
			target = 93.0
		} else {
			target = 0.985
		}
	}

	bestPassingQ := lowQ
	foundPassing := false

	// 4 binary search steps quickly narrow 16-22 quality values down to +-1!
	for step := 0; step < 4 && lowQ <= highQ; step++ {
		mid := (lowQ + highQ) / 2
		if onProgress != nil {
			metricName := "SSIM"
			if useVMAF {
				metricName = "VMAF"
			}
			onProgress(float64(step)*12.0, fmt.Sprintf("Calibrating %s target (step %d/4, q=%d)", metricName, step+1, mid))
		}
		candClip := filepath.Join(sampleDir, fmt.Sprintf("search_q%d.mkv", mid))
		args := planner.BuildSampleArgs(plan, inputPath, candClip, startSec, clipDur, probe.PrimaryVideo.Index, mid)
		if _, err := runSimpleFFmpeg(ctx, ffmpegPath, args, lowPriority, pauseCtrl); err != nil {
			return plan.QualityValue, err
		}

		var score float64
		var err error
		if useVMAF {
			score, err = computeVMAF(ctx, ffmpegPath, candClip, refClip, lowPriority, pauseCtrl)
		} else {
			score, err = computeSSIM(ctx, ffmpegPath, candClip, refClip, lowPriority, pauseCtrl)
		}
		if err != nil {
			return plan.QualityValue, err
		}

		if score >= target {
			bestPassingQ = mid
			foundPassing = true
			// Try higher compression (higher CQ/CRF) to save more space while staying >= target.
			lowQ = mid + 1
		} else {
			// Need higher visual quality (lower CQ/CRF).
			highQ = mid - 1
		}
	}

	if !foundPassing {
		return plan.QualityValue, nil
	}
	return bestPassingQ, nil
}

func extractRefClip(ctx context.Context, ffmpegPath, inputPath, refPath string, startSec, dur float64, videoIdx int, lowPriority bool, pauseCtrl *procprio.PauseController) error {
	args := []string{
		"-hide_banner", "-nostdin", "-y",
		"-ss", fmt.Sprintf("%.3f", startSec),
		"-t", fmt.Sprintf("%.3f", dur),
		"-i", inputPath,
		"-map", fmt.Sprintf("0:%d", videoIdx),
		"-an", "-sn", "-dn",
		"-c:v", "libx264", "-preset", "ultrafast", "-crf", "0",
		refPath,
	}
	_, err := runSimpleFFmpeg(ctx, ffmpegPath, args, lowPriority, pauseCtrl)
	return err
}

var (
	reSSIM = regexp.MustCompile(`All:([0-9]+\.[0-9]+)`)
	reVMAF = regexp.MustCompile(`VMAF score:\s*([0-9]+(?:\.[0-9]+)?)`)
)

func computeSSIM(ctx context.Context, ffmpegPath, distorted, reference string, lowPriority bool, pauseCtrl *procprio.PauseController) (float64, error) {
	args := []string{
		"-hide_banner", "-nostdin",
		"-i", distorted,
		"-i", reference,
		"-lavfi", "[0:v]setpts=PTS-STARTPTS[dist];[1:v]setpts=PTS-STARTPTS[ref];[dist][ref]ssim",
		"-f", "null", "-",
	}
	stderr, err := runSimpleFFmpeg(ctx, ffmpegPath, args, lowPriority, pauseCtrl)
	if err != nil {
		return 0, err
	}
	m := reSSIM.FindStringSubmatch(stderr)
	if len(m) < 2 {
		return 0, fmt.Errorf("could not parse SSIM from ffmpeg output")
	}
	return strconv.ParseFloat(m[1], 64)
}

func computeVMAF(ctx context.Context, ffmpegPath, distorted, reference string, lowPriority bool, pauseCtrl *procprio.PauseController) (float64, error) {
	args := []string{
		"-hide_banner", "-nostdin",
		"-i", distorted,
		"-i", reference,
		"-lavfi", "[0:v]setpts=PTS-STARTPTS[dist];[1:v]setpts=PTS-STARTPTS[ref];[dist][ref]libvmaf=n_subsample=3",
		"-f", "null", "-",
	}
	stderr, err := runSimpleFFmpeg(ctx, ffmpegPath, args, lowPriority, pauseCtrl)
	if err != nil {
		return 0, err
	}
	m := reVMAF.FindStringSubmatch(stderr)
	if len(m) < 2 {
		return 0, fmt.Errorf("could not parse VMAF from ffmpeg output")
	}
	return strconv.ParseFloat(m[1], 64)
}

// RunEncode executes the single-pass FFmpeg command with live structured progress
// reporting, rolling stderr capture, low OS priority, and suspend/resume support.
func RunEncode(
	ctx context.Context,
	ffmpegPath string,
	inputPath string,
	outputPath string,
	plan *models.ExecutionPlan,
	totalDurationSec float64,
	qualityOverride int,
	lowPriority bool,
	pauseCtrl *procprio.PauseController,
	onProgress func(ProgressMetrics),
) (string, error) {
	if ffmpegPath == "" {
		ffmpegPath = "ffmpeg"
	}
	fullArgs := planner.BuildFullArgs(plan, inputPath, outputPath, qualityOverride)
	// Inject machine-readable progress stream right after -y.
	args := make([]string, 0, len(fullArgs)+4)
	args = append(args, "-progress", "pipe:1", "-stats_period", "0.5")
	args = append(args, fullArgs...)

	encodeCtx, cancelEncode := context.WithCancel(ctx)
	defer cancelEncode()

	cmd := exec.CommandContext(encodeCtx, ffmpegPath, args...)
	procprio.PrepareCommand(cmd, lowPriority)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return "", err
	}

	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("start ffmpeg: %w", err)
	}

	pid := cmd.Process.Pid
	procprio.PostStart(pid, lowPriority)
	if pauseCtrl != nil {
		pauseCtrl.Register(pid)
		defer pauseCtrl.Unregister(pid)
	}

	var (
		wg            sync.WaitGroup
		tailLines     = newRingBuffer(40)
		lastActivity  atomic.Int64
		lastOutTimeUs atomic.Int64
		stalled       atomic.Bool
		doneCh        = make(chan struct{})
	)
	lastActivity.Store(time.Now().UnixNano())
	lastOutTimeUs.Store(-1)

	// Watchdog: terminate the entire FFmpeg process group/tree if context is canceled
	// or if encoding stops advancing for EncodeStallTimeout while not paused.
	stallTimeout := EncodeStallTimeout
	go func() {
		checkInterval := 5 * time.Second
		if stallTimeout > 0 && stallTimeout/4 < checkInterval {
			checkInterval = stallTimeout / 4
		}
		if checkInterval < 50*time.Millisecond {
			checkInterval = 50 * time.Millisecond
		}
		ticker := time.NewTicker(checkInterval)
		defer ticker.Stop()
		for {
			select {
			case <-doneCh:
				return
			case <-ctx.Done():
				_ = procprio.KillProcess(pid)
				cancelEncode()
				return
			case <-ticker.C:
				if pauseCtrl != nil && pauseCtrl.IsPaused() {
					lastActivity.Store(time.Now().UnixNano())
					continue
				}
				if stallTimeout > 0 && time.Since(time.Unix(0, lastActivity.Load())) >= stallTimeout {
					stalled.Store(true)
					_ = procprio.KillProcess(pid)
					cancelEncode()
					return
				}
			}
		}
	}()

	// Capture stderr tail for diagnostics.
	wg.Add(1)
	go func() {
		defer wg.Done()
		sc := bufio.NewScanner(stderr)
		sc.Buffer(make([]byte, 0, 64*1024), 512*1024)
		for sc.Scan() {
			tailLines.Push(sc.Text())
		}
	}()

	// Parse -progress key=value blocks on stdout.
	wg.Add(1)
	go func() {
		defer wg.Done()
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 0, 64*1024), 512*1024)
		var cur ProgressMetrics
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			k, v, ok := strings.Cut(line, "=")
			if !ok {
				continue
			}
			v = strings.TrimSpace(v)
			switch k {
			case "fps":
				if f, err := strconv.ParseFloat(v, 64); err == nil {
					cur.FPS = f
				}
			case "speed":
				v = strings.TrimSuffix(v, "x")
				if f, err := strconv.ParseFloat(v, 64); err == nil {
					cur.Speed = f
				}
			case "bitrate":
				v = strings.TrimSuffix(v, "kbits/s")
				if f, err := strconv.ParseFloat(v, 64); err == nil {
					cur.BitrateKbps = f
				}
			case "out_time_us":
				if us, err := strconv.ParseInt(v, 10, 64); err == nil && us >= 0 {
					cur.OutTimeSec = float64(us) / 1_000_000.0
					if us > lastOutTimeUs.Load() {
						lastOutTimeUs.Store(us)
						lastActivity.Store(time.Now().UnixNano())
					}
				}
			case "progress":
				if totalDurationSec > 0 {
					cur.Percent = math.Min(100, math.Max(0, (cur.OutTimeSec/totalDurationSec)*100.0))
					if cur.Speed > 0.01 {
						rem := math.Max(0, totalDurationSec-cur.OutTimeSec)
						cur.ETASec = int64(rem / cur.Speed)
					}
				}
				if v == "end" {
					cur.Percent = 100
					cur.ETASec = 0
					lastActivity.Store(time.Now().UnixNano())
				}
				if onProgress != nil {
					onProgress(cur)
				}
			}
		}
	}()

	// Drain stdout/stderr pipes before calling cmd.Wait() per os/exec contract.
	wg.Wait()
	close(doneCh)
	waitErr := cmd.Wait()
	logTail := tailLines.String()
	if stalled.Load() {
		return logTail, fmt.Errorf("ffmpeg stalled: no encoding progress for %s", stallTimeout)
	}
	if waitErr != nil {
		return logTail, fmt.Errorf("ffmpeg failed: %w", waitErr)
	}
	return logTail, nil
}

// VerifyResult contains the verified probe of the newly created media file.
type VerifyResult struct {
	Probe       *models.ProbeResult
	OutputBytes int64
}

// VerifyOutput validates container integrity, streams, and duration before replacing the source file.
func VerifyOutput(ctx context.Context, ffprobePath string, origProbe *models.ProbeResult, plan *models.ExecutionPlan, outPath string, safety models.SafetyRules) (*VerifyResult, error) {
	st, err := os.Stat(outPath)
	if err != nil {
		return nil, fmt.Errorf("output file missing: %w", err)
	}
	if st.Size() < 1024 {
		return nil, fmt.Errorf("output file suspiciously small (%d bytes)", st.Size())
	}

	outProbe, err := ffprobe.Probe(ctx, ffprobePath, outPath)
	if err != nil {
		return nil, fmt.Errorf("output failed ffprobe verification: %w", err)
	}
	if outProbe.PrimaryVideo == nil {
		return nil, fmt.Errorf("output file contains no valid video stream")
	}

	// Ensure audio wasn't accidentally dropped if plan kept audio tracks.
	if plan != nil && plan.KeptAudioCount > 0 {
		outAudio := 0
		for _, s := range outProbe.Streams {
			if s.CodecType == "audio" {
				outAudio++
			}
		}
		if outAudio == 0 {
			return nil, fmt.Errorf("output file lost all audio streams (expected %d)", plan.KeptAudioCount)
		}
	}

	// Verify duration matches within configured tolerance.
	if origProbe != nil && origProbe.DurationSec > 0 && outProbe.DurationSec > 0 {
		tolSec := safety.DurationToleranceSec
		if tolSec <= 0 {
			tolSec = 2.5
		}
		tolPct := safety.DurationTolerancePct
		if tolPct <= 0 {
			tolPct = 1.5
		}
		allowed := math.Max(tolSec, origProbe.DurationSec*(tolPct/100.0))
		diff := math.Abs(origProbe.DurationSec - outProbe.DurationSec)
		if diff > allowed {
			return nil, fmt.Errorf("output duration mismatch: orig=%.2fs out=%.2fs (diff=%.2fs > allowed=%.2fs)",
				origProbe.DurationSec, outProbe.DurationSec, diff, allowed)
		}
	}

	return &VerifyResult{
		Probe:       outProbe,
		OutputBytes: st.Size(),
	}, nil
}

// AtomicReplace safely swaps the verified output into the target media path,
// handling cross-filesystem moves, extension changes, and optional backups.
func AtomicReplace(origPath, encodedPath, targetExt string, safety models.SafetyRules) (finalPath string, modTimeUnix int64, err error) {
	dir := filepath.Dir(origPath)
	base := strings.TrimSuffix(filepath.Base(origPath), filepath.Ext(origPath))
	if targetExt == "" {
		targetExt = filepath.Ext(origPath)
	}
	if !strings.HasPrefix(targetExt, ".") {
		targetExt = "." + targetExt
	}
	finalPath = filepath.Join(dir, base+targetExt)

	// Stage into the destination directory first so final rename is atomic on the same volume.
	stagedPath := filepath.Join(dir, fmt.Sprintf(".%s.muxarr.tmp%s", base, targetExt))
	if err := moveOrCopyFile(encodedPath, stagedPath); err != nil {
		return "", 0, fmt.Errorf("stage output file: %w", err)
	}
	cleanupStaged := true
	defer func() {
		if cleanupStaged {
			_ = os.Remove(stagedPath)
		}
	}()

	// Optional backup of original before overwriting/removing.
	if safety.BackupOriginals {
		backupDir := safety.BackupDir
		if backupDir == "" {
			backupDir = filepath.Join(dir, ".muxarr_backup")
		}
		if err := os.MkdirAll(backupDir, 0o755); err != nil {
			return "", 0, fmt.Errorf("create backup dir: %w", err)
		}
		backupDest := filepath.Join(backupDir, filepath.Base(origPath))
		if err := copyFile(origPath, backupDest); err != nil {
			return "", 0, fmt.Errorf("backup original file: %w", err)
		}
	}

	samePath := strings.EqualFold(origPath, finalPath)
	if samePath {
		// On Windows os.Rename fails if target exists; move original aside briefly so swap is recoverable.
		oldTmp := origPath + ".muxarr.old"
		if err := os.Rename(origPath, oldTmp); err != nil {
			return "", 0, fmt.Errorf("move original aside: %w", err)
		}
		if err := os.Rename(stagedPath, finalPath); err != nil {
			// Roll back original!
			_ = os.Rename(oldTmp, origPath)
			return "", 0, fmt.Errorf("rename staged output into place: %w", err)
		}
		cleanupStaged = false
		_ = os.Remove(oldTmp)
	} else {
		// Different extension (e.g., .mp4 -> .mkv): place new file first, then remove old file.
		if _, err := os.Stat(finalPath); err == nil {
			_ = os.Remove(finalPath)
		}
		if err := os.Rename(stagedPath, finalPath); err != nil {
			return "", 0, fmt.Errorf("rename staged output: %w", err)
		}
		cleanupStaged = false
		_ = os.Remove(origPath)
	}

	st, err := os.Stat(finalPath)
	if err != nil {
		return finalPath, time.Now().Unix(), nil
	}
	return finalPath, st.ModTime().Unix(), nil
}

func moveOrCopyFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	if err := copyFile(src, dst); err != nil {
		return err
	}
	_ = os.Remove(src)
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

func runSimpleFFmpeg(ctx context.Context, ffmpegPath string, args []string, lowPriority bool, pauseCtrl *procprio.PauseController) (string, error) {
	if ffmpegPath == "" {
		ffmpegPath = "ffmpeg"
	}
	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()

	cmd := exec.CommandContext(runCtx, ffmpegPath, args...)
	procprio.PrepareCommand(cmd, lowPriority)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return "", err
	}
	pid := cmd.Process.Pid
	procprio.PostStart(pid, lowPriority)
	if pauseCtrl != nil {
		pauseCtrl.Register(pid)
		defer pauseCtrl.Unregister(pid)
	}

	var (
		timedOut atomic.Bool
		doneCh   = make(chan struct{})
	)
	timeout := SimpleFFmpegTimeout
	go func() {
		var elapsed time.Duration
		checkInterval := 2 * time.Second
		if timeout > 0 && timeout/4 < checkInterval {
			checkInterval = timeout / 4
		}
		if checkInterval < 50*time.Millisecond {
			checkInterval = 50 * time.Millisecond
		}
		ticker := time.NewTicker(checkInterval)
		defer ticker.Stop()
		for {
			select {
			case <-doneCh:
				return
			case <-ctx.Done():
				_ = procprio.KillProcess(pid)
				cancelRun()
				return
			case <-ticker.C:
				if pauseCtrl != nil && pauseCtrl.IsPaused() {
					continue
				}
				elapsed += checkInterval
				if timeout > 0 && elapsed >= timeout {
					timedOut.Store(true)
					_ = procprio.KillProcess(pid)
					cancelRun()
					return
				}
			}
		}
	}()

	err := cmd.Wait()
	close(doneCh)
	if timedOut.Load() {
		return stderr.String(), fmt.Errorf("ffmpeg helper timed out after %s", timeout)
	}
	return stderr.String(), err
}

type ringBuffer struct {
	mu    sync.Mutex
	lines []string
	max   int
}

func newRingBuffer(max int) *ringBuffer {
	return &ringBuffer{max: max, lines: make([]string, 0, max)}
}

func (r *ringBuffer) Push(line string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.lines) >= r.max {
		copy(r.lines, r.lines[1:])
		r.lines[len(r.lines)-1] = line
	} else {
		r.lines = append(r.lines, line)
	}
}

func (r *ringBuffer) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.lines, "\n")
}

func round2(v float64) float64 { return math.Round(v*100) / 100 }
func round4(v float64) float64 { return math.Round(v*10000) / 10000 }
