package db

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/muxarr/muxarr/internal/models"
	_ "modernc.org/sqlite"
)

// Store wraps SQLite persistence for Muxarr.
type Store struct {
	sql *sql.DB
}

// Open initializes the SQLite database in WAL mode, runs migrations, and seeds defaults.
func Open(dataDir, envToken, defaultScratch string) (*Store, error) {
	if err := os.MkdirAll(dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("create data dir: %w", err)
	}
	dbPath := filepath.Join(dataDir, "muxarr.db")
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=foreign_keys(ON)&_pragma=synchronous(NORMAL)", filepath.ToSlash(dbPath))
	conn, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// Single connection eliminates SQLITE_BUSY under concurrent goroutines while staying super fast.
	conn.SetMaxOpenConns(1)
	conn.SetMaxIdleConns(1)

	s := &Store{sql: conn}
	if err := s.migrate(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	if err := s.seedDefaults(envToken, defaultScratch); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	return s.sql.Close()
}

func NewID(prefix string) string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	if prefix == "" {
		return hex.EncodeToString(b[:])
	}
	return prefix + "_" + hex.EncodeToString(b[:])
}

func (s *Store) migrate() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS profiles (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			description TEXT NOT NULL DEFAULT '',
			is_default INTEGER NOT NULL DEFAULT 0,
			rules_json TEXT NOT NULL,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS libraries (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			path TEXT NOT NULL,
			profile_id TEXT NOT NULL,
			enabled INTEGER NOT NULL DEFAULT 1,
			scan_interval_min INTEGER NOT NULL DEFAULT 60,
			extensions_json TEXT NOT NULL,
			exclude_patterns_json TEXT NOT NULL,
			last_scan_at TEXT,
			last_scan_duration_ms INTEGER NOT NULL DEFAULT 0,
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			FOREIGN KEY(profile_id) REFERENCES profiles(id)
		);`,
		`CREATE TABLE IF NOT EXISTS media_files (
			id TEXT PRIMARY KEY,
			library_id TEXT NOT NULL,
			rel_path TEXT NOT NULL,
			abs_path TEXT NOT NULL,
			size_bytes INTEGER NOT NULL DEFAULT 0,
			mod_time_unix INTEGER NOT NULL DEFAULT 0,
			status TEXT NOT NULL DEFAULT 'pending',
			rule_hash TEXT NOT NULL DEFAULT '',
			probe_json TEXT NOT NULL DEFAULT '',
			plan_json TEXT NOT NULL DEFAULT '',
			sample_json TEXT NOT NULL DEFAULT '',
			original_size INTEGER NOT NULL DEFAULT 0,
			new_size INTEGER NOT NULL DEFAULT 0,
			saved_bytes INTEGER NOT NULL DEFAULT 0,
			video_codec TEXT NOT NULL DEFAULT '',
			resolution TEXT NOT NULL DEFAULT '',
			duration_sec REAL NOT NULL DEFAULT 0,
			is_hdr INTEGER NOT NULL DEFAULT 0,
			error_msg TEXT NOT NULL DEFAULT '',
			updated_at TEXT NOT NULL,
			processed_at TEXT,
			UNIQUE(library_id, rel_path),
			FOREIGN KEY(library_id) REFERENCES libraries(id) ON DELETE CASCADE
		);`,
		`CREATE INDEX IF NOT EXISTS idx_media_files_lib_status ON media_files(library_id, status);`,
		`CREATE INDEX IF NOT EXISTS idx_media_files_status ON media_files(status);`,
		`CREATE TABLE IF NOT EXISTS nodes (
			id TEXT PRIMARY KEY,
			name TEXT NOT NULL,
			mode TEXT NOT NULL DEFAULT 'remote',
			os TEXT NOT NULL DEFAULT '',
			arch TEXT NOT NULL DEFAULT '',
			hostname TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL DEFAULT 'online',
			gpu_slots INTEGER NOT NULL DEFAULT 1,
			cpu_slots INTEGER NOT NULL DEFAULT 1,
			active_gpu INTEGER NOT NULL DEFAULT 0,
			active_cpu INTEGER NOT NULL DEFAULT 0,
			paused INTEGER NOT NULL DEFAULT 0,
			transfer_mode TEXT NOT NULL DEFAULT 'auto',
			path_mappings_json TEXT NOT NULL DEFAULT '[]',
			capabilities_json TEXT NOT NULL DEFAULT '{}',
			version TEXT NOT NULL DEFAULT '',
			last_seen_at TEXT NOT NULL,
			created_at TEXT NOT NULL
		);`,
		`CREATE TABLE IF NOT EXISTS jobs (
			id TEXT PRIMARY KEY,
			file_id TEXT NOT NULL,
			library_id TEXT NOT NULL,
			file_name TEXT NOT NULL DEFAULT '',
			rel_path TEXT NOT NULL DEFAULT '',
			node_id TEXT NOT NULL,
			node_name TEXT NOT NULL DEFAULT '',
			status TEXT NOT NULL,
			stage TEXT NOT NULL DEFAULT '',
			progress_pct REAL NOT NULL DEFAULT 0,
			fps REAL NOT NULL DEFAULT 0,
			speed REAL NOT NULL DEFAULT 0,
			bitrate_kbps REAL NOT NULL DEFAULT 0,
			eta_sec INTEGER NOT NULL DEFAULT 0,
			encoder_used TEXT NOT NULL DEFAULT '',
			backend_used TEXT NOT NULL DEFAULT '',
			is_hw_accel INTEGER NOT NULL DEFAULT 0,
			quality_used INTEGER NOT NULL DEFAULT 0,
			original_size INTEGER NOT NULL DEFAULT 0,
			estimated_size INTEGER NOT NULL DEFAULT 0,
			output_size INTEGER NOT NULL DEFAULT 0,
			saved_bytes INTEGER NOT NULL DEFAULT 0,
			command_line TEXT NOT NULL DEFAULT '',
			sample_json TEXT NOT NULL DEFAULT '',
			log_tail TEXT NOT NULL DEFAULT '',
			error_msg TEXT NOT NULL DEFAULT '',
			started_at TEXT,
			finished_at TEXT,
			updated_at TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			FOREIGN KEY(file_id) REFERENCES media_files(id) ON DELETE CASCADE
		);`,
		`CREATE INDEX IF NOT EXISTS idx_jobs_status ON jobs(status);`,
		`CREATE INDEX IF NOT EXISTS idx_jobs_created ON jobs(created_at DESC);`,
		`CREATE TABLE IF NOT EXISTS kv_settings (
			key TEXT PRIMARY KEY,
			value_json TEXT NOT NULL
		);`,
	}

	for _, stmt := range stmts {
		if _, err := s.sql.Exec(stmt); err != nil {
			return fmt.Errorf("migrate sqlite: %w", err)
		}
	}
	if err := s.ensureColumn("jobs", "updated_at", "TEXT NOT NULL DEFAULT ''"); err != nil {
		return fmt.Errorf("migrate sqlite jobs.updated_at: %w", err)
	}
	return nil
}

func (s *Store) ensureColumn(table, column, colDef string) error {
	rows, err := s.sql.Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var (
			cid      int
			name     string
			ctype    string
			notnull  int
			dflt     sql.NullString
			pk       int
		)
		if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err == nil && name == column {
			return nil
		}
	}
	_, err = s.sql.Exec("ALTER TABLE " + table + " ADD COLUMN " + column + " " + colDef)
	return err
}

func (s *Store) seedDefaults(envToken, defaultScratch string) error {
	var count int
	if err := s.sql.QueryRow(`SELECT COUNT(*) FROM profiles`).Scan(&count); err != nil {
		return err
	}
	if count == 0 {
		for _, p := range defaultProfiles() {
			if err := s.UpsertProfile(p); err != nil {
				return err
			}
		}
	}

	settings, err := s.GetSettings()
	if err != nil {
		token := envToken
		if token == "" {
			var b [16]byte
			_, _ = rand.Read(b[:])
			token = hex.EncodeToString(b[:])
		}
		settings = models.AppSettings{
			GlobalPaused:          false,
			WorkerToken:           token,
			DefaultScratchDir:     defaultScratch,
			StreamPollIntervalSec: 15,
			MediaServers:          []models.MediaServerConfig{},
			Schedule: models.ScheduleConfig{
				Enabled:  false,
				Timezone: "Local",
				Windows:  []models.ScheduleWindow{},
			},
		}
		if err := s.SaveSettings(settings); err != nil {
			return err
		}
	} else if envToken != "" && settings.WorkerToken != envToken {
		settings.WorkerToken = envToken
		_ = s.SaveSettings(settings)
	}
	return nil
}

func defaultProfiles() []models.Profile {
	now := time.Now().UTC()
	return []models.Profile{
		{
			ID:          "prof_balanced_hevc",
			Name:        "Balanced 10-bit HEVC",
			Description: "Hardware-accelerated 10-bit HEVC with HDR10 preservation, 3-clip sample testing, English audio/sub filtering, and single-pass MKV remux.",
			IsDefault:   true,
			Video: models.VideoRules{
				Enabled:           true,
				TargetCodec:       "hevc",
				BitDepth:          "10bit",
				HDRPolicy:         "preserve",
				QualityPreset:     "balanced",
				EncoderPreference:    "auto_hw",
				SkipIfTargetCodec:    true,
				MaxTargetBitrateKbps: 15000,
				MinFileSizeMB:        25,
				MinSavingsPercent: 10,
				SampleTest: models.SampleTestRules{
					Enabled:         true,
					ClipCount:       3,
					ClipDurationSec: 10,
					QualityMode:     "fixed",
					TargetSSIM:      0.985,
					TargetVMAF:      93,
				},
			},
			Audio: models.AudioRules{
				Enabled:               true,
				KeepLanguages:         []string{"eng", "und"},
				StripOtherLanguages:   true,
				TranscodeCodecs:       []string{"truehd", "dts", "pcm", "flac"},
				TargetCodec:           "aac",
				BitratePerChannelKbps: 64,
				MaxChannels:           6,
			},
			Subtitle: models.SubtitleRules{
				Enabled:             true,
				KeepLanguages:       []string{"eng", "und"},
				StripOtherLanguages: true,
				KeepForced:          true,
			},
			Container: models.ContainerRules{
				Target:           "mkv",
				FastStart:        true,
				PreserveMetadata: true,
				PreserveChapters: true,
				StripCoverArt:    true,
			},
			Safety: models.SafetyRules{
				DryRun:               false,
				BackupOriginals:      false,
				DurationToleranceSec: 2.5,
				DurationTolerancePct: 1.5,
			},
			CreatedAt: now,
			UpdatedAt: now,
		},
		{
			ID:          "prof_max_av1",
			Name:        "Max Compression AV1",
			Description: "10-bit AV1 (Intel Arc QSV / RTX 40 NVENC / SVT-AV1) with Opus audio cleanup and 15% minimum savings gate.",
			Video: models.VideoRules{
				Enabled:           true,
				TargetCodec:       "av1",
				BitDepth:          "10bit",
				HDRPolicy:         "preserve",
				QualityPreset:     "balanced",
				EncoderPreference:    "auto_hw",
				SkipIfTargetCodec:    true,
				MaxTargetBitrateKbps: 15000,
				MinFileSizeMB:        25,
				MinSavingsPercent: 15,
				SampleTest: models.SampleTestRules{
					Enabled:         true,
					ClipCount:       3,
					ClipDurationSec: 10,
					QualityMode:     "fixed",
					TargetSSIM:      0.985,
					TargetVMAF:      93,
				},
			},
			Audio: models.AudioRules{
				Enabled:               true,
				KeepLanguages:         []string{"eng", "und"},
				StripOtherLanguages:   true,
				TranscodeCodecs:       []string{"truehd", "dts", "pcm", "flac"},
				TargetCodec:           "opus",
				BitratePerChannelKbps: 48,
				MaxChannels:           6,
			},
			Subtitle: models.SubtitleRules{
				Enabled:             true,
				KeepLanguages:       []string{"eng", "und"},
				StripOtherLanguages: true,
				KeepForced:          true,
			},
			Container: models.ContainerRules{
				Target:           "mkv",
				PreserveMetadata: true,
				PreserveChapters: true,
				StripCoverArt:    true,
			},
			Safety: models.SafetyRules{
				DurationToleranceSec: 2.5,
				DurationTolerancePct: 1.5,
			},
			CreatedAt: now,
			UpdatedAt: now,
		},
		{
			ID:          "prof_ssim_hevc",
			Name:        "Quality-Targeted HEVC (SSIM 0.985)",
			Description: "Uses adaptive SSIM search on sample clips to automatically find the highest compression that stays visually transparent.",
			Video: models.VideoRules{
				Enabled:           true,
				TargetCodec:       "hevc",
				BitDepth:          "10bit",
				HDRPolicy:         "preserve",
				QualityPreset:     "balanced",
				EncoderPreference:    "auto_hw",
				SkipIfTargetCodec:    true,
				MaxTargetBitrateKbps: 15000,
				MinFileSizeMB:        25,
				MinSavingsPercent: 10,
				SampleTest: models.SampleTestRules{
					Enabled:         true,
					ClipCount:       3,
					ClipDurationSec: 8,
					QualityMode:     "target_ssim",
					TargetSSIM:      0.985,
					TargetVMAF:      93,
				},
			},
			Audio: models.AudioRules{
				Enabled:               true,
				KeepLanguages:         []string{"eng", "und"},
				StripOtherLanguages:   true,
				TargetCodec:           "copy",
				BitratePerChannelKbps: 64,
			},
			Subtitle: models.SubtitleRules{
				Enabled:             true,
				KeepLanguages:       []string{"eng", "und"},
				StripOtherLanguages: true,
				KeepForced:          true,
			},
			Container: models.ContainerRules{
				Target:           "mkv",
				PreserveMetadata: true,
				PreserveChapters: true,
				StripCoverArt:    true,
			},
			Safety: models.SafetyRules{
				DurationToleranceSec: 2.5,
				DurationTolerancePct: 1.5,
			},
			CreatedAt: now,
			UpdatedAt: now,
		},
		{
			ID:          "prof_remux_clean",
			Name:        "Fast Remux & Stream Cleanup",
			Description: "Zero video re-encoding (-c:v copy). Strips non-English audio/subtitles and cover art, remuxing cleanly to MKV at disk speed.",
			Video: models.VideoRules{
				Enabled:     false,
				TargetCodec: "copy",
			},
			Audio: models.AudioRules{
				Enabled:             true,
				KeepLanguages:       []string{"eng", "und"},
				StripOtherLanguages: true,
				TargetCodec:         "copy",
			},
			Subtitle: models.SubtitleRules{
				Enabled:             true,
				KeepLanguages:       []string{"eng", "und"},
				StripOtherLanguages: true,
				KeepForced:          true,
			},
			Container: models.ContainerRules{
				Target:           "mkv",
				PreserveMetadata: true,
				PreserveChapters: true,
				StripCoverArt:    true,
			},
			Safety: models.SafetyRules{
				DurationToleranceSec: 2.5,
				DurationTolerancePct: 1.5,
			},
			CreatedAt: now,
			UpdatedAt: now,
		},
		{
			ID:          "prof_dry_run_audit",
			Name:        "Dry-Run Savings Audit",
			Description: "Analyzes and sample-tests files with Balanced HEVC to project space savings without modifying any media on disk.",
			Video: models.VideoRules{
				Enabled:           true,
				TargetCodec:       "hevc",
				BitDepth:          "10bit",
				HDRPolicy:         "preserve",
				QualityPreset:     "balanced",
				EncoderPreference:    "auto_hw",
				SkipIfTargetCodec:    true,
				MaxTargetBitrateKbps: 15000,
				MinFileSizeMB:        10,
				MinSavingsPercent: 10,
				SampleTest: models.SampleTestRules{
					Enabled:         true,
					ClipCount:       3,
					ClipDurationSec: 8,
					QualityMode:     "fixed",
					TargetSSIM:      0.985,
					TargetVMAF:      93,
				},
			},
			Audio: models.AudioRules{
				Enabled:             true,
				KeepLanguages:       []string{"eng", "und"},
				StripOtherLanguages: true,
				TargetCodec:         "copy",
			},
			Subtitle: models.SubtitleRules{
				Enabled:             true,
				KeepLanguages:       []string{"eng", "und"},
				StripOtherLanguages: true,
				KeepForced:          true,
			},
			Container: models.ContainerRules{
				Target:           "mkv",
				PreserveMetadata: true,
				PreserveChapters: true,
				StripCoverArt:    true,
			},
			Safety: models.SafetyRules{
				DryRun:               true,
				DurationToleranceSec: 2.5,
				DurationTolerancePct: 1.5,
			},
			CreatedAt: now,
			UpdatedAt: now,
		},
	}
}

// --- Settings ---

func (s *Store) GetSettings() (models.AppSettings, error) {
	var raw string
	err := s.sql.QueryRow(`SELECT value_json FROM kv_settings WHERE key='app_settings'`).Scan(&raw)
	if err != nil {
		return models.AppSettings{}, err
	}
	var out models.AppSettings
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return models.AppSettings{}, err
	}
	if out.MediaServers == nil {
		out.MediaServers = []models.MediaServerConfig{}
	}
	if out.Schedule.Windows == nil {
		out.Schedule.Windows = []models.ScheduleWindow{}
	}
	if out.StreamPollIntervalSec <= 0 {
		out.StreamPollIntervalSec = 15
	}
	return out, nil
}

func (s *Store) SaveSettings(settings models.AppSettings) error {
	b, err := json.Marshal(settings)
	if err != nil {
		return err
	}
	_, err = s.sql.Exec(`INSERT INTO kv_settings(key, value_json) VALUES('app_settings', ?)
		ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json`, string(b))
	return err
}

// --- Profiles ---

type profileRulesBlob struct {
	Video     models.VideoRules     `json:"video"`
	Audio     models.AudioRules     `json:"audio"`
	Subtitle  models.SubtitleRules  `json:"subtitle"`
	Container models.ContainerRules `json:"container"`
	Safety    models.SafetyRules    `json:"safety"`
}

func (s *Store) ListProfiles() ([]models.Profile, error) {
	rows, err := s.sql.Query(`SELECT id, name, description, is_default, rules_json, created_at, updated_at FROM profiles ORDER BY is_default DESC, name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []models.Profile{}
	for rows.Next() {
		p, err := scanProfile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

func (s *Store) GetProfile(id string) (*models.Profile, error) {
	row := s.sql.QueryRow(`SELECT id, name, description, is_default, rules_json, created_at, updated_at FROM profiles WHERE id=?`, id)
	p, err := scanProfile(row)
	if err != nil {
		return nil, err
	}
	return &p, nil
}

func (s *Store) UpsertProfile(p models.Profile) error {
	now := time.Now().UTC()
	if p.ID == "" {
		p.ID = NewID("prof")
	}
	if p.CreatedAt.IsZero() {
		p.CreatedAt = now
	}
	p.UpdatedAt = now
	if p.Safety.DurationToleranceSec <= 0 {
		p.Safety.DurationToleranceSec = 2.5
	}
	if p.Safety.DurationTolerancePct <= 0 {
		p.Safety.DurationTolerancePct = 1.5
	}
	blob, err := json.Marshal(profileRulesBlob{
		Video:     p.Video,
		Audio:     p.Audio,
		Subtitle:  p.Subtitle,
		Container: p.Container,
		Safety:    p.Safety,
	})
	if err != nil {
		return err
	}

	if p.IsDefault {
		_, _ = s.sql.Exec(`UPDATE profiles SET is_default=0 WHERE id<>?`, p.ID)
	}

	_, err = s.sql.Exec(`INSERT INTO profiles(id, name, description, is_default, rules_json, created_at, updated_at)
		VALUES(?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			name=excluded.name,
			description=excluded.description,
			is_default=excluded.is_default,
			rules_json=excluded.rules_json,
			updated_at=excluded.updated_at`,
		p.ID, p.Name, p.Description, boolToInt(p.IsDefault), string(blob),
		p.CreatedAt.Format(time.RFC3339Nano), p.UpdatedAt.Format(time.RFC3339Nano))
	return err
}

func (s *Store) DeleteProfile(id string) error {
	var inUse int
	if err := s.sql.QueryRow(`SELECT COUNT(*) FROM libraries WHERE profile_id=?`, id).Scan(&inUse); err != nil {
		return err
	}
	if inUse > 0 {
		return errors.New("profile is currently assigned to one or more libraries")
	}
	_, err := s.sql.Exec(`DELETE FROM profiles WHERE id=?`, id)
	return err
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanProfile(r rowScanner) (models.Profile, error) {
	var (
		p         models.Profile
		isDef     int
		rulesJSON string
		created   string
		updated   string
	)
	if err := r.Scan(&p.ID, &p.Name, &p.Description, &isDef, &rulesJSON, &created, &updated); err != nil {
		return p, err
	}
	p.IsDefault = isDef != 0
	var blob profileRulesBlob
	_ = json.Unmarshal([]byte(rulesJSON), &blob)
	p.Video = blob.Video
	p.Audio = blob.Audio
	p.Subtitle = blob.Subtitle
	p.Container = blob.Container
	p.Safety = blob.Safety
	p.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	p.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return p, nil
}

// --- Libraries ---

func DefaultVideoExtensions() []string {
	return []string{".mkv", ".mp4", ".m4v", ".avi", ".mov", ".ts", ".m2ts", ".wmv", ".webm", ".mpg", ".mpeg"}
}

func DefaultExcludePatterns() []string {
	return []string{"*.muxarr.*", "*.tmp", "@eaDir", ".Recycle.Bin", "#recycle"}
}

func (s *Store) ListLibraries() ([]models.Library, error) {
	rows, err := s.sql.Query(`
		SELECT
			l.id, l.name, l.path, l.profile_id, COALESCE(p.name, ''), l.enabled,
			l.scan_interval_min, l.extensions_json, l.exclude_patterns_json,
			l.last_scan_at, l.last_scan_duration_ms, l.created_at, l.updated_at,
			COUNT(m.id) AS file_count,
			SUM(CASE WHEN m.status IN ('queued','pending') THEN 1 ELSE 0 END) AS queued_count,
			SUM(CASE WHEN m.status = 'completed' THEN 1 ELSE 0 END) AS completed_count,
			COALESCE(SUM(m.size_bytes), 0) AS total_size,
			COALESCE(SUM(m.saved_bytes), 0) AS saved_bytes
		FROM libraries l
		LEFT JOIN profiles p ON p.id = l.profile_id
		LEFT JOIN media_files m ON m.library_id = l.id
		GROUP BY l.id
		ORDER BY l.name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []models.Library{}
	for rows.Next() {
		lib, err := scanLibrary(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, lib)
	}
	return out, nil
}

func (s *Store) GetLibrary(id string) (*models.Library, error) {
	row := s.sql.QueryRow(`
		SELECT
			l.id, l.name, l.path, l.profile_id, COALESCE(p.name, ''), l.enabled,
			l.scan_interval_min, l.extensions_json, l.exclude_patterns_json,
			l.last_scan_at, l.last_scan_duration_ms, l.created_at, l.updated_at,
			COUNT(m.id),
			SUM(CASE WHEN m.status IN ('queued','pending') THEN 1 ELSE 0 END),
			SUM(CASE WHEN m.status = 'completed' THEN 1 ELSE 0 END),
			COALESCE(SUM(m.size_bytes), 0),
			COALESCE(SUM(m.saved_bytes), 0)
		FROM libraries l
		LEFT JOIN profiles p ON p.id = l.profile_id
		LEFT JOIN media_files m ON m.library_id = l.id
		WHERE l.id = ?
		GROUP BY l.id`, id)
	lib, err := scanLibrary(row)
	if err != nil {
		return nil, err
	}
	return &lib, nil
}

func scanLibrary(r rowScanner) (models.Library, error) {
	var (
		lib        models.Library
		enabled    int
		extJSON    string
		exclJSON   string
		lastScanAt sql.NullString
		created    string
		updated    string
		queued     sql.NullInt64
		completed  sql.NullInt64
	)
	if err := r.Scan(
		&lib.ID, &lib.Name, &lib.Path, &lib.ProfileID, &lib.ProfileName, &enabled,
		&lib.ScanIntervalMin, &extJSON, &exclJSON,
		&lastScanAt, &lib.LastScanDurationMs, &created, &updated,
		&lib.FileCount, &queued, &completed, &lib.TotalSizeBytes, &lib.SavedBytes,
	); err != nil {
		return lib, err
	}
	lib.Enabled = enabled != 0
	lib.QueuedCount = int(queued.Int64)
	lib.CompletedCount = int(completed.Int64)
	_ = json.Unmarshal([]byte(extJSON), &lib.Extensions)
	_ = json.Unmarshal([]byte(exclJSON), &lib.ExcludePatterns)
	if lastScanAt.Valid && lastScanAt.String != "" {
		if t, err := time.Parse(time.RFC3339Nano, lastScanAt.String); err == nil {
			lib.LastScanAt = &t
		}
	}
	lib.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	lib.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return lib, nil
}

func (s *Store) UpsertLibrary(lib models.Library) (models.Library, error) {
	now := time.Now().UTC()
	if lib.ID == "" {
		lib.ID = NewID("lib")
	}
	if lib.CreatedAt.IsZero() {
		lib.CreatedAt = now
	}
	lib.UpdatedAt = now
	if len(lib.Extensions) == 0 {
		lib.Extensions = DefaultVideoExtensions()
	}
	if len(lib.ExcludePatterns) == 0 {
		lib.ExcludePatterns = DefaultExcludePatterns()
	}
	if lib.ScanIntervalMin <= 0 {
		lib.ScanIntervalMin = 60
	}
	extB, _ := json.Marshal(lib.Extensions)
	exclB, _ := json.Marshal(lib.ExcludePatterns)

	_, err := s.sql.Exec(`INSERT INTO libraries(id, name, path, profile_id, enabled, scan_interval_min, extensions_json, exclude_patterns_json, created_at, updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
			name=excluded.name,
			path=excluded.path,
			profile_id=excluded.profile_id,
			enabled=excluded.enabled,
			scan_interval_min=excluded.scan_interval_min,
			extensions_json=excluded.extensions_json,
			exclude_patterns_json=excluded.exclude_patterns_json,
			updated_at=excluded.updated_at`,
		lib.ID, lib.Name, lib.Path, lib.ProfileID, boolToInt(lib.Enabled),
		lib.ScanIntervalMin, string(extB), string(exclB),
		lib.CreatedAt.Format(time.RFC3339Nano), lib.UpdatedAt.Format(time.RFC3339Nano))
	return lib, err
}

func (s *Store) UpdateLibraryScanStats(id string, scannedAt time.Time, durationMs int64) error {
	_, err := s.sql.Exec(`UPDATE libraries SET last_scan_at=?, last_scan_duration_ms=?, updated_at=? WHERE id=?`,
		scannedAt.UTC().Format(time.RFC3339Nano), durationMs, time.Now().UTC().Format(time.RFC3339Nano), id)
	return err
}

func (s *Store) DeleteLibrary(id string) error {
	_, err := s.sql.Exec(`DELETE FROM libraries WHERE id=?`, id)
	return err
}

// --- MediaFiles ---

// FileSnapshot is a lightweight row used for fast incremental scanning.
type FileSnapshot struct {
	ID          string
	RelPath     string
	SizeBytes   int64
	ModTimeUnix int64
	RuleHash    string
	Status      string
	ProbeJSON   string
}

func (s *Store) ListLibrarySnapshots(libraryID string) (map[string]FileSnapshot, error) {
	rows, err := s.sql.Query(`SELECT id, rel_path, size_bytes, mod_time_unix, rule_hash, status, probe_json FROM media_files WHERE library_id=?`, libraryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := make(map[string]FileSnapshot)
	for rows.Next() {
		var fs FileSnapshot
		if err := rows.Scan(&fs.ID, &fs.RelPath, &fs.SizeBytes, &fs.ModTimeUnix, &fs.RuleHash, &fs.Status, &fs.ProbeJSON); err != nil {
			return nil, err
		}
		m[fs.RelPath] = fs
	}
	return m, nil
}

func (s *Store) UpsertMediaFile(f models.MediaFile) error {
	if f.ID == "" {
		f.ID = NewID("file")
	}
	now := time.Now().UTC()
	f.UpdatedAt = now
	probeJSON := marshalOptional(f.Probe)
	planJSON := marshalOptional(f.Plan)
	sampleJSON := marshalOptional(f.Sample)
	var processedStr any
	if f.ProcessedAt != nil {
		processedStr = f.ProcessedAt.UTC().Format(time.RFC3339Nano)
	}

	_, err := s.sql.Exec(`INSERT INTO media_files(
		id, library_id, rel_path, abs_path, size_bytes, mod_time_unix, status, rule_hash,
		probe_json, plan_json, sample_json, original_size, new_size, saved_bytes,
		video_codec, resolution, duration_sec, is_hdr, error_msg, updated_at, processed_at
	) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
	ON CONFLICT(library_id, rel_path) DO UPDATE SET
		abs_path=excluded.abs_path,
		size_bytes=excluded.size_bytes,
		mod_time_unix=excluded.mod_time_unix,
		status=excluded.status,
		rule_hash=excluded.rule_hash,
		probe_json=excluded.probe_json,
		plan_json=excluded.plan_json,
		sample_json=excluded.sample_json,
		original_size=excluded.original_size,
		new_size=excluded.new_size,
		saved_bytes=excluded.saved_bytes,
		video_codec=excluded.video_codec,
		resolution=excluded.resolution,
		duration_sec=excluded.duration_sec,
		is_hdr=excluded.is_hdr,
		error_msg=excluded.error_msg,
		updated_at=excluded.updated_at,
		processed_at=COALESCE(excluded.processed_at, media_files.processed_at)`,
		f.ID, f.LibraryID, f.RelPath, f.AbsPath, f.SizeBytes, f.ModTimeUnix, f.Status, f.RuleHash,
		probeJSON, planJSON, sampleJSON, f.OriginalSize, f.NewSize, f.SavedBytes,
		f.VideoCodec, f.Resolution, f.DurationSec, boolToInt(f.IsHDR), f.ErrorMsg,
		f.UpdatedAt.Format(time.RFC3339Nano), processedStr)
	return err
}

func (s *Store) DeleteMediaFilesByIDs(ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.sql.Begin()
	if err != nil {
		return err
	}
	stmt, err := tx.Prepare(`DELETE FROM media_files WHERE id=?`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	defer stmt.Close()
	for _, id := range ids {
		if _, err := stmt.Exec(id); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

type FileFilter struct {
	LibraryID string
	Status    string
	Search    string
	Limit     int
	Offset    int
}

func (s *Store) ListMediaFiles(filter FileFilter) ([]models.MediaFile, int, error) {
	where := []string{"1=1"}
	args := []any{}
	if filter.LibraryID != "" {
		where = append(where, "m.library_id = ?")
		args = append(args, filter.LibraryID)
	}
	if filter.Status != "" && filter.Status != "all" {
		where = append(where, "m.status = ?")
		args = append(args, filter.Status)
	}
	if filter.Search != "" {
		where = append(where, "LOWER(m.rel_path) LIKE ?")
		args = append(args, "%"+strings.ToLower(filter.Search)+"%")
	}
	whereClause := strings.Join(where, " AND ")

	var total int
	if err := s.sql.QueryRow(`SELECT COUNT(*) FROM media_files m WHERE `+whereClause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	limit := filter.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	qArgs := append(append([]any{}, args...), limit, filter.Offset)
	rows, err := s.sql.Query(`
		SELECT m.id, m.library_id, COALESCE(l.name,''), m.rel_path, m.abs_path, m.size_bytes,
			m.mod_time_unix, m.status, m.rule_hash, m.probe_json, m.plan_json, m.sample_json,
			m.original_size, m.new_size, m.saved_bytes, m.video_codec, m.resolution,
			m.duration_sec, m.is_hdr, m.error_msg, m.updated_at, m.processed_at
		FROM media_files m
		LEFT JOIN libraries l ON l.id = m.library_id
		WHERE `+whereClause+`
		ORDER BY m.updated_at DESC
		LIMIT ? OFFSET ?`, qArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	out := []models.MediaFile{}
	for rows.Next() {
		f, err := scanMediaFile(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, f)
	}
	return out, total, nil
}

func (s *Store) GetMediaFile(id string) (*models.MediaFile, error) {
	row := s.sql.QueryRow(`
		SELECT m.id, m.library_id, COALESCE(l.name,''), m.rel_path, m.abs_path, m.size_bytes,
			m.mod_time_unix, m.status, m.rule_hash, m.probe_json, m.plan_json, m.sample_json,
			m.original_size, m.new_size, m.saved_bytes, m.video_codec, m.resolution,
			m.duration_sec, m.is_hdr, m.error_msg, m.updated_at, m.processed_at
		FROM media_files m
		LEFT JOIN libraries l ON l.id = m.library_id
		WHERE m.id = ?`, id)
	f, err := scanMediaFile(row)
	if err != nil {
		return nil, err
	}
	return &f, nil
}

func (s *Store) NextQueuedFile() (*models.MediaFile, error) {
	row := s.sql.QueryRow(`
		SELECT m.id, m.library_id, COALESCE(l.name,''), m.rel_path, m.abs_path, m.size_bytes,
			m.mod_time_unix, m.status, m.rule_hash, m.probe_json, m.plan_json, m.sample_json,
			m.original_size, m.new_size, m.saved_bytes, m.video_codec, m.resolution,
			m.duration_sec, m.is_hdr, m.error_msg, m.updated_at, m.processed_at
		FROM media_files m
		JOIN libraries l ON l.id = m.library_id AND l.enabled = 1
		WHERE m.status = 'queued'
		ORDER BY m.size_bytes DESC, m.updated_at ASC
		LIMIT 1`)
	f, err := scanMediaFile(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &f, nil
}

func (s *Store) SetMediaFileStatus(id, status, errMsg string) error {
	_, err := s.sql.Exec(`UPDATE media_files SET status=?, error_msg=?, updated_at=? WHERE id=?`,
		status, errMsg, time.Now().UTC().Format(time.RFC3339Nano), id)
	return err
}

func (s *Store) UpdateMediaFileAfterJob(id string, req models.JobCompleteRequest) error {
	now := time.Now().UTC()
	file, err := s.GetMediaFile(id)
	if err != nil {
		return err
	}
	file.Status = req.FileStatus
	file.ErrorMsg = req.ErrorMsg
	file.Sample = req.Sample
	file.ProcessedAt = &now
	if req.OriginalSize > 0 {
		file.OriginalSize = req.OriginalSize
	}
	if req.OutputSize > 0 {
		file.NewSize = req.OutputSize
		if req.FileStatus == models.FileStatusCompleted {
			file.SizeBytes = req.OutputSize
		}
	}
	if req.SavedBytes != 0 {
		file.SavedBytes = req.SavedBytes
	}
	if req.NewRelPath != "" {
		file.RelPath = req.NewRelPath
	}
	if req.NewAbsPath != "" {
		file.AbsPath = req.NewAbsPath
	}
	if req.NewModTimeUnix > 0 {
		file.ModTimeUnix = req.NewModTimeUnix
	}
	if req.NewProbe != nil {
		file.Probe = req.NewProbe
		if req.NewProbe.PrimaryVideo != nil {
			file.VideoCodec = req.NewProbe.PrimaryVideo.CodecName
			file.Resolution = req.NewProbe.ResolutionTag
			file.IsHDR = req.NewProbe.IsHDR
		}
		file.DurationSec = req.NewProbe.DurationSec
	}

	probeJSON := marshalOptional(file.Probe)
	sampleJSON := marshalOptional(file.Sample)
	_, err = s.sql.Exec(`UPDATE media_files SET
		rel_path=?, abs_path=?, size_bytes=?, mod_time_unix=?, status=?,
		probe_json=?, sample_json=?, original_size=?, new_size=?, saved_bytes=?,
		video_codec=?, resolution=?, duration_sec=?, is_hdr=?, error_msg=?,
		updated_at=?, processed_at=?
		WHERE id=?`,
		file.RelPath, file.AbsPath, file.SizeBytes, file.ModTimeUnix, file.Status,
		probeJSON, sampleJSON, file.OriginalSize, file.NewSize, file.SavedBytes,
		file.VideoCodec, file.Resolution, file.DurationSec, boolToInt(file.IsHDR), file.ErrorMsg,
		now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano), file.ID)
	return err
}

func scanMediaFile(r rowScanner) (models.MediaFile, error) {
	var (
		f          models.MediaFile
		probeJSON  string
		planJSON   string
		sampleJSON string
		isHDR      int
		updated    string
		processed  sql.NullString
	)
	if err := r.Scan(
		&f.ID, &f.LibraryID, &f.LibraryName, &f.RelPath, &f.AbsPath, &f.SizeBytes,
		&f.ModTimeUnix, &f.Status, &f.RuleHash, &probeJSON, &planJSON, &sampleJSON,
		&f.OriginalSize, &f.NewSize, &f.SavedBytes, &f.VideoCodec, &f.Resolution,
		&f.DurationSec, &isHDR, &f.ErrorMsg, &updated, &processed,
	); err != nil {
		return f, err
	}
	f.IsHDR = isHDR != 0
	if probeJSON != "" {
		var pr models.ProbeResult
		if json.Unmarshal([]byte(probeJSON), &pr) == nil {
			f.Probe = &pr
		}
	}
	if planJSON != "" {
		var pl models.ExecutionPlan
		if json.Unmarshal([]byte(planJSON), &pl) == nil {
			f.Plan = &pl
		}
	}
	if sampleJSON != "" {
		var sr models.SampleResult
		if json.Unmarshal([]byte(sampleJSON), &sr) == nil {
			f.Sample = &sr
		}
	}
	f.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	if processed.Valid && processed.String != "" {
		if t, err := time.Parse(time.RFC3339Nano, processed.String); err == nil {
			f.ProcessedAt = &t
		}
	}
	return f, nil
}

// --- Nodes ---

func (s *Store) UpsertNode(n models.Node) error {
	now := time.Now().UTC()
	if n.CreatedAt.IsZero() {
		n.CreatedAt = now
	}
	if n.LastSeenAt.IsZero() {
		n.LastSeenAt = now
	}
	pmJSON, _ := json.Marshal(n.PathMappings)
	capJSON, _ := json.Marshal(n.Capabilities)

	_, err := s.sql.Exec(`INSERT INTO nodes(
		id, name, mode, os, arch, hostname, status, gpu_slots, cpu_slots,
		active_gpu, active_cpu, paused, transfer_mode, path_mappings_json,
		capabilities_json, version, last_seen_at, created_at
	) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
	ON CONFLICT(id) DO UPDATE SET
		name=excluded.name,
		mode=excluded.mode,
		os=excluded.os,
		arch=excluded.arch,
		hostname=excluded.hostname,
		status=excluded.status,
		transfer_mode=excluded.transfer_mode,
		path_mappings_json=excluded.path_mappings_json,
		capabilities_json=excluded.capabilities_json,
		version=excluded.version,
		last_seen_at=excluded.last_seen_at`,
		n.ID, n.Name, n.Mode, n.OS, n.Arch, n.Hostname, n.Status,
		n.GPUSlots, n.CPUSlots, n.ActiveGPU, n.ActiveCPU, boolToInt(n.Paused),
		n.TransferMode, string(pmJSON), string(capJSON), n.Version,
		n.LastSeenAt.Format(time.RFC3339Nano), n.CreatedAt.Format(time.RFC3339Nano))
	return err
}

func (s *Store) UpdateNodeHeartbeat(nodeID string, activeGPU, activeCPU int) error {
	_, err := s.sql.Exec(`UPDATE nodes SET active_gpu=?, active_cpu=?, status=CASE WHEN paused=1 THEN 'paused' ELSE 'online' END, last_seen_at=? WHERE id=?`,
		activeGPU, activeCPU, time.Now().UTC().Format(time.RFC3339Nano), nodeID)
	return err
}

func (s *Store) UpdateNodeSettings(nodeID string, name string, gpuSlots, cpuSlots int, paused bool, transferMode string, pathMappings []models.PathMapping) error {
	pmJSON, _ := json.Marshal(pathMappings)
	status := models.NodeStatusOnline
	if paused {
		status = models.NodeStatusPaused
	}
	_, err := s.sql.Exec(`UPDATE nodes SET name=?, gpu_slots=?, cpu_slots=?, paused=?, status=CASE WHEN status='offline' THEN 'offline' ELSE ? END, transfer_mode=?, path_mappings_json=? WHERE id=?`,
		name, gpuSlots, cpuSlots, boolToInt(paused), status, transferMode, string(pmJSON), nodeID)
	return err
}

func (s *Store) MarkStaleNodesOffline(timeout time.Duration) ([]string, error) {
	cutoff := time.Now().UTC().Add(-timeout).Format(time.RFC3339Nano)
	rows, err := s.sql.Query(`SELECT id FROM nodes WHERE status <> 'offline' AND last_seen_at < ?`, cutoff)
	if err != nil {
		return nil, err
	}
	var stale []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			stale = append(stale, id)
		}
	}
	rows.Close()
	if len(stale) > 0 {
		_, err = s.sql.Exec(`UPDATE nodes SET status='offline', active_gpu=0, active_cpu=0 WHERE status <> 'offline' AND last_seen_at < ?`, cutoff)
	}
	return stale, err
}

func (s *Store) ListNodes() ([]models.Node, error) {
	rows, err := s.sql.Query(`SELECT id, name, mode, os, arch, hostname, status, gpu_slots, cpu_slots,
		active_gpu, active_cpu, paused, transfer_mode, path_mappings_json, capabilities_json,
		version, last_seen_at, created_at FROM nodes ORDER BY mode ASC, name ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Node{}
	for rows.Next() {
		n, err := scanNode(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, nil
}

func (s *Store) GetNode(id string) (*models.Node, error) {
	row := s.sql.QueryRow(`SELECT id, name, mode, os, arch, hostname, status, gpu_slots, cpu_slots,
		active_gpu, active_cpu, paused, transfer_mode, path_mappings_json, capabilities_json,
		version, last_seen_at, created_at FROM nodes WHERE id=?`, id)
	n, err := scanNode(row)
	if err != nil {
		return nil, err
	}
	return &n, nil
}

func (s *Store) DeleteNode(id string) error {
	_, err := s.sql.Exec(`DELETE FROM nodes WHERE id=?`, id)
	return err
}

func scanNode(r rowScanner) (models.Node, error) {
	var (
		n        models.Node
		paused   int
		pmJSON   string
		capJSON  string
		lastSeen string
		created  string
	)
	if err := r.Scan(
		&n.ID, &n.Name, &n.Mode, &n.OS, &n.Arch, &n.Hostname, &n.Status,
		&n.GPUSlots, &n.CPUSlots, &n.ActiveGPU, &n.ActiveCPU, &paused,
		&n.TransferMode, &pmJSON, &capJSON, &n.Version, &lastSeen, &created,
	); err != nil {
		return n, err
	}
	n.Paused = paused != 0
	_ = json.Unmarshal([]byte(pmJSON), &n.PathMappings)
	if n.PathMappings == nil {
		n.PathMappings = []models.PathMapping{}
	}
	_ = json.Unmarshal([]byte(capJSON), &n.Capabilities)
	if n.Capabilities.Encoders == nil {
		n.Capabilities.Encoders = []models.EncoderCapability{}
	}
	n.LastSeenAt, _ = time.Parse(time.RFC3339Nano, lastSeen)
	n.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	return n, nil
}

// --- Jobs ---

func (s *Store) CreateJob(j models.Job) error {
	now := time.Now().UTC()
	if j.ID == "" {
		j.ID = NewID("job")
	}
	if j.CreatedAt.IsZero() {
		j.CreatedAt = now
	}
	var started any
	if j.StartedAt != nil {
		started = j.StartedAt.UTC().Format(time.RFC3339Nano)
	}
	nowStr := now.Format(time.RFC3339Nano)
	_, err := s.sql.Exec(`INSERT INTO jobs(
		id, file_id, library_id, file_name, rel_path, node_id, node_name,
		status, stage, encoder_used, backend_used, is_hw_accel, quality_used,
		original_size, command_line, started_at, updated_at, created_at
	) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		j.ID, j.FileID, j.LibraryID, j.FileName, j.RelPath, j.NodeID, j.NodeName,
		j.Status, j.Stage, j.EncoderUsed, j.BackendUsed, boolToInt(j.IsHWAccel), j.QualityUsed,
		j.OriginalSize, j.CommandLine, started, nowStr, j.CreatedAt.Format(time.RFC3339Nano))
	return err
}

func (s *Store) UpdateJobProgress(jobID string, u models.JobProgressUpdate) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	sampleJSON := marshalOptional(u.Sample)
	_, err := s.sql.Exec(`UPDATE jobs SET
		status=CASE WHEN status='canceled' THEN 'canceled' ELSE ? END,
		stage=?, progress_pct=?, fps=?, speed=?, bitrate_kbps=?, eta_sec=?,
		encoder_used=CASE WHEN ?<>'' THEN ? ELSE encoder_used END,
		backend_used=CASE WHEN ?<>'' THEN ? ELSE backend_used END,
		is_hw_accel=?,
		quality_used=CASE WHEN ?>0 THEN ? ELSE quality_used END,
		estimated_size=CASE WHEN ?>0 THEN ? ELSE estimated_size END,
		command_line=CASE WHEN ?<>'' THEN ? ELSE command_line END,
		sample_json=CASE WHEN ?<>'' THEN ? ELSE sample_json END,
		log_tail=CASE WHEN ?<>'' THEN ? ELSE log_tail END,
		updated_at=?
		WHERE id=?`,
		u.Status, u.Stage, u.ProgressPct, u.FPS, u.Speed, u.BitrateKbps, u.ETASec,
		u.EncoderUsed, u.EncoderUsed, u.BackendUsed, u.BackendUsed, boolToInt(u.IsHWAccel),
		u.QualityUsed, u.QualityUsed, u.EstimatedSize, u.EstimatedSize,
		u.CommandLine, u.CommandLine, sampleJSON, sampleJSON, u.LogTail, u.LogTail, now, jobID)
	return err
}

func (s *Store) CompleteJob(jobID string, req models.JobCompleteRequest) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	sampleJSON := marshalOptional(req.Sample)
	pct := 100.0
	if req.Status == models.JobStatusFailed || req.Status == models.JobStatusCanceled {
		pct = 0
	}
	_, err := s.sql.Exec(`UPDATE jobs SET
		status=?, stage='done', progress_pct=CASE WHEN ?>0 THEN ? ELSE progress_pct END,
		output_size=?, saved_bytes=?,
		encoder_used=CASE WHEN ?<>'' THEN ? ELSE encoder_used END,
		backend_used=CASE WHEN ?<>'' THEN ? ELSE backend_used END,
		quality_used=CASE WHEN ?>0 THEN ? ELSE quality_used END,
		command_line=CASE WHEN ?<>'' THEN ? ELSE command_line END,
		sample_json=CASE WHEN ?<>'' THEN ? ELSE sample_json END,
		log_tail=CASE WHEN ?<>'' THEN ? ELSE log_tail END,
		error_msg=?, finished_at=?, updated_at=?
		WHERE id=?`,
		req.Status, pct, pct, req.OutputSize, req.SavedBytes,
		req.EncoderUsed, req.EncoderUsed, req.BackendUsed, req.BackendUsed,
		req.QualityUsed, req.QualityUsed, req.CommandLine, req.CommandLine,
		sampleJSON, sampleJSON, req.LogTail, req.LogTail, req.ErrorMsg, now, now, jobID)
	return err
}

func (s *Store) CancelJob(jobID string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := s.sql.Exec(`UPDATE jobs SET status='canceled', finished_at=?, updated_at=? WHERE id=? AND status IN ('queued','sampling','transcoding','verifying','uploading')`, now, now, jobID)
	return err
}

func (s *Store) ListCanceledJobsForNode(nodeID string) ([]string, error) {
	cutoff := time.Now().UTC().Add(-30 * time.Minute).Format(time.RFC3339Nano)
	rows, err := s.sql.Query(`SELECT id FROM jobs WHERE node_id=? AND status='canceled' AND finished_at >= ?`, nodeID, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// ReapStalledJobs marks active jobs with no progress updates for longer than maxIdle
// as failed and requeues their media files so a silent worker/GPU hang cannot stick forever.
func (s *Store) ReapStalledJobs(maxIdle time.Duration) (int, error) {
	if maxIdle <= 0 {
		return 0, nil
	}
	now := time.Now().UTC()
	cutoff := now.Add(-maxIdle).Format(time.RFC3339Nano)
	nowStr := now.Format(time.RFC3339Nano)

	rows, err := s.sql.Query(`SELECT id, file_id FROM jobs
		WHERE status IN ('queued','sampling','transcoding','verifying','uploading')
		AND COALESCE(NULLIF(updated_at, ''), started_at, created_at) < ?`, cutoff)
	if err != nil {
		return 0, err
	}
	var pairs [][2]string
	for rows.Next() {
		var jid, fid string
		if rows.Scan(&jid, &fid) == nil {
			pairs = append(pairs, [2]string{jid, fid})
		}
	}
	rows.Close()

	for _, p := range pairs {
		_, _ = s.sql.Exec(`UPDATE jobs SET status='failed', error_msg='job stalled (no progress updates received)', finished_at=?, updated_at=? WHERE id=?`, nowStr, nowStr, p[0])
		_, _ = s.sql.Exec(`UPDATE media_files SET status='queued', updated_at=? WHERE id=? AND status='processing'`, nowStr, p[1])
	}
	return len(pairs), nil
}

func (s *Store) RequeueJobsForOfflineNodes(nodeIDs []string) error {
	if len(nodeIDs) == 0 {
		return nil
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, nid := range nodeIDs {
		rows, err := s.sql.Query(`SELECT id, file_id FROM jobs WHERE node_id=? AND status IN ('queued','sampling','transcoding','verifying','uploading')`, nid)
		if err != nil {
			continue
		}
		var pairs [][2]string
		for rows.Next() {
			var jid, fid string
			if rows.Scan(&jid, &fid) == nil {
				pairs = append(pairs, [2]string{jid, fid})
			}
		}
		rows.Close()
		for _, p := range pairs {
			_, _ = s.sql.Exec(`UPDATE jobs SET status='failed', error_msg='worker went offline', finished_at=? WHERE id=?`, now, p[0])
			_, _ = s.sql.Exec(`UPDATE media_files SET status='queued', updated_at=? WHERE id=? AND status='processing'`, now, p[1])
		}
	}
	return nil
}

// RecoverInterruptedJobs resets any processing files/jobs left behind after a server restart.
func (s *Store) RecoverInterruptedJobs() error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, _ = s.sql.Exec(`UPDATE jobs SET status='failed', error_msg='interrupted by server restart', finished_at=? WHERE status IN ('queued','sampling','transcoding','verifying','uploading')`, now)
	_, err := s.sql.Exec(`UPDATE media_files SET status='queued', updated_at=? WHERE status='processing'`, now)
	return err
}

func (s *Store) GetJob(id string) (*models.Job, error) {
	row := s.sql.QueryRow(`SELECT id, file_id, library_id, file_name, rel_path, node_id, node_name,
		status, stage, progress_pct, fps, speed, bitrate_kbps, eta_sec,
		encoder_used, backend_used, is_hw_accel, quality_used, original_size, estimated_size,
		output_size, saved_bytes, command_line, sample_json, log_tail, error_msg,
		started_at, finished_at, created_at FROM jobs WHERE id=?`, id)
	j, err := scanJob(row)
	if err != nil {
		return nil, err
	}
	return &j, nil
}

func (s *Store) ListJobs(activeOnly bool, limit int) ([]models.Job, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	where := ""
	if activeOnly {
		where = `WHERE status IN ('queued','sampling','transcoding','verifying','uploading')`
	}
	rows, err := s.sql.Query(`SELECT id, file_id, library_id, file_name, rel_path, node_id, node_name,
		status, stage, progress_pct, fps, speed, bitrate_kbps, eta_sec,
		encoder_used, backend_used, is_hw_accel, quality_used, original_size, estimated_size,
		output_size, saved_bytes, command_line, sample_json, log_tail, error_msg,
		started_at, finished_at, created_at
		FROM jobs `+where+` ORDER BY created_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []models.Job{}
	for rows.Next() {
		j, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, j)
	}
	return out, nil
}

func scanJob(r rowScanner) (models.Job, error) {
	var (
		j          models.Job
		isHW       int
		sampleJSON string
		started    sql.NullString
		finished   sql.NullString
		created    string
	)
	if err := r.Scan(
		&j.ID, &j.FileID, &j.LibraryID, &j.FileName, &j.RelPath, &j.NodeID, &j.NodeName,
		&j.Status, &j.Stage, &j.ProgressPct, &j.FPS, &j.Speed, &j.BitrateKbps, &j.ETASec,
		&j.EncoderUsed, &j.BackendUsed, &isHW, &j.QualityUsed, &j.OriginalSize, &j.EstimatedSize,
		&j.OutputSize, &j.SavedBytes, &j.CommandLine, &sampleJSON, &j.LogTail, &j.ErrorMsg,
		&started, &finished, &created,
	); err != nil {
		return j, err
	}
	j.IsHWAccel = isHW != 0
	if sampleJSON != "" {
		var sr models.SampleResult
		if json.Unmarshal([]byte(sampleJSON), &sr) == nil {
			j.Sample = &sr
		}
	}
	if started.Valid && started.String != "" {
		if t, err := time.Parse(time.RFC3339Nano, started.String); err == nil {
			j.StartedAt = &t
		}
	}
	if finished.Valid && finished.String != "" {
		if t, err := time.Parse(time.RFC3339Nano, finished.String); err == nil {
			j.FinishedAt = &t
		}
	}
	j.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	return j, nil
}

// --- Dashboard Aggregation ---

func (s *Store) GetDashboardCounts() (models.DashboardStats, error) {
	var stats models.DashboardStats
	row := s.sql.QueryRow(`
		SELECT
			COUNT(*),
			COALESCE(SUM(CASE WHEN status='pending' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status='queued' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status='processing' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status='completed' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status IN ('skipped_optimal','skipped_low_savings') THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status='dry_run_passed' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status='failed' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status='completed' THEN original_size ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status='completed' THEN saved_bytes ELSE 0 END), 0),
			COALESCE(SUM(size_bytes), 0)
		FROM media_files`)
	if err := row.Scan(
		&stats.TotalFiles,
		&stats.PendingFiles,
		&stats.QueuedFiles,
		&stats.ProcessingFiles,
		&stats.CompletedFiles,
		&stats.SkippedFiles,
		&stats.DryRunFiles,
		&stats.FailedFiles,
		&stats.TotalOriginalBytes,
		&stats.TotalSavedBytes,
		&stats.TotalLibraryBytes,
	); err != nil {
		return stats, err
	}
	if stats.TotalOriginalBytes > 0 {
		stats.SavingsPercent = (float64(stats.TotalSavedBytes) / float64(stats.TotalOriginalBytes)) * 100.0
	}
	return stats, nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func marshalOptional(v any) string {
	if v == nil {
		return ""
	}
	switch t := v.(type) {
	case *models.ProbeResult:
		if t == nil {
			return ""
		}
	case *models.ExecutionPlan:
		if t == nil {
			return ""
		}
	case *models.SampleResult:
		if t == nil {
			return ""
		}
	}
	b, err := json.Marshal(v)
	if err != nil || string(b) == "null" {
		return ""
	}
	return string(b)
}
