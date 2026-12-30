package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/muxarr/muxarr/internal/config"
	"github.com/muxarr/muxarr/internal/db"
	"github.com/muxarr/muxarr/internal/mediaserver"
	"github.com/muxarr/muxarr/internal/models"
	"github.com/muxarr/muxarr/internal/planner"
	"github.com/muxarr/muxarr/internal/scanner"
	"github.com/muxarr/muxarr/internal/scheduler"
	"github.com/muxarr/muxarr/internal/transcode"
	"github.com/muxarr/muxarr/web"
)

// Server hosts the HTTP REST API, worker coordination API, WebSocket hub, and embedded Web UI.
type Server struct {
	cfg       *config.Config
	store     *db.Store
	scanner   *scanner.Scanner
	monitor   *mediaserver.Monitor
	scheduler *scheduler.Scheduler
	hub       *WSHub
	httpSrv   *http.Server
}

func New(cfg *config.Config, store *db.Store) *Server {
	hub := NewWSHub()
	emit := func(ev models.WSEvent) { hub.Broadcast(ev) }

	mon := mediaserver.NewMonitor(store, emit)
	scan := scanner.New(store, cfg.FFprobePath, cfg.ScanConcurrency, emit)
	sched := scheduler.New(store, mon, emit)

	s := &Server{
		cfg:       cfg,
		store:     store,
		scanner:   scan,
		monitor:   mon,
		scheduler: sched,
		hub:       hub,
	}

	mux := http.NewServeMux()
	s.registerRoutes(mux)

	s.httpSrv = &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           corsMiddleware(mux),
		ReadHeaderTimeout: 15 * time.Second,
	}
	return s
}

// Handler returns the server's HTTP handler (useful for testing).
func (s *Server) Handler() http.Handler {
	return s.httpSrv.Handler
}

func (s *Server) Start(ctx context.Context) error {
	_ = s.store.RecoverInterruptedJobs()
	_ = os.MkdirAll(s.cfg.ScratchDir, 0o755)

	go s.monitor.Start(ctx)
	go s.scanner.StartPeriodic(ctx)
	go s.scheduler.StartReaper(ctx)

	go func() {
		<-ctx.Done()
		shCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = s.httpSrv.Shutdown(shCtx)
	}()

	log.Printf("[server] Muxarr %s listening on %s", config.Version, s.cfg.ListenAddr)
	err := s.httpSrv.ListenAndServe()
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}

func (s *Server) registerRoutes(mux *http.ServeMux) {
	// Health & WebSocket
	mux.HandleFunc("GET /api/health", s.handleHealth)
	mux.Handle("/api/ws", s.hub)

	// Dashboard
	mux.HandleFunc("GET /api/dashboard", s.handleDashboard)

	// Libraries
	mux.HandleFunc("GET /api/libraries", s.handleListLibraries)
	mux.HandleFunc("POST /api/libraries", s.handleCreateLibrary)
	mux.HandleFunc("PUT /api/libraries/{id}", s.handleUpdateLibrary)
	mux.HandleFunc("DELETE /api/libraries/{id}", s.handleDeleteLibrary)
	mux.HandleFunc("POST /api/libraries/{id}/scan", s.handleScanLibrary)

	// Files
	mux.HandleFunc("GET /api/files", s.handleListFiles)
	mux.HandleFunc("GET /api/files/{id}", s.handleGetFile)
	mux.HandleFunc("POST /api/files/{id}/requeue", s.handleRequeueFile)
	mux.HandleFunc("POST /api/files/{id}/skip", s.handleSkipFile)

	// Profiles
	mux.HandleFunc("GET /api/profiles", s.handleListProfiles)
	mux.HandleFunc("POST /api/profiles", s.handleCreateProfile)
	mux.HandleFunc("PUT /api/profiles/{id}", s.handleUpdateProfile)
	mux.HandleFunc("DELETE /api/profiles/{id}", s.handleDeleteProfile)

	// Nodes
	mux.HandleFunc("GET /api/nodes", s.handleListNodes)
	mux.HandleFunc("PUT /api/nodes/{id}", s.handleUpdateNode)
	mux.HandleFunc("DELETE /api/nodes/{id}", s.handleDeleteNode)

	// Jobs
	mux.HandleFunc("GET /api/jobs", s.handleListJobs)
	mux.HandleFunc("POST /api/jobs/{id}/cancel", s.handleCancelJob)

	// Settings & Media Server test
	mux.HandleFunc("GET /api/settings", s.handleGetSettings)
	mux.HandleFunc("PUT /api/settings", s.handleUpdateSettings)
	mux.HandleFunc("POST /api/settings/pause", s.handleTogglePause)
	mux.HandleFunc("POST /api/settings/test-mediaserver", s.handleTestMediaServer)

	// Worker Coordination Protocol (token authenticated)
	mux.HandleFunc("POST /api/worker/register", s.requireWorkerAuth(s.handleWorkerRegister))
	mux.HandleFunc("POST /api/worker/heartbeat", s.requireWorkerAuth(s.handleWorkerHeartbeat))
	mux.HandleFunc("POST /api/worker/claim", s.requireWorkerAuth(s.handleWorkerClaim))
	mux.HandleFunc("POST /api/worker/jobs/{id}/progress", s.requireWorkerAuth(s.handleWorkerProgress))
	mux.HandleFunc("POST /api/worker/jobs/{id}/complete", s.requireWorkerAuth(s.handleWorkerComplete))
	mux.HandleFunc("GET /api/worker/jobs/{id}/download", s.requireWorkerAuth(s.handleWorkerDownload))
	mux.HandleFunc("PUT /api/worker/jobs/{id}/upload", s.requireWorkerAuth(s.handleWorkerUpload))

	// Embedded Web UI (SPA fallback)
	mux.Handle("/", s.spaHandler())
}

func (s *Server) spaHandler() http.Handler {
	sub, err := fs.Sub(web.DistFS, "dist")
	if err != nil {
		return http.NotFoundHandler()
	}
	fileServer := http.FileServer(http.FS(sub))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			http.NotFound(w, r)
			return
		}
		clean := strings.TrimPrefix(filepath.ToSlash(filepath.Clean(r.URL.Path)), "/")
		if clean == "" || clean == "." {
			clean = "index.html"
		}
		if f, err := sub.Open(clean); err == nil {
			_ = f.Close()
			fileServer.ServeHTTP(w, r)
			return
		}
		// Fallback to index.html for client-side routing.
		data, err := fs.ReadFile(sub, "index.html")
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(data)
	})
}

func (s *Server) requireWorkerAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		settings, err := s.store.GetSettings()
		if err != nil {
			writeErr(w, http.StatusInternalServerError, "settings unavailable")
			return
		}
		expected := settings.WorkerToken
		auth := strings.TrimSpace(r.Header.Get("Authorization"))
		got := strings.TrimPrefix(auth, "Bearer ")
		if expected == "" || subtle.ConstantTimeCompare([]byte(got), []byte(expected)) != 1 {
			writeErr(w, http.StatusUnauthorized, "invalid worker token")
			return
		}
		next(w, r)
	}
}

// --- UI API Handlers ---

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"version": config.Version,
		"mode":    s.cfg.Mode,
	})
}

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	stats, err := s.store.GetDashboardCounts()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	settings, _ := s.store.GetSettings()
	nodes, _ := s.store.ListNodes()
	activeJobs, _ := s.store.ListJobs(true, 50)
	recentJobs, _ := s.store.ListJobs(false, 25)
	ps := s.scheduler.EffectivePause(time.Now())

	online := 0
	for _, n := range nodes {
		if n.Status != models.NodeStatusOffline {
			online++
		}
	}

	stats.OnlineNodes = online
	stats.TotalNodes = len(nodes)
	stats.GlobalPaused = settings.GlobalPaused
	stats.EffectivePause = ps.Paused
	stats.PauseReason = ps.Reason
	stats.PauseAction = ps.Action
	stats.ActiveJobs = activeJobs
	stats.RecentJobs = recentJobs
	stats.Nodes = nodes
	stats.MediaServers = s.monitor.Statuses()

	writeJSON(w, http.StatusOK, stats)
}

func (s *Server) handleListLibraries(w http.ResponseWriter, r *http.Request) {
	libs, err := s.store.ListLibraries()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, libs)
}

func (s *Server) handleCreateLibrary(w http.ResponseWriter, r *http.Request) {
	var lib models.Library
	if err := json.NewDecoder(r.Body).Decode(&lib); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(lib.Name) == "" || strings.TrimSpace(lib.Path) == "" {
		writeErr(w, http.StatusBadRequest, "name and path are required")
		return
	}
	if lib.ProfileID == "" {
		profiles, _ := s.store.ListProfiles()
		if len(profiles) > 0 {
			lib.ProfileID = profiles[0].ID
		}
	}
	lib.ID = ""
	created, err := s.store.UpsertLibrary(lib)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	// Trigger initial scan asynchronously if path exists.
	if _, statErr := os.Stat(created.Path); statErr == nil && created.Enabled {
		go func(id string) {
			if _, err := s.scanner.ScanLibrary(context.Background(), id); err != nil {
				log.Printf("[scanner] initial scan %s failed: %v", id, err)
			}
		}(created.ID)
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleUpdateLibrary(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var lib models.Library
	if err := json.NewDecoder(r.Body).Decode(&lib); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	lib.ID = id
	updated, err := s.store.UpsertLibrary(lib)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if updated.Enabled {
		go func(lid string) {
			if _, err := s.scanner.ScanLibrary(context.Background(), lid); err != nil {
				log.Printf("[scanner] rescan after library update %s: %v", lid, err)
			}
		}(updated.ID)
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteLibrary(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.DeleteLibrary(id); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"deleted": id})
}

func (s *Server) handleScanLibrary(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.store.GetLibrary(id); err != nil {
		writeErr(w, http.StatusNotFound, "library not found")
		return
	}
	if r.URL.Query().Get("sync") == "1" {
		summary, err := s.scanner.ScanLibrary(r.Context(), id)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, summary)
		return
	}
	go func() {
		if _, err := s.scanner.ScanLibrary(context.Background(), id); err != nil {
			log.Printf("[scanner] scan %s failed: %v", id, err)
		}
	}()
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "scanning", "library_id": id})
}

func (s *Server) handleListFiles(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	offset, _ := strconv.Atoi(q.Get("offset"))
	files, total, err := s.store.ListMediaFiles(db.FileFilter{
		LibraryID: q.Get("library_id"),
		Status:    q.Get("status"),
		Search:    q.Get("search"),
		Limit:     limit,
		Offset:    offset,
	})
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"files": files,
		"total": total,
	})
}

func (s *Server) handleGetFile(w http.ResponseWriter, r *http.Request) {
	f, err := s.store.GetMediaFile(r.PathValue("id"))
	if err != nil {
		writeErr(w, http.StatusNotFound, "file not found")
		return
	}
	// Refresh preview plan if probe is present.
	if f.Probe != nil {
		if lib, err := s.store.GetLibrary(f.LibraryID); err == nil {
			if prof, err := s.store.GetProfile(lib.ProfileID); err == nil {
				var caps models.HardwareCapabilities
				if nodes, err := s.store.ListNodes(); err == nil {
					for _, n := range nodes {
						if n.Status != models.NodeStatusOffline && len(n.Capabilities.Encoders) > 0 {
							caps = n.Capabilities
							break
						}
					}
				}
				if p, err := planner.Plan(f.Probe, *prof, caps); err == nil {
					f.Plan = p
				}
			}
		}
	}
	writeJSON(w, http.StatusOK, f)
}

func (s *Server) handleRequeueFile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.SetMediaFileStatus(id, models.FileStatusQueued, ""); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": models.FileStatusQueued})
}

func (s *Server) handleSkipFile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.SetMediaFileStatus(id, models.FileStatusSkippedOptimal, ""); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": models.FileStatusSkippedOptimal})
}

func (s *Server) handleListProfiles(w http.ResponseWriter, r *http.Request) {
	profiles, err := s.store.ListProfiles()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, profiles)
}

func (s *Server) handleCreateProfile(w http.ResponseWriter, r *http.Request) {
	var p models.Profile
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if strings.TrimSpace(p.Name) == "" {
		writeErr(w, http.StatusBadRequest, "profile name is required")
		return
	}
	p.ID = db.NewID("prof")
	if err := s.store.UpsertProfile(p); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

func (s *Server) handleUpdateProfile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var p models.Profile
	if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	p.ID = id
	if err := s.store.UpsertProfile(p); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	// Instantly re-evaluate all enabled libraries using this profile (uses cached ffprobe data).
	go func(profileID string) {
		libs, err := s.store.ListLibraries()
		if err != nil {
			return
		}
		for _, lib := range libs {
			if lib.Enabled && lib.ProfileID == profileID {
				_, _ = s.scanner.ScanLibrary(context.Background(), lib.ID)
			}
		}
	}(p.ID)
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) handleDeleteProfile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.DeleteProfile(id); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"deleted": id})
}

func (s *Server) handleListNodes(w http.ResponseWriter, r *http.Request) {
	nodes, err := s.store.ListNodes()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, nodes)
}

func (s *Server) handleUpdateNode(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Name         string               `json:"name"`
		GPUSlots     int                  `json:"gpu_slots"`
		CPUSlots     int                  `json:"cpu_slots"`
		Paused       bool                 `json:"paused"`
		TransferMode string               `json:"transfer_mode"`
		PathMappings []models.PathMapping `json:"path_mappings"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.UpdateNodeSettings(id, req.Name, req.GPUSlots, req.CPUSlots, req.Paused, req.TransferMode, req.PathMappings); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	node, _ := s.store.GetNode(id)
	s.hub.Broadcast(models.WSEvent{Type: "node_updated", Payload: node})
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) handleDeleteNode(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if err := s.store.DeleteNode(id); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"deleted": id})
}

func (s *Server) handleListJobs(w http.ResponseWriter, r *http.Request) {
	active := r.URL.Query().Get("active") == "1"
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	jobs, err := s.store.ListJobs(active, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, jobs)
}

func (s *Server) handleCancelJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	job, err := s.store.GetJob(id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "job not found")
		return
	}
	if err := s.store.CancelJob(id); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = s.store.SetMediaFileStatus(job.FileID, models.FileStatusQueued, "")
	s.hub.Broadcast(models.WSEvent{Type: "job_canceled", Payload: map[string]string{"job_id": id}})
	writeJSON(w, http.StatusOK, map[string]string{"canceled": id})
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	settings, err := s.store.GetSettings()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, settings)
}

func (s *Server) handleUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var settings models.AppSettings
	if err := json.NewDecoder(r.Body).Decode(&settings); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	existing, err := s.store.GetSettings()
	if err == nil && settings.WorkerToken == "" {
		settings.WorkerToken = existing.WorkerToken
	}
	for i := range settings.MediaServers {
		if settings.MediaServers[i].ID == "" {
			settings.MediaServers[i].ID = db.NewID("ms")
		}
	}
	if err := s.store.SaveSettings(settings); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	go s.monitor.PollOnce(context.Background())
	writeJSON(w, http.StatusOK, settings)
}

func (s *Server) handleTogglePause(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Paused bool `json:"paused"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	settings, err := s.store.GetSettings()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	settings.GlobalPaused = body.Paused
	if err := s.store.SaveSettings(settings); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.hub.Broadcast(models.WSEvent{Type: "pause_updated", Payload: map[string]bool{"global_paused": body.Paused}})
	writeJSON(w, http.StatusOK, settings)
}

func (s *Server) handleTestMediaServer(w http.ResponseWriter, r *http.Request) {
	var cfg models.MediaServerConfig
	if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	st := mediaserver.TestConnection(r.Context(), cfg)
	writeJSON(w, http.StatusOK, st)
}

// --- Worker Protocol Handlers ---

func (s *Server) handleWorkerRegister(w http.ResponseWriter, r *http.Request) {
	var req models.WorkerRegisterRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if req.ID == "" {
		req.ID = db.NewID("node")
	}
	existing, _ := s.store.GetNode(req.ID)
	node := models.Node{
		ID:           req.ID,
		Name:         req.Name,
		Mode:         req.Mode,
		OS:           req.OS,
		Arch:         req.Arch,
		Hostname:     req.Hostname,
		Status:       models.NodeStatusOnline,
		GPUSlots:     req.GPUSlots,
		CPUSlots:     req.CPUSlots,
		TransferMode: req.TransferMode,
		PathMappings: req.PathMappings,
		Capabilities: req.Capabilities,
		Version:      req.Version,
		LastSeenAt:   time.Now().UTC(),
	}
	// Preserve user-edited slot/pause overrides if node already existed.
	if existing != nil {
		node.GPUSlots = existing.GPUSlots
		node.CPUSlots = existing.CPUSlots
		node.Paused = existing.Paused
		if node.Paused {
			node.Status = models.NodeStatusPaused
		}
		if len(existing.PathMappings) > 0 && len(req.PathMappings) == 0 {
			node.PathMappings = existing.PathMappings
		}
		node.CreatedAt = existing.CreatedAt
	}

	if err := s.store.UpsertNode(node); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.hub.Broadcast(models.WSEvent{Type: "node_updated", Payload: node})
	writeJSON(w, http.StatusOK, node)
}

func (s *Server) handleWorkerHeartbeat(w http.ResponseWriter, r *http.Request) {
	var req models.WorkerHeartbeatRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	_ = s.store.UpdateNodeHeartbeat(req.NodeID, req.ActiveGPU, req.ActiveCPU)
	node, err := s.store.GetNode(req.NodeID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "node not registered")
		return
	}

	ps := s.scheduler.EffectivePause(time.Now())
	canceled, _ := s.store.ListCanceledJobsForNode(req.NodeID)

	resp := models.WorkerHeartbeatResponse{
		Paused:         ps.Paused || node.Paused,
		SuspendActive:  ps.Paused && ps.Action == "suspend_workers",
		PauseReason:    ps.Reason,
		CanceledJobIDs: canceled,
		GPUSlots:       node.GPUSlots,
		CPUSlots:       node.CPUSlots,
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleWorkerClaim(w http.ResponseWriter, r *http.Request) {
	var req models.WorkerClaimRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	baseURL := fmt.Sprintf("%s://%s", scheme, r.Host)

	assignment, err := s.scheduler.ClaimJob(req, baseURL)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if assignment == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, http.StatusOK, assignment)
}

func (s *Server) handleWorkerProgress(w http.ResponseWriter, r *http.Request) {
	jobID := r.PathValue("id")
	var upd models.JobProgressUpdate
	if err := json.NewDecoder(r.Body).Decode(&upd); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := s.store.UpdateJobProgress(jobID, upd); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if job, err := s.store.GetJob(jobID); err == nil {
		s.hub.Broadcast(models.WSEvent{Type: "job_progress", Payload: job})
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleWorkerComplete(w http.ResponseWriter, r *http.Request) {
	jobID := r.PathValue("id")
	var req models.JobCompleteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	job, err := s.store.GetJob(jobID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "job not found")
		return
	}

	// If job was already canceled by user while worker finished, respect cancelation.
	if job.Status == models.JobStatusCanceled && req.Status != models.JobStatusCompleted {
		writeJSON(w, http.StatusOK, map[string]string{"status": "canceled"})
		return
	}

	if err := s.store.CompleteJob(jobID, req); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if req.FileStatus != "" {
		if err := s.store.UpdateMediaFileAfterJob(job.FileID, req); err != nil {
			log.Printf("[server] update file %s after job %s: %v", job.FileID, jobID, err)
		}
	}

	if updatedJob, err := s.store.GetJob(jobID); err == nil {
		s.hub.Broadcast(models.WSEvent{Type: "job_updated", Payload: updatedJob})
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (s *Server) handleWorkerDownload(w http.ResponseWriter, r *http.Request) {
	jobID := r.PathValue("id")
	job, err := s.store.GetJob(jobID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "job not found")
		return
	}
	file, err := s.store.GetMediaFile(job.FileID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "file not found")
		return
	}
	http.ServeFile(w, r, file.AbsPath)
}

func (s *Server) handleWorkerUpload(w http.ResponseWriter, r *http.Request) {
	jobID := r.PathValue("id")
	job, err := s.store.GetJob(jobID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "job not found")
		return
	}
	file, err := s.store.GetMediaFile(job.FileID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "file not found")
		return
	}
	lib, err := s.store.GetLibrary(file.LibraryID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "library not found")
		return
	}
	prof, err := s.store.GetProfile(lib.ProfileID)
	if err != nil {
		writeErr(w, http.StatusNotFound, "profile not found")
		return
	}

	ext := r.URL.Query().Get("ext")
	if ext == "" {
		ext = filepath.Ext(file.AbsPath)
	}
	if !strings.HasPrefix(ext, ".") {
		ext = "." + ext
	}

	tmpPath := filepath.Join(s.cfg.ScratchDir, fmt.Sprintf("upload_%s%s", jobID, ext))
	out, err := os.Create(tmpPath)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	_, copyErr := io.Copy(out, r.Body)
	closeErr := out.Close()
	if copyErr != nil || closeErr != nil {
		_ = os.Remove(tmpPath)
		writeErr(w, http.StatusInternalServerError, "failed writing uploaded media")
		return
	}

	ver, err := transcode.VerifyOutput(r.Context(), s.cfg.FFprobePath, file.Probe, file.Plan, tmpPath, prof.Safety)
	if err != nil {
		_ = os.Remove(tmpPath)
		writeErr(w, http.StatusUnprocessableEntity, err.Error())
		return
	}

	finalPath, modTime, err := transcode.AtomicReplace(file.AbsPath, tmpPath, ext, prof.Safety)
	if err != nil {
		_ = os.Remove(tmpPath)
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	newRel := file.RelPath
	if rel, err := filepath.Rel(lib.Path, finalPath); err == nil {
		newRel = filepath.ToSlash(rel)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"new_abs_path":     finalPath,
		"new_rel_path":     newRel,
		"new_mod_time":     modTime,
		"output_size":      ver.OutputBytes,
		"new_probe":        ver.Probe,
	})
}

// --- Helpers ---

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
