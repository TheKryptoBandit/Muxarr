package scanner

import (
	"context"
	"encoding/json"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/muxarr/muxarr/internal/db"
	"github.com/muxarr/muxarr/internal/ffprobe"
	"github.com/muxarr/muxarr/internal/models"
	"github.com/muxarr/muxarr/internal/planner"
)

// ScanSummary reports the outcome of a library scan.
type ScanSummary struct {
	LibraryID   string `json:"library_id"`
	LibraryName string `json:"library_name"`
	Scanned     int    `json:"scanned"`
	Unchanged   int    `json:"unchanged"`
	Probed      int    `json:"probed"`
	Queued      int    `json:"queued"`
	Optimal     int    `json:"optimal"`
	Removed     int    `json:"removed"`
	Errors      int    `json:"errors"`
	DurationMs  int64  `json:"duration_ms"`
}

// Scanner performs fast incremental library indexing backed by SQLite.
type Scanner struct {
	store       *db.Store
	ffprobePath string
	concurrency int
	onEvent     func(models.WSEvent)

	mu       sync.Mutex
	scanning map[string]bool
}

func New(store *db.Store, ffprobePath string, concurrency int, onEvent func(models.WSEvent)) *Scanner {
	if concurrency <= 0 {
		concurrency = 4
	}
	return &Scanner{
		store:       store,
		ffprobePath: ffprobePath,
		concurrency: concurrency,
		onEvent:     onEvent,
		scanning:    make(map[string]bool),
	}
}

func (s *Scanner) IsScanning(libraryID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.scanning[libraryID]
}

// StartPeriodic runs automatic incremental scans based on each library's ScanIntervalMin.
func (s *Scanner) StartPeriodic(ctx context.Context) {
	ticker := time.NewTicker(1 * time.Minute)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			libs, err := s.store.ListLibraries()
			if err != nil {
				continue
			}
			now := time.Now().UTC()
			for _, lib := range libs {
				if !lib.Enabled || lib.ScanIntervalMin <= 0 {
					continue
				}
				due := lib.LastScanAt == nil || now.Sub(*lib.LastScanAt) >= time.Duration(lib.ScanIntervalMin)*time.Minute
				if due && !s.IsScanning(lib.ID) {
					libID := lib.ID
					go func() {
						if _, err := s.ScanLibrary(ctx, libID); err != nil {
							log.Printf("[scanner] periodic scan %s error: %v", libID, err)
						}
					}()
				}
			}
		}
	}
}

type discoveredFile struct {
	relPath     string
	absPath     string
	size        int64
	modTime     int64
	snapID      string
	cachedProbe *models.ProbeResult
}

// ScanLibrary performs an incremental walk of a library directory.
// Unchanged files with the same (size, mtime, rule_hash) are skipped in microseconds.
func (s *Scanner) ScanLibrary(ctx context.Context, libraryID string) (*ScanSummary, error) {
	s.mu.Lock()
	if s.scanning[libraryID] {
		s.mu.Unlock()
		return nil, nil
	}
	s.scanning[libraryID] = true
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.scanning, libraryID)
		s.mu.Unlock()
	}()

	start := time.Now()
	lib, err := s.store.GetLibrary(libraryID)
	if err != nil {
		return nil, err
	}
	profile, err := s.store.GetProfile(lib.ProfileID)
	if err != nil {
		return nil, err
	}

	if _, err := os.Stat(lib.Path); err != nil {
		return nil, err
	}

	s.emit("scan_started", map[string]any{
		"library_id":   lib.ID,
		"library_name": lib.Name,
	})

	snapshots, err := s.store.ListLibrarySnapshots(lib.ID)
	if err != nil {
		return nil, err
	}

	ruleHash := planner.ComputeRuleHash(*profile)
	extSet := make(map[string]bool, len(lib.Extensions))
	for _, e := range lib.Extensions {
		e = strings.ToLower(strings.TrimSpace(e))
		if e != "" && !strings.HasPrefix(e, ".") {
			e = "." + e
		}
		if e != "" {
			extSet[e] = true
		}
	}

	seen := make(map[string]bool, len(snapshots))
	var (
		toProbe   []discoveredFile
		scanned   int
		unchanged int
	)

	walkErr := filepath.WalkDir(lib.Path, func(path string, d fs.DirEntry, err error) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return nil
		}
		name := d.Name()
		if d.IsDir() {
			if path != lib.Path && shouldExclude(name, lib.ExcludePatterns) {
				return filepath.SkipDir
			}
			return nil
		}
		if shouldExclude(name, lib.ExcludePatterns) {
			return nil
		}
		ext := strings.ToLower(filepath.Ext(name))
		if len(extSet) > 0 && !extSet[ext] {
			return nil
		}

		info, err := d.Info()
		if err != nil {
			return nil
		}

		rel, err := filepath.Rel(lib.Path, path)
		if err != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		seen[relSlash] = true
		scanned++

		if snap, ok := snapshots[relSlash]; ok {
			if snap.Status == models.FileStatusProcessing {
				unchanged++
				return nil
			}
			if snap.SizeBytes == info.Size() && snap.ModTimeUnix == info.ModTime().Unix() && snap.RuleHash == ruleHash {
				unchanged++
				return nil
			}
			var cached *models.ProbeResult
			if snap.SizeBytes == info.Size() && snap.ModTimeUnix == info.ModTime().Unix() && snap.ProbeJSON != "" {
				var pr models.ProbeResult
				if json.Unmarshal([]byte(snap.ProbeJSON), &pr) == nil && pr.PrimaryVideo != nil {
					cached = &pr
				}
			}
			toProbe = append(toProbe, discoveredFile{
				relPath:     relSlash,
				absPath:     path,
				size:        info.Size(),
				modTime:     info.ModTime().Unix(),
				snapID:      snap.ID,
				cachedProbe: cached,
			})
			return nil
		}

		toProbe = append(toProbe, discoveredFile{
			relPath: relSlash,
			absPath: path,
			size:    info.Size(),
			modTime: info.ModTime().Unix(),
		})
		return nil
	})
	if walkErr != nil {
		return nil, walkErr
	}

	// Remove entries whose files no longer exist on disk.
	var removedIDs []string
	for rel, snap := range snapshots {
		if !seen[rel] && snap.Status != models.FileStatusProcessing {
			removedIDs = append(removedIDs, snap.ID)
		}
	}
	if len(removedIDs) > 0 {
		_ = s.store.DeleteMediaFilesByIDs(removedIDs)
	}

	// Probe changed/new files concurrently with bounded workers.
	var (
		probedCount  int64
		queuedCount  int64
		optimalCount int64
		errorCount   int64
	)

	workCh := make(chan discoveredFile, len(toProbe))
	for _, f := range toProbe {
		workCh <- f
	}
	close(workCh)

	var wg sync.WaitGroup
	workers := s.concurrency
	if workers > len(toProbe) && len(toProbe) > 0 {
		workers = len(toProbe)
	}
	if workers == 0 {
		workers = 1
	}

	// Use best known online node capabilities for preview planning if available.
	previewCaps := s.bestPreviewCapabilities()

	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for item := range workCh {
				if ctx.Err() != nil {
					return
				}
				var (
					probeRes *models.ProbeResult
					err      error
				)
				if item.cachedProbe != nil {
					probeRes = item.cachedProbe
				} else {
					probeRes, err = ffprobe.Probe(ctx, s.ffprobePath, item.absPath)
					if err != nil {
						atomic.AddInt64(&errorCount, 1)
						_ = s.store.UpsertMediaFile(models.MediaFile{
							ID:           item.snapID,
							LibraryID:    lib.ID,
							RelPath:      item.relPath,
							AbsPath:      item.absPath,
							SizeBytes:    item.size,
							ModTimeUnix:  item.modTime,
							Status:       models.FileStatusFailed,
							RuleHash:     ruleHash,
							OriginalSize: item.size,
							ErrorMsg:     err.Error(),
						})
						continue
					}
					atomic.AddInt64(&probedCount, 1)
				}

				mf := models.MediaFile{
					ID:           item.snapID,
					LibraryID:    lib.ID,
					RelPath:      item.relPath,
					AbsPath:      item.absPath,
					SizeBytes:    item.size,
					ModTimeUnix:  item.modTime,
					RuleHash:     ruleHash,
					Probe:        probeRes,
					OriginalSize: item.size,
					DurationSec:  probeRes.DurationSec,
					IsHDR:        probeRes.IsHDR,
					Resolution:   probeRes.ResolutionTag,
				}
				if probeRes.PrimaryVideo != nil {
					mf.VideoCodec = probeRes.PrimaryVideo.CodecName
				}

				plan, err := planner.Plan(probeRes, *profile, previewCaps)
				if err != nil {
					mf.Status = models.FileStatusFailed
					mf.ErrorMsg = err.Error()
					atomic.AddInt64(&errorCount, 1)
				} else {
					mf.Plan = plan
					if plan.Action == "noop" {
						mf.Status = models.FileStatusSkippedOptimal
						atomic.AddInt64(&optimalCount, 1)
					} else {
						mf.Status = models.FileStatusQueued
						atomic.AddInt64(&queuedCount, 1)
					}
				}
				_ = s.store.UpsertMediaFile(mf)
			}
		}()
	}
	wg.Wait()

	durMs := time.Since(start).Milliseconds()
	_ = s.store.UpdateLibraryScanStats(lib.ID, time.Now().UTC(), durMs)

	summary := &ScanSummary{
		LibraryID:   lib.ID,
		LibraryName: lib.Name,
		Scanned:     scanned,
		Unchanged:   unchanged,
		Probed:      int(probedCount),
		Queued:      int(queuedCount),
		Optimal:     int(optimalCount),
		Removed:     len(removedIDs),
		Errors:      int(errorCount),
		DurationMs:  durMs,
	}
	s.emit("scan_completed", summary)
	return summary, nil
}

func (s *Scanner) bestPreviewCapabilities() models.HardwareCapabilities {
	nodes, err := s.store.ListNodes()
	if err != nil {
		return models.HardwareCapabilities{}
	}
	for _, n := range nodes {
		if n.Status != models.NodeStatusOffline && len(n.Capabilities.Encoders) > 0 {
			return n.Capabilities
		}
	}
	return models.HardwareCapabilities{}
}

func shouldExclude(name string, patterns []string) bool {
	lower := strings.ToLower(name)
	if strings.Contains(lower, ".muxarr.") || lower == ".muxarr_backup" {
		return true
	}
	for _, pat := range patterns {
		pat = strings.TrimSpace(pat)
		if pat == "" {
			continue
		}
		if matched, _ := filepath.Match(strings.ToLower(pat), lower); matched {
			return true
		}
	}
	return false
}

func (s *Scanner) emit(eventType string, payload any) {
	if s.onEvent != nil {
		s.onEvent(models.WSEvent{
			Type:      eventType,
			Payload:   payload,
			Timestamp: time.Now().UTC(),
		})
	}
}
