package worker

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/muxarr/muxarr/internal/config"
	"github.com/muxarr/muxarr/internal/ffprobe"
	"github.com/muxarr/muxarr/internal/hardware"
	"github.com/muxarr/muxarr/internal/models"
	"github.com/muxarr/muxarr/internal/planner"
	"github.com/muxarr/muxarr/internal/procprio"
	"github.com/muxarr/muxarr/internal/transcode"
)

// Agent runs on either an embedded server goroutine or a remote Windows/Linux machine.
type Agent struct {
	cfg        *config.Config
	serverURL  string
	token      string
	nodeID     string
	nodeMode   string // "embedded" or "remote"
	client     *http.Client
	xferClient *http.Client
	caps       models.HardwareCapabilities
	pauseCtrl  *procprio.PauseController

	gpuSlots  atomic.Int32
	cpuSlots  atomic.Int32
	activeGPU atomic.Int32
	activeCPU atomic.Int32
	paused    atomic.Bool

	mu         sync.Mutex
	activeJobs map[string]context.CancelFunc
}

func New(cfg *config.Config, serverURL, token, nodeMode string) *Agent {
	nodeID := cfg.NodeID
	if nodeID == "" {
		host, _ := os.Hostname()
		if host == "" {
			host = "node"
		}
		nodeID = fmt.Sprintf("%s-%s-%s", nodeMode, sanitizeID(host), runtime.GOOS)
	}
	a := &Agent{
		cfg:        cfg,
		serverURL:  strings.TrimRight(serverURL, "/"),
		token:      token,
		nodeID:     nodeID,
		nodeMode:   nodeMode,
		client:     &http.Client{Timeout: 15 * time.Second},
		xferClient: &http.Client{Timeout: 0}, // streaming large files over LAN
		pauseCtrl:  procprio.NewPauseController(),
		activeJobs: make(map[string]context.CancelFunc),
	}
	a.gpuSlots.Store(int32(cfg.GPUSlots))
	a.cpuSlots.Store(int32(cfg.CPUSlots))
	return a
}

func (a *Agent) Run(ctx context.Context) error {
	if err := os.MkdirAll(a.cfg.ScratchDir, 0o755); err != nil {
		return fmt.Errorf("create worker scratch dir: %w", err)
	}

	log.Printf("[worker:%s] probing hardware encoders...", a.cfg.NodeName)
	a.caps = hardware.Detect(ctx, a.cfg.FFmpegPath)
	var encNames []string
	for _, e := range a.caps.Encoders {
		tag := e.Name
		if e.Supports10Bit {
			tag += "(10b)"
		}
		encNames = append(encNames, tag)
	}
	log.Printf("[worker:%s] detected encoders: %s | SSIM=%v VMAF=%v",
		a.cfg.NodeName, strings.Join(encNames, ", "), a.caps.HasSSIM, a.caps.HasVMAF)

	// Wait until server is reachable & register.
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := a.register(ctx); err == nil {
			log.Printf("[worker:%s] registered with %s (id=%s)", a.cfg.NodeName, a.serverURL, a.nodeID)
			break
		} else {
			log.Printf("[worker:%s] waiting for server %s: %v", a.cfg.NodeName, a.serverURL, err)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}

	go a.heartbeatLoop(ctx)
	return a.pollLoop(ctx)
}

func (a *Agent) register(ctx context.Context) error {
	host, _ := os.Hostname()
	req := models.WorkerRegisterRequest{
		ID:           a.nodeID,
		Name:         a.cfg.NodeName,
		Mode:         a.nodeMode,
		OS:           runtime.GOOS,
		Arch:         runtime.GOARCH,
		Hostname:     host,
		GPUSlots:     a.cfg.GPUSlots,
		CPUSlots:     a.cfg.CPUSlots,
		TransferMode: a.cfg.TransferMode,
		PathMappings: a.cfg.PathMappings,
		Capabilities: a.caps,
		Version:      config.Version,
	}
	var node models.Node
	if err := a.doJSON(ctx, http.MethodPost, "/api/worker/register", req, &node); err != nil {
		return err
	}
	a.gpuSlots.Store(int32(node.GPUSlots))
	a.cpuSlots.Store(int32(node.CPUSlots))
	a.paused.Store(node.Paused)
	return nil
}

func (a *Agent) heartbeatLoop(ctx context.Context) {
	ticker := time.NewTicker(8 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			req := models.WorkerHeartbeatRequest{
				NodeID:    a.nodeID,
				ActiveGPU: int(a.activeGPU.Load()),
				ActiveCPU: int(a.activeCPU.Load()),
			}
			var resp models.WorkerHeartbeatResponse
			if err := a.doJSON(ctx, http.MethodPost, "/api/worker/heartbeat", req, &resp); err != nil {
				// Re-register if server restarted or forgot node.
				_ = a.register(ctx)
				continue
			}
			a.paused.Store(resp.Paused)
			a.gpuSlots.Store(int32(resp.GPUSlots))
			a.cpuSlots.Store(int32(resp.CPUSlots))
			a.pauseCtrl.SetPaused(resp.SuspendActive)

			for _, cid := range resp.CanceledJobIDs {
				a.mu.Lock()
				if cancel, ok := a.activeJobs[cid]; ok {
					cancel()
				}
				a.mu.Unlock()
			}
		}
	}
}

func (a *Agent) pollLoop(ctx context.Context) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		default:
		}

		freeGPU := int(a.gpuSlots.Load() - a.activeGPU.Load())
		freeCPU := int(a.cpuSlots.Load() - a.activeCPU.Load())

		if !a.paused.Load() && (freeGPU > 0 || freeCPU > 0) {
			assign, err := a.claimJob(ctx, maxInt(0, freeGPU), maxInt(0, freeCPU))
			if err == nil && assign != nil {
				useGPU := assign.Plan.IsHWAccel || (freeCPU <= 0 && freeGPU > 0)
				if useGPU {
					a.activeGPU.Add(1)
				} else {
					a.activeCPU.Add(1)
				}
				go func(as models.JobAssignment, gpuSlot bool) {
					defer func() {
						if gpuSlot {
							a.activeGPU.Add(-1)
						} else {
							a.activeCPU.Add(-1)
						}
					}()
					a.executeJob(ctx, as)
				}(*assign, useGPU)
				continue
			}
		}

		select {
		case <-ctx.Done():
			return nil
		case <-time.After(3 * time.Second):
		}
	}
}

func (a *Agent) claimJob(ctx context.Context, freeGPU, freeCPU int) (*models.JobAssignment, error) {
	req := models.WorkerClaimRequest{
		NodeID:       a.nodeID,
		FreeGPUSlots: freeGPU,
		FreeCPUSlots: freeCPU,
	}
	b, _ := json.Marshal(req)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, a.serverURL+"/api/worker/claim", bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	httpReq.Header.Set("Authorization", "Bearer "+a.token)
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := a.client.Do(httpReq)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNoContent {
		return nil, nil
	}
	if resp.StatusCode >= 300 {
		return nil, fmt.Errorf("claim HTTP %d", resp.StatusCode)
	}
	var out models.JobAssignment
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (a *Agent) executeJob(parentCtx context.Context, assign models.JobAssignment) {
	jobCtx, cancel := context.WithCancel(parentCtx)
	a.mu.Lock()
	a.activeJobs[assign.Job.ID] = cancel
	a.mu.Unlock()
	defer func() {
		cancel()
		a.mu.Lock()
		delete(a.activeJobs, assign.Job.ID)
		a.mu.Unlock()
	}()

	jobID := assign.Job.ID
	plan := &assign.Plan
	probe := assign.File.Probe
	profile := assign.Profile

	reportFail := func(err error, logTail string) {
		status := models.JobStatusFailed
		fileStatus := models.FileStatusFailed
		if jobCtx.Err() == context.Canceled && parentCtx.Err() == nil {
			status = models.JobStatusCanceled
			fileStatus = models.FileStatusQueued
		}
		_ = a.reportComplete(context.Background(), jobID, models.JobCompleteRequest{
			NodeID:       a.nodeID,
			Status:       status,
			FileStatus:   fileStatus,
			OriginalSize: assign.File.SizeBytes,
			CommandLine:  plan.CommandPreview,
			LogTail:      logTail,
			ErrorMsg:     err.Error(),
		})
	}

	// 1. Resolve file access: Direct Shared Path (fast) vs HTTP download fallback (zero-mount).
	localInputPath, isDirect, err := a.resolveInputPath(jobCtx, assign)
	if err != nil {
		reportFail(err, "")
		return
	}
	if !isDirect {
		defer os.Remove(localInputPath)
	}

	// Ensure fresh probe if missing.
	if probe == nil {
		probe, err = ffprobe.Probe(jobCtx, a.cfg.FFprobePath, localInputPath)
		if err != nil {
			reportFail(err, "")
			return
		}
	}

	// 2. Pre-Encode Sample Testing (smart savings gate + optional SSIM/VMAF targeting).
	var sampleRes *models.SampleResult
	qualityOverride := 0

	if plan.VideoTranscode && profile.Video.SampleTest.Enabled {
		a.reportProgress(jobCtx, jobID, models.JobProgressUpdate{
			NodeID:      a.nodeID,
			Status:      models.JobStatusSampling,
			Stage:       "sample_test",
			EncoderUsed: plan.Encoder,
			BackendUsed: plan.Backend,
			IsHWAccel:   plan.IsHWAccel,
			QualityUsed: plan.QualityValue,
			CommandLine: plan.CommandPreview,
		})

		sampleRes, err = transcode.SampleTest(
			jobCtx, a.cfg.FFmpegPath, localInputPath, probe, plan, profile, a.caps,
			a.cfg.ScratchDir, a.cfg.LowPriority, a.pauseCtrl,
			func(pct float64, msg string) {
				a.reportProgress(jobCtx, jobID, models.JobProgressUpdate{
					NodeID:      a.nodeID,
					Status:      models.JobStatusSampling,
					Stage:       "sample_test",
					ProgressPct: pct,
					EncoderUsed: plan.Encoder,
					BackendUsed: plan.Backend,
					IsHWAccel:   plan.IsHWAccel,
					LogTail:     msg,
				})
			},
		)
		if err != nil {
			reportFail(err, "")
			return
		}

		if sampleRes.QualityUsed > 0 {
			qualityOverride = sampleRes.QualityUsed
		}

		// Dry-run mode: finish right after sample projection with zero disk changes!
		if profile.Safety.DryRun {
			projectedSaved := maxInt64(0, assign.File.SizeBytes-sampleRes.ProjectedTotalBytes)
			_ = a.reportComplete(context.Background(), jobID, models.JobCompleteRequest{
				NodeID:       a.nodeID,
				Status:       models.JobStatusCompleted,
				FileStatus:   models.FileStatusDryRunPassed,
				OriginalSize: assign.File.SizeBytes,
				OutputSize:   sampleRes.ProjectedTotalBytes,
				SavedBytes:   projectedSaved,
				EncoderUsed:  plan.Encoder,
				BackendUsed:  plan.Backend,
				QualityUsed:  qualityOverride,
				CommandLine:  plan.CommandPreview,
				Sample:       sampleRes,
			})
			return
		}

		if !sampleRes.Pass {
			if sampleRes.Decision == "remux_only" {
				remuxPlan, rErr := planner.DowngradeToRemuxOnly(probe, profile, a.caps)
				if rErr == nil && remuxPlan.Action == "remux" {
					log.Printf("[worker:%s] sample predicted %.1f%% savings on %s -> downgrading to fast remux-only",
						a.cfg.NodeName, sampleRes.ProjectedSavingsPct, assign.File.RelPath)
					plan = remuxPlan
					qualityOverride = 0
				} else {
					_ = a.reportComplete(context.Background(), jobID, models.JobCompleteRequest{
						NodeID:       a.nodeID,
						Status:       models.JobStatusSkipped,
						FileStatus:   models.FileStatusSkippedLowSavings,
						OriginalSize: assign.File.SizeBytes,
						EncoderUsed:  plan.Encoder,
						BackendUsed:  plan.Backend,
						QualityUsed:  qualityOverride,
						Sample:       sampleRes,
					})
					return
				}
			} else {
				log.Printf("[worker:%s] sample predicted %.1f%% savings (< %.1f%%) on %s -> skipping transcode in %dms",
					a.cfg.NodeName, sampleRes.ProjectedSavingsPct, profile.Video.MinSavingsPercent, assign.File.RelPath, sampleRes.ElapsedMillis)
				_ = a.reportComplete(context.Background(), jobID, models.JobCompleteRequest{
					NodeID:       a.nodeID,
					Status:       models.JobStatusSkipped,
					FileStatus:   models.FileStatusSkippedLowSavings,
					OriginalSize: assign.File.SizeBytes,
					EncoderUsed:  plan.Encoder,
					BackendUsed:  plan.Backend,
					QualityUsed:  qualityOverride,
					Sample:       sampleRes,
				})
				return
			}
		}
	} else if profile.Safety.DryRun {
		_ = a.reportComplete(context.Background(), jobID, models.JobCompleteRequest{
			NodeID:       a.nodeID,
			Status:       models.JobStatusCompleted,
			FileStatus:   models.FileStatusDryRunPassed,
			OriginalSize: assign.File.SizeBytes,
			EncoderUsed:  plan.Encoder,
			BackendUsed:  plan.Backend,
			CommandLine:  plan.CommandPreview,
		})
		return
	}

	// 3. Single-Pass FFmpeg Execution to fast local scratch.
	outExt := plan.TargetExtension
	if outExt == "" {
		outExt = filepath.Ext(localInputPath)
	}
	outTmp := filepath.Join(a.cfg.ScratchDir, fmt.Sprintf("enc_%s%s", jobID, outExt))
	defer os.Remove(outTmp)

	var estSize int64
	if sampleRes != nil {
		estSize = sampleRes.ProjectedTotalBytes
	}

	// Non-blocking progress dispatcher so slow/failed HTTP calls can never backpressure FFmpeg's stdout pipe.
	progCh := make(chan models.JobProgressUpdate, 1)
	progDone := make(chan struct{})
	go func() {
		defer close(progDone)
		for upd := range progCh {
			pctx, pcancel := context.WithTimeout(jobCtx, 5*time.Second)
			a.reportProgress(pctx, jobID, upd)
			pcancel()
		}
	}()

	var lastPush time.Time
	logTail, err := transcode.RunEncode(
		jobCtx, a.cfg.FFmpegPath, localInputPath, outTmp, plan,
		probe.DurationSec, qualityOverride, a.cfg.LowPriority, a.pauseCtrl,
		func(m transcode.ProgressMetrics) {
			if time.Since(lastPush) < 750*time.Millisecond && m.Percent < 100 {
				return
			}
			lastPush = time.Now()
			upd := models.JobProgressUpdate{
				NodeID:        a.nodeID,
				Status:        models.JobStatusTranscoding,
				Stage:         "encode",
				ProgressPct:   m.Percent,
				FPS:           m.FPS,
				Speed:         m.Speed,
				BitrateKbps:   m.BitrateKbps,
				ETASec:        m.ETASec,
				EncoderUsed:   plan.Encoder,
				BackendUsed:   plan.Backend,
				IsHWAccel:     plan.IsHWAccel,
				QualityUsed:   qualityOverride,
				EstimatedSize: estSize,
				CommandLine:   plan.CommandPreview,
				Sample:        sampleRes,
			}
			// Drop stale queued update in favor of latest metrics.
			select {
			case <-progCh:
			default:
			}
			select {
			case progCh <- upd:
			default:
			}
		},
	)
	close(progCh)
	<-progDone
	if err != nil {
		reportFail(err, logTail)
		return
	}

	// 4. Post-Encode Verification (streams, integrity, duration tolerance).
	a.reportProgress(jobCtx, jobID, models.JobProgressUpdate{
		NodeID:      a.nodeID,
		Status:      models.JobStatusVerifying,
		Stage:       "verify",
		ProgressPct: 99,
		EncoderUsed: plan.Encoder,
		BackendUsed: plan.Backend,
		IsHWAccel:   plan.IsHWAccel,
	})

	ver, err := transcode.VerifyOutput(jobCtx, a.cfg.FFprobePath, probe, plan, outTmp, profile.Safety)
	if err != nil {
		reportFail(err, logTail)
		return
	}

	// Final size sanity gate: never replace a file with a larger transcode!
	origSize := assign.File.SizeBytes
	if plan.VideoTranscode && ver.OutputBytes >= origSize {
		_ = a.reportComplete(context.Background(), jobID, models.JobCompleteRequest{
			NodeID:       a.nodeID,
			Status:       models.JobStatusSkipped,
			FileStatus:   models.FileStatusSkippedLowSavings,
			OriginalSize: origSize,
			OutputSize:   ver.OutputBytes,
			SavedBytes:   0,
			EncoderUsed:  plan.Encoder,
			BackendUsed:  plan.Backend,
			QualityUsed:  qualityOverride,
			CommandLine:  plan.CommandPreview,
			Sample:       sampleRes,
			ErrorMsg:     fmt.Sprintf("Encoded output (%d bytes) was not smaller than original (%d bytes)", ver.OutputBytes, origSize),
		})
		return
	}

	// 5. Safe Atomic Replacement (Direct path) OR HTTP Upload back to Server.
	if isDirect {
		finalLocalPath, modTime, err := transcode.AtomicReplace(localInputPath, outTmp, outExt, profile.Safety)
		if err != nil {
			reportFail(err, logTail)
			return
		}
		// Compute updated server-side RelPath and AbsPath if extension changed.
		newRel := replaceExt(assign.File.RelPath, outExt)
		newAbs := replaceExt(assign.File.AbsPath, outExt)
		_ = finalLocalPath

		_ = a.reportComplete(context.Background(), jobID, models.JobCompleteRequest{
			NodeID:           a.nodeID,
			Status:           models.JobStatusCompleted,
			FileStatus:       models.FileStatusCompleted,
			OriginalSize:     origSize,
			OutputSize:       ver.OutputBytes,
			SavedBytes:       origSize - ver.OutputBytes,
			NewRelPath:       newRel,
			NewAbsPath:       newAbs,
			NewModTimeUnix:   modTime,
			NewProbe:         ver.Probe,
			EncoderUsed:      plan.Encoder,
			BackendUsed:      plan.Backend,
			QualityUsed:      qualityOverride,
			CommandLine:      plan.CommandPreview,
			Sample:           sampleRes,
			LogTail:          logTail,
			ReplacedDirectly: true,
		})
		return
	}

	// Zero-mount remote worker: upload verified output to server for atomic replacement.
	a.reportProgress(jobCtx, jobID, models.JobProgressUpdate{
		NodeID:      a.nodeID,
		Status:      models.JobStatusUploading,
		Stage:       "upload",
		ProgressPct: 99.5,
		EncoderUsed: plan.Encoder,
		BackendUsed: plan.Backend,
	})

	uploadResp, err := a.uploadResult(jobCtx, assign.UploadURL, outTmp, outExt)
	if err != nil {
		reportFail(err, logTail)
		return
	}

	_ = a.reportComplete(context.Background(), jobID, models.JobCompleteRequest{
		NodeID:           a.nodeID,
		Status:           models.JobStatusCompleted,
		FileStatus:       models.FileStatusCompleted,
		OriginalSize:     origSize,
		OutputSize:       uploadResp.OutputSize,
		SavedBytes:       origSize - uploadResp.OutputSize,
		NewRelPath:       uploadResp.NewRelPath,
		NewAbsPath:       uploadResp.NewAbsPath,
		NewModTimeUnix:   uploadResp.NewModTime,
		NewProbe:         uploadResp.NewProbe,
		EncoderUsed:      plan.Encoder,
		BackendUsed:      plan.Backend,
		QualityUsed:      qualityOverride,
		CommandLine:      plan.CommandPreview,
		Sample:           sampleRes,
		LogTail:          logTail,
		ReplacedDirectly: false,
	})
}

func (a *Agent) resolveInputPath(ctx context.Context, assign models.JobAssignment) (localPath string, isDirect bool, err error) {
	mode := strings.ToLower(a.cfg.TransferMode)
	if mode == "" {
		mode = "auto"
	}

	if mode != "http" {
		mapped := mapServerPath(assign.File.AbsPath, a.cfg.PathMappings)
		if _, statErr := os.Stat(mapped); statErr == nil {
			return mapped, true, nil
		}
		if a.nodeMode == "embedded" {
			if _, statErr := os.Stat(assign.File.AbsPath); statErr == nil {
				return assign.File.AbsPath, true, nil
			}
		}
		if mode == "direct" {
			return "", false, fmt.Errorf("direct path not accessible on worker: %s (mapped from %s)", mapped, assign.File.AbsPath)
		}
	}

	// HTTP transfer fallback for remote workers without NAS mount.
	a.reportProgress(ctx, assign.Job.ID, models.JobProgressUpdate{
		NodeID: a.nodeID,
		Status: models.JobStatusQueued,
		Stage:  "download",
	})
	dlPath := filepath.Join(a.cfg.ScratchDir, fmt.Sprintf("src_%s%s", assign.Job.ID, filepath.Ext(assign.File.RelPath)))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, assign.DownloadURL, nil)
	if err != nil {
		return "", false, err
	}
	req.Header.Set("Authorization", "Bearer "+a.token)

	resp, err := a.xferClient.Do(req)
	if err != nil {
		return "", false, fmt.Errorf("download source from server: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return "", false, fmt.Errorf("download source HTTP %d", resp.StatusCode)
	}
	f, err := os.Create(dlPath)
	if err != nil {
		return "", false, err
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		_ = f.Close()
		_ = os.Remove(dlPath)
		return "", false, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(dlPath)
		return "", false, err
	}
	return dlPath, false, nil
}

type uploadResultResp struct {
	NewAbsPath string              `json:"new_abs_path"`
	NewRelPath string              `json:"new_rel_path"`
	NewModTime int64               `json:"new_mod_time"`
	OutputSize int64               `json:"output_size"`
	NewProbe   *models.ProbeResult `json:"new_probe"`
}

func (a *Agent) uploadResult(ctx context.Context, uploadURL, filePath, ext string) (*uploadResultResp, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	st, _ := f.Stat()
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, uploadURL+"?ext="+ext, f)
	if err != nil {
		return nil, err
	}
	if st != nil {
		req.ContentLength = st.Size()
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	req.Header.Set("Content-Type", "application/octet-stream")

	resp, err := a.xferClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("upload output to server: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("upload HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	var out uploadResultResp
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (a *Agent) reportProgress(ctx context.Context, jobID string, upd models.JobProgressUpdate) {
	_ = a.doJSON(ctx, http.MethodPost, "/api/worker/jobs/"+jobID+"/progress", upd, nil)
}

func (a *Agent) reportComplete(ctx context.Context, jobID string, req models.JobCompleteRequest) error {
	var lastErr error
	backoff := time.Second
	for attempt := 0; attempt < 5; attempt++ {
		reqCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		lastErr = a.doJSON(reqCtx, http.MethodPost, "/api/worker/jobs/"+jobID+"/complete", req, nil)
		cancel()
		if lastErr == nil {
			return nil
		}
		if attempt < 4 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(backoff):
				backoff *= 2
			}
		}
	}
	log.Printf("[worker:%s] failed to report completion for job %s after 5 attempts: %v", a.cfg.NodeName, jobID, lastErr)
	return lastErr
}

func (a *Agent) doJSON(ctx context.Context, method, path string, body any, out any) error {
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, a.serverURL+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+a.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := a.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("%s %s HTTP %d: %s", method, path, resp.StatusCode, strings.TrimSpace(string(msg)))
	}
	if out != nil && resp.StatusCode != http.StatusNoContent {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

func mapServerPath(serverPath string, mappings []models.PathMapping) string {
	normServer := strings.ReplaceAll(serverPath, "\\", "/")
	for _, m := range mappings {
		sp := strings.TrimRight(strings.ReplaceAll(m.ServerPrefix, "\\", "/"), "/")
		if sp == "" {
			continue
		}
		if strings.EqualFold(normServer, sp) || strings.HasPrefix(strings.ToLower(normServer), strings.ToLower(sp)+"/") {
			rest := strings.TrimPrefix(normServer[len(sp):], "/")
			return filepath.Join(m.LocalPrefix, filepath.FromSlash(rest))
		}
	}
	return serverPath
}

func replaceExt(path, newExt string) string {
	if newExt == "" {
		return path
	}
	if !strings.HasPrefix(newExt, ".") {
		newExt = "." + newExt
	}
	ext := filepath.Ext(path)
	return strings.TrimSuffix(path, ext) + newExt
}

func sanitizeID(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		}
	}
	if b.Len() == 0 {
		return "node"
	}
	return b.String()
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
