package scheduler

import (
	"context"
	"fmt"
	"log"
	"path/filepath"
	"sync"
	"time"

	"github.com/muxarr/muxarr/internal/db"
	"github.com/muxarr/muxarr/internal/mediaserver"
	"github.com/muxarr/muxarr/internal/models"
	"github.com/muxarr/muxarr/internal/planner"
)

// PauseState describes why and how job dispatch is currently restricted.
type PauseState struct {
	Paused     bool
	Action     string // "hold_queue" or "suspend_workers"
	Reason     string
	MaxWorkers int // 0 = unlimited
}

// Scheduler coordinates job assignment, capability matching, schedule windows,
// stream-guard pausing, and stale worker recovery.
type Scheduler struct {
	store   *db.Store
	monitor *mediaserver.Monitor
	onEvent func(models.WSEvent)

	mu sync.Mutex
}

func New(store *db.Store, monitor *mediaserver.Monitor, onEvent func(models.WSEvent)) *Scheduler {
	return &Scheduler{
		store:   store,
		monitor: monitor,
		onEvent: onEvent,
	}
}

// StartReaper marks dead workers offline, reaps stalled jobs, and requeues orphaned work every 30s.
func (s *Scheduler) StartReaper(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			stale, err := s.store.MarkStaleNodesOffline(90 * time.Second)
			if err == nil && len(stale) > 0 {
				log.Printf("[scheduler] marked %d stale node(s) offline; requeuing orphaned jobs", len(stale))
				_ = s.store.RequeueJobsForOfflineNodes(stale)
				s.emit("nodes_updated", nil)
			}
			// Reap jobs that have stopped reporting progress (unless workers are suspended by Stream Guard).
			ps := s.EffectivePause(time.Now())
			if !(ps.Paused && ps.Action == "suspend_workers") {
				if reaped, err := s.store.ReapStalledJobs(20 * time.Minute); err == nil && reaped > 0 {
					log.Printf("[scheduler] reaped %d stalled job(s) with no progress updates; requeued files", reaped)
					s.emit("job_updated", nil)
				}
			}
		}
	}
}

// EffectivePause evaluates manual pause, Plex/Jellyfin/Emby playback guard, and schedule windows.
func (s *Scheduler) EffectivePause(now time.Time) PauseState {
	settings, err := s.store.GetSettings()
	if err != nil {
		return PauseState{}
	}
	if settings.GlobalPaused {
		return PauseState{
			Paused: true,
			Action: "hold_queue",
			Reason: "Paused globally",
		}
	}

	if s.monitor != nil {
		if paused, action, reason := s.monitor.PauseState(); paused {
			return PauseState{
				Paused: true,
				Action: action,
				Reason: reason,
			}
		}
	}

	return evaluateSchedule(settings.Schedule, now)
}

func evaluateSchedule(sched models.ScheduleConfig, now time.Time) PauseState {
	if !sched.Enabled || len(sched.Windows) == 0 {
		return PauseState{}
	}
	loc := time.Local
	if sched.Timezone != "" && sched.Timezone != "Local" {
		if parsed, err := time.LoadLocation(sched.Timezone); err == nil {
			loc = parsed
		}
	}
	localNow := now.In(loc)
	dow := int(localNow.Weekday())
	hour := localNow.Hour()

	for _, w := range sched.Windows {
		if w.DayOfWeek != -1 && w.DayOfWeek != dow {
			continue
		}
		if !hourInWindow(hour, w.StartHour, w.EndHour) {
			continue
		}
		switch w.Mode {
		case "paused":
			return PauseState{
				Paused: true,
				Action: "hold_queue",
				Reason: fmt.Sprintf("Scheduled pause window (%02d:00–%02d:00)", w.StartHour, w.EndHour),
			}
		case "throttled":
			return PauseState{
				Paused:     false,
				MaxWorkers: w.MaxWorkers,
				Reason:     fmt.Sprintf("Scheduled throttle (max %d active jobs)", w.MaxWorkers),
			}
		case "full":
			return PauseState{}
		}
	}
	return PauseState{}
}

func hourInWindow(hour, start, end int) bool {
	if start == end {
		return true
	}
	if start < end {
		return hour >= start && hour < end
	}
	// Overnight wrap (e.g. 22 -> 6)
	return hour >= start || hour < end
}

// ClaimJob atomically matches the best queued file to a requesting worker node.
func (s *Scheduler) ClaimJob(req models.WorkerClaimRequest, baseURL string) (*models.JobAssignment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if req.FreeGPUSlots <= 0 && req.FreeCPUSlots <= 0 {
		return nil, nil
	}

	ps := s.EffectivePause(time.Now())
	if ps.Paused {
		return nil, nil
	}

	node, err := s.store.GetNode(req.NodeID)
	if err != nil || node.Paused {
		return nil, nil
	}

	if ps.MaxWorkers > 0 {
		activeJobs, err := s.store.ListJobs(true, 200)
		if err == nil && len(activeJobs) >= ps.MaxWorkers {
			return nil, nil
		}
	}

	files, _, err := s.store.ListMediaFiles(db.FileFilter{
		Status: models.FileStatusQueued,
		Limit:  30,
	})
	if err != nil || len(files) == 0 {
		return nil, err
	}

	libCache := map[string]*models.Library{}
	profCache := map[string]*models.Profile{}

	for _, f := range files {
		lib, ok := libCache[f.LibraryID]
		if !ok {
			lib, err = s.store.GetLibrary(f.LibraryID)
			if err != nil {
				continue
			}
			libCache[f.LibraryID] = lib
		}
		if !lib.Enabled {
			continue
		}

		prof, ok := profCache[lib.ProfileID]
		if !ok {
			prof, err = s.store.GetProfile(lib.ProfileID)
			if err != nil {
				continue
			}
			profCache[lib.ProfileID] = prof
		}

		if f.Probe == nil || f.Probe.PrimaryVideo == nil {
			continue
		}

		caps := node.Capabilities
		if caps.OS == "" {
			caps.OS = node.OS
		}
		plan, err := planner.Plan(f.Probe, *prof, caps)
		if err != nil {
			// This worker lacks the required codec encoder; let another worker handle it.
			continue
		}

		if plan.Action == "noop" {
			_ = s.store.SetMediaFileStatus(f.ID, models.FileStatusSkippedOptimal, "")
			continue
		}

		// Slot matching: HW transcodes require a free GPU slot; CPU transcodes and remuxes use a CPU slot
		// (or fall back to GPU slot if a GPU-only worker is doing a fast remux).
		if plan.IsHWAccel {
			if req.FreeGPUSlots <= 0 {
				continue
			}
		} else if plan.VideoTranscode {
			if req.FreeCPUSlots <= 0 {
				continue
			}
		} else {
			if req.FreeCPUSlots <= 0 && req.FreeGPUSlots <= 0 {
				continue
			}
		}

		now := time.Now().UTC()
		job := models.Job{
			ID:           db.NewID("job"),
			FileID:       f.ID,
			LibraryID:    f.LibraryID,
			FileName:     filepath.Base(f.RelPath),
			RelPath:      f.RelPath,
			NodeID:       node.ID,
			NodeName:     node.Name,
			Status:       models.JobStatusQueued,
			Stage:        "init",
			EncoderUsed:  plan.Encoder,
			BackendUsed:  plan.Backend,
			IsHWAccel:    plan.IsHWAccel,
			QualityUsed:  plan.QualityValue,
			OriginalSize: f.SizeBytes,
			CommandLine:  plan.CommandPreview,
			StartedAt:    &now,
			CreatedAt:    now,
		}

		if err := s.store.SetMediaFileStatus(f.ID, models.FileStatusProcessing, ""); err != nil {
			return nil, err
		}
		if err := s.store.CreateJob(job); err != nil {
			_ = s.store.SetMediaFileStatus(f.ID, models.FileStatusQueued, "")
			return nil, err
		}

		s.emit("job_updated", job)

		return &models.JobAssignment{
			Job:         job,
			File:        f,
			Profile:     *prof,
			Plan:        *plan,
			DownloadURL: fmt.Sprintf("%s/api/worker/jobs/%s/download", baseURL, job.ID),
			UploadURL:   fmt.Sprintf("%s/api/worker/jobs/%s/upload", baseURL, job.ID),
		}, nil
	}

	return nil, nil
}

func (s *Scheduler) emit(eventType string, payload any) {
	if s.onEvent != nil {
		s.onEvent(models.WSEvent{
			Type:      eventType,
			Payload:   payload,
			Timestamp: time.Now().UTC(),
		})
	}
}
