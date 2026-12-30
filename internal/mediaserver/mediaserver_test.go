package mediaserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/muxarr/muxarr/internal/models"
)

func TestPollPlexTranscodeAndDirectPlay(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/status/sessions" || r.Header.Get("X-Plex-Token") != "secret" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{
			"MediaContainer": {
				"Metadata": [
					{
						"title": "Dune",
						"User": {"title": "alice"},
						"Player": {"product": "Plex TV", "state": "playing"},
						"TranscodeSession": {"videoDecision": "transcode", "audioDecision": "copy"}
					},
					{
						"title": "Episode 1",
						"grandparentTitle": "Andor",
						"User": {"title": "bob"},
						"Player": {"product": "Apple TV", "state": "playing"}
					}
				]
			}
		}`))
	}))
	defer srv.Close()

	cfg := models.MediaServerConfig{
		ID:                   "ms1",
		Name:                 "Home Plex",
		Type:                 "plex",
		URL:                  srv.URL,
		APIKey:               "secret",
		Enabled:              true,
		PauseOnTranscodeOnly: true,
		Action:               "suspend_workers",
		MaxAllowedStreams:    0,
	}

	st := PollServer(context.Background(), srv.Client(), cfg)
	if !st.Online {
		t.Fatalf("expected online=true, err=%s", st.Error)
	}
	if st.ActiveStreams != 2 || st.TranscodeStreams != 1 {
		t.Fatalf("expected active=2 transcode=1, got active=%d transcode=%d", st.ActiveStreams, st.TranscodeStreams)
	}
	if !st.ShouldPause {
		t.Fatalf("expected ShouldPause=true when transcode stream active")
	}
}

func TestPollJellyfin(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/Sessions" || r.Header.Get("X-Emby-Token") != "jf-key" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`[
			{
				"UserName": "cam",
				"Client": "Jellyfin Web",
				"DeviceName": "Chrome",
				"PlayState": {"IsPaused": false, "PlayMethod": "DirectPlay"},
				"NowPlayingItem": {"Name": "Interstellar"}
			},
			{
				"UserName": "idle-user",
				"Client": "Android"
			}
		]`))
	}))
	defer srv.Close()

	cfg := models.MediaServerConfig{
		ID:                "ms2",
		Name:              "Jellyfin",
		Type:              "jellyfin",
		URL:               srv.URL,
		APIKey:            "jf-key",
		Enabled:           true,
		PauseOnAnyStream:  true,
		MaxAllowedStreams: 0,
	}

	st := PollServer(context.Background(), srv.Client(), cfg)
	if !st.Online || st.ActiveStreams != 1 || st.TranscodeStreams != 0 || !st.ShouldPause {
		t.Fatalf("unexpected jellyfin status: %+v", st)
	}
}
