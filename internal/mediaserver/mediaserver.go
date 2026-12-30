package mediaserver

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/muxarr/muxarr/internal/db"
	"github.com/muxarr/muxarr/internal/models"
)

// Monitor periodically polls configured Plex, Jellyfin, and Emby servers
// to detect active viewer streams and pause/throttle transcoding automatically.
type Monitor struct {
	store   *db.Store
	client  *http.Client
	onEvent func(models.WSEvent)

	mu       sync.RWMutex
	statuses []models.MediaServerStatus
}

func NewMonitor(store *db.Store, onEvent func(models.WSEvent)) *Monitor {
	return &Monitor{
		store: store,
		client: &http.Client{
			Timeout: 8 * time.Second,
		},
		onEvent:  onEvent,
		statuses: []models.MediaServerStatus{},
	}
}

// Start runs the background polling loop until ctx is canceled.
func (m *Monitor) Start(ctx context.Context) {
	m.PollOnce(ctx)
	for {
		interval := 15 * time.Second
		if settings, err := m.store.GetSettings(); err == nil && settings.StreamPollIntervalSec >= 5 {
			interval = time.Duration(settings.StreamPollIntervalSec) * time.Second
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(interval):
			m.PollOnce(ctx)
		}
	}
}

// PollOnce refreshes the live status of all enabled media servers immediately.
func (m *Monitor) PollOnce(ctx context.Context) []models.MediaServerStatus {
	settings, err := m.store.GetSettings()
	if err != nil {
		return nil
	}

	var results []models.MediaServerStatus
	for _, cfg := range settings.MediaServers {
		if !cfg.Enabled {
			continue
		}
		st := PollServer(ctx, m.client, cfg)
		results = append(results, st)
	}
	if results == nil {
		results = []models.MediaServerStatus{}
	}

	m.mu.Lock()
	m.statuses = results
	m.mu.Unlock()

	if m.onEvent != nil {
		m.onEvent(models.WSEvent{
			Type:      "stream_status",
			Payload:   results,
			Timestamp: time.Now().UTC(),
		})
	}
	return results
}

func (m *Monitor) Statuses() []models.MediaServerStatus {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]models.MediaServerStatus, len(m.statuses))
	copy(out, m.statuses)
	return out
}

// PauseState returns whether transcoding should pause due to active media playback.
func (m *Monitor) PauseState() (paused bool, action string, reason string) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var reasons []string
	action = "hold_queue"
	for _, st := range m.statuses {
		if !st.ShouldPause {
			continue
		}
		paused = true
		if st.Action == "suspend_workers" {
			action = "suspend_workers"
		}
		reasons = append(reasons, fmt.Sprintf("%s (%d active, %d transcoding)", st.ServerName, st.ActiveStreams, st.TranscodeStreams))
	}
	if paused {
		return true, action, "Active playback on " + strings.Join(reasons, ", ")
	}
	return false, "", ""
}

// TestConnection tests a single MediaServerConfig immediately.
func TestConnection(ctx context.Context, cfg models.MediaServerConfig) models.MediaServerStatus {
	client := &http.Client{Timeout: 8 * time.Second}
	return PollServer(ctx, client, cfg)
}

// PollServer queries one Plex, Jellyfin, or Emby server for active sessions.
func PollServer(ctx context.Context, client *http.Client, cfg models.MediaServerConfig) models.MediaServerStatus {
	st := models.MediaServerStatus{
		ServerID:   cfg.ID,
		ServerName: cfg.Name,
		Type:       strings.ToLower(cfg.Type),
		Action:     cfg.Action,
		Sessions:   []models.ActiveSession{},
		CheckedAt:  time.Now().UTC(),
	}
	if st.Action == "" {
		st.Action = "hold_queue"
	}

	var (
		sessions []models.ActiveSession
		err      error
	)
	switch st.Type {
	case "plex":
		sessions, err = pollPlex(ctx, client, cfg)
	case "jellyfin", "emby":
		sessions, err = pollJellyfinEmby(ctx, client, cfg)
	default:
		err = fmt.Errorf("unsupported media server type %q", cfg.Type)
	}

	if err != nil {
		st.Online = false
		st.Error = err.Error()
		return st
	}

	st.Online = true
	st.Sessions = sessions
	for _, sess := range sessions {
		st.ActiveStreams++
		if sess.IsTranscode {
			st.TranscodeStreams++
		}
	}

	if cfg.PauseOnTranscodeOnly {
		st.ShouldPause = st.TranscodeStreams > cfg.MaxAllowedStreams
	} else if cfg.PauseOnAnyStream {
		st.ShouldPause = st.ActiveStreams > cfg.MaxAllowedStreams
	}
	return st
}

// --- Plex ---

type plexSessionsResp struct {
	MediaContainer struct {
		Metadata []struct {
			Title            string `json:"title"`
			GrandparentTitle string `json:"grandparentTitle"`
			User             struct {
				Title string `json:"title"`
			} `json:"User"`
			Player struct {
				Title   string `json:"title"`
				Product string `json:"product"`
				State   string `json:"state"`
			} `json:"Player"`
			TranscodeSession *struct {
				VideoDecision string `json:"videoDecision"`
				AudioDecision string `json:"audioDecision"`
			} `json:"TranscodeSession"`
		} `json:"Metadata"`
	} `json:"MediaContainer"`
}

func pollPlex(ctx context.Context, client *http.Client, cfg models.MediaServerConfig) ([]models.ActiveSession, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/status/sessions", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Plex-Token", cfg.APIKey)
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("plex HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var parsed plexSessionsResp
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("decode plex sessions: %w", err)
	}

	out := make([]models.ActiveSession, 0, len(parsed.MediaContainer.Metadata))
	for _, m := range parsed.MediaContainer.Metadata {
		isTranscode := m.TranscodeSession != nil &&
			(strings.EqualFold(m.TranscodeSession.VideoDecision, "transcode") ||
				strings.EqualFold(m.TranscodeSession.AudioDecision, "transcode"))
		state := strings.ToLower(m.Player.State)
		if state == "paused" && !isTranscode {
			continue
		}
		title := m.Title
		if m.GrandparentTitle != "" {
			title = m.GrandparentTitle + " - " + title
		}
		player := m.Player.Product
		if player == "" {
			player = m.Player.Title
		}
		out = append(out, models.ActiveSession{
			User:        m.User.Title,
			Title:       title,
			Player:      player,
			IsTranscode: isTranscode,
			State:       state,
		})
	}
	return out, nil
}

// --- Jellyfin / Emby ---

type jellyfinSession struct {
	UserName   string `json:"UserName"`
	Client     string `json:"Client"`
	DeviceName string `json:"DeviceName"`
	PlayState  *struct {
		IsPaused   bool   `json:"IsPaused"`
		PlayMethod string `json:"PlayMethod"`
	} `json:"PlayState"`
	NowPlayingItem *struct {
		Name       string `json:"Name"`
		SeriesName string `json:"SeriesName"`
	} `json:"NowPlayingItem"`
	TranscodingInfo *struct {
		IsVideoDirect bool `json:"IsVideoDirect"`
		IsAudioDirect bool `json:"IsAudioDirect"`
	} `json:"TranscodingInfo"`
}

func pollJellyfinEmby(ctx context.Context, client *http.Client, cfg models.MediaServerConfig) ([]models.ActiveSession, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/Sessions", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Emby-Token", cfg.APIKey)
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("%s HTTP %d: %s", cfg.Type, resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var parsed []jellyfinSession
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("decode sessions: %w", err)
	}

	out := make([]models.ActiveSession, 0)
	for _, s := range parsed {
		if s.NowPlayingItem == nil {
			continue
		}
		isTranscode := (s.PlayState != nil && strings.EqualFold(s.PlayState.PlayMethod, "Transcode")) ||
			(s.TranscodingInfo != nil && (!s.TranscodingInfo.IsVideoDirect || !s.TranscodingInfo.IsAudioDirect))
		isPaused := s.PlayState != nil && s.PlayState.IsPaused
		if isPaused && !isTranscode {
			continue
		}
		title := s.NowPlayingItem.Name
		if s.NowPlayingItem.SeriesName != "" {
			title = s.NowPlayingItem.SeriesName + " - " + title
		}
		player := s.Client
		if s.DeviceName != "" {
			player = s.Client + " (" + s.DeviceName + ")"
		}
		state := "playing"
		if isPaused {
			state = "paused"
		}
		out = append(out, models.ActiveSession{
			User:        s.UserName,
			Title:       title,
			Player:      player,
			IsTranscode: isTranscode,
			State:       state,
		})
	}
	return out, nil
}
