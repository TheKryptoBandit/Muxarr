package models

import "time"

// Operating modes for the muxarr binary.
const (
	ModeAllInOne = "all-in-one"
	ModeServer   = "server"
	ModeWorker   = "worker"
)

// MediaFile processing states.
const (
	FileStatusPending           = "pending"
	FileStatusQueued            = "queued"
	FileStatusProcessing        = "processing"
	FileStatusCompleted         = "completed"
	FileStatusSkippedOptimal    = "skipped_optimal"
	FileStatusSkippedLowSavings = "skipped_low_savings"
	FileStatusDryRunPassed      = "dry_run_passed"
	FileStatusFailed            = "failed"
)

// Job lifecycle states.
const (
	JobStatusQueued      = "queued"
	JobStatusSampling    = "sampling"
	JobStatusTranscoding = "transcoding"
	JobStatusVerifying   = "verifying"
	JobStatusUploading   = "uploading"
	JobStatusCompleted   = "completed"
	JobStatusSkipped     = "skipped"
	JobStatusFailed      = "failed"
	JobStatusCanceled    = "canceled"
)

// Node statuses.
const (
	NodeStatusOnline   = "online"
	NodeStatusOffline  = "offline"
	NodeStatusPaused   = "paused"
	NodeStatusDraining = "draining"
)

// PathMapping translates a server media prefix to a worker-local path.
type PathMapping struct {
	ServerPrefix string `json:"server_prefix" yaml:"server_prefix"`
	LocalPrefix  string `json:"local_prefix" yaml:"local_prefix"`
}

// SampleTestRules configures pre-encode multi-clip size/quality prediction.
type SampleTestRules struct {
	Enabled         bool    `json:"enabled"`
	ClipCount       int     `json:"clip_count"`
	ClipDurationSec int     `json:"clip_duration_sec"`
	QualityMode     string  `json:"quality_mode"` // "fixed", "target_ssim", "target_vmaf"
	TargetSSIM      float64 `json:"target_ssim"`
	TargetVMAF      float64 `json:"target_vmaf"`
}

// VideoRules defines video transcode decisions.
type VideoRules struct {
	Enabled              bool            `json:"enabled"`
	TargetCodec          string          `json:"target_codec"`       // "hevc", "av1", "copy"
	BitDepth             string          `json:"bit_depth"`          // "10bit", "preserve", "8bit"
	HDRPolicy            string          `json:"hdr_policy"`         // "preserve", "skip_hdr", "sdr_only"
	QualityPreset        string          `json:"quality_preset"`     // "high_quality", "balanced", "compact", "custom"
	CustomQuality        int             `json:"custom_quality"`     // CRF/CQ value when quality_preset == "custom"
	EncoderPreference    string          `json:"encoder_preference"` // "auto_hw", "qsv", "vaapi", "nvenc", "amf", "cpu"
	SkipIfTargetCodec    bool            `json:"skip_if_target_codec"`
	MaxTargetBitrateKbps int             `json:"max_target_bitrate_kbps"` // 0 = disabled
	MinFileSizeMB        int             `json:"min_file_size_mb"`
	MinSavingsPercent    float64         `json:"min_savings_percent"`
	SampleTest           SampleTestRules `json:"sample_test"`
}

// AudioRules defines audio track filtering and transcoding decisions.
type AudioRules struct {
	Enabled               bool     `json:"enabled"`
	KeepLanguages         []string `json:"keep_languages"` // ISO-639-2 e.g. ["eng","und"]
	StripOtherLanguages   bool     `json:"strip_other_languages"`
	TranscodeCodecs       []string `json:"transcode_codecs"` // e.g. ["truehd","dts","pcm","flac"]
	TargetCodec           string   `json:"target_codec"`     // "aac", "opus", "eac3", "ac3", "copy"
	BitratePerChannelKbps int      `json:"bitrate_per_channel_kbps"`
	MaxChannels           int      `json:"max_channels"` // 0 = preserve, 2 = stereo, 6 = 5.1
	AddStereoCompatTrack  bool     `json:"add_stereo_compat_track"`
}

// SubtitleRules defines subtitle track filtering.
type SubtitleRules struct {
	Enabled             bool     `json:"enabled"`
	KeepLanguages       []string `json:"keep_languages"`
	StripOtherLanguages bool     `json:"strip_other_languages"`
	KeepForced          bool     `json:"keep_forced"`
	DropImageSubtitles  bool     `json:"drop_image_subtitles"`
}

// ContainerRules defines container remux & metadata behavior.
type ContainerRules struct {
	Target           string `json:"target"` // "mkv", "mp4", "preserve"
	FastStart        bool   `json:"fast_start"`
	PreserveMetadata bool   `json:"preserve_metadata"`
	PreserveChapters bool   `json:"preserve_chapters"`
	StripCoverArt    bool   `json:"strip_cover_art"`
}

// SafetyRules governs dry-run, backups, and post-encode verification.
type SafetyRules struct {
	DryRun               bool    `json:"dry_run"`
	BackupOriginals      bool    `json:"backup_originals"`
	BackupDir            string  `json:"backup_dir"`
	DurationToleranceSec float64 `json:"duration_tolerance_sec"`
	DurationTolerancePct float64 `json:"duration_tolerance_pct"`
}

// Profile is a declarative, reusable optimization policy.
type Profile struct {
	ID          string         `json:"id"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	IsDefault   bool           `json:"is_default"`
	Video       VideoRules     `json:"video"`
	Audio       AudioRules     `json:"audio"`
	Subtitle    SubtitleRules  `json:"subtitle"`
	Container   ContainerRules `json:"container"`
	Safety      SafetyRules    `json:"safety"`
	CreatedAt   time.Time      `json:"created_at"`
	UpdatedAt   time.Time      `json:"updated_at"`
}

// Library maps a filesystem directory to a Profile.
type Library struct {
	ID                 string     `json:"id"`
	Name               string     `json:"name"`
	Path               string     `json:"path"`
	ProfileID          string     `json:"profile_id"`
	ProfileName        string     `json:"profile_name,omitempty"`
	Enabled            bool       `json:"enabled"`
	ScanIntervalMin    int        `json:"scan_interval_min"`
	Extensions         []string   `json:"extensions"`
	ExcludePatterns    []string   `json:"exclude_patterns"`
	LastScanAt         *time.Time `json:"last_scan_at,omitempty"`
	LastScanDurationMs int64      `json:"last_scan_duration_ms"`
	FileCount          int        `json:"file_count"`
	QueuedCount        int        `json:"queued_count"`
	CompletedCount     int        `json:"completed_count"`
	TotalSizeBytes     int64      `json:"total_size_bytes"`
	SavedBytes         int64      `json:"saved_bytes"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
}

// ProbeStream represents a normalized stream from ffprobe.
type ProbeStream struct {
	Index           int    `json:"index"`
	CodecType       string `json:"codec_type"` // "video", "audio", "subtitle", "data", "attachment"
	CodecName       string `json:"codec_name"`
	CodecLongName   string `json:"codec_long_name,omitempty"`
	Profile         string `json:"profile,omitempty"`
	PixFmt          string `json:"pix_fmt,omitempty"`
	BitDepth        int    `json:"bit_depth,omitempty"`
	Width           int    `json:"width,omitempty"`
	Height          int    `json:"height,omitempty"`
	FrameRate       string `json:"frame_rate,omitempty"`
	BitRate         int64  `json:"bit_rate,omitempty"`
	Channels        int    `json:"channels,omitempty"`
	ChannelLayout   string `json:"channel_layout,omitempty"`
	SampleRate      int    `json:"sample_rate,omitempty"`
	Language        string `json:"language,omitempty"`
	Title           string `json:"title,omitempty"`
	Default         bool   `json:"default"`
	Forced          bool   `json:"forced"`
	AttachedPic     bool   `json:"attached_pic"`
	ColorSpace      string `json:"color_space,omitempty"`
	ColorTransfer   string `json:"color_transfer,omitempty"`
	ColorPrimaries  string `json:"color_primaries,omitempty"`
	ColorRange      string `json:"color_range,omitempty"`
	IsHDR           bool   `json:"is_hdr"`
	HDRFormat       string `json:"hdr_format,omitempty"` // "HDR10", "HLG", "DolbyVision", ""
	IsImageSubtitle bool   `json:"is_image_subtitle"`
}

// ProbeResult is the cached media inspection result.
type ProbeResult struct {
	FilePath      string        `json:"file_path"`
	Container     string        `json:"container"`
	FormatName    string        `json:"format_name"`
	DurationSec   float64       `json:"duration_sec"`
	SizeBytes     int64         `json:"size_bytes"`
	BitRate       int64         `json:"bit_rate"`
	ChapterCount  int           `json:"chapter_count"`
	Streams       []ProbeStream `json:"streams"`
	PrimaryVideo  *ProbeStream  `json:"primary_video,omitempty"`
	IsHDR         bool          `json:"is_hdr"`
	ResolutionTag string        `json:"resolution_tag,omitempty"` // "4K", "1080p", "720p", "SD"
}

// SampleClipResult stores one sample clip's measurement.
type SampleClipResult struct {
	StartSec      float64 `json:"start_sec"`
	DurationSec   float64 `json:"duration_sec"`
	OutputBytes   int64   `json:"output_bytes"`
	BitrateKbps   float64 `json:"bitrate_kbps"`
	SSIM          float64 `json:"ssim,omitempty"`
	VMAF          float64 `json:"vmaf,omitempty"`
	ElapsedMillis int64   `json:"elapsed_ms"`
}

// SampleResult summarizes pre-encode sample testing.
type SampleResult struct {
	Ran                 bool               `json:"ran"`
	SkippedReason       string             `json:"skipped_reason,omitempty"`
	Clips               []SampleClipResult `json:"clips,omitempty"`
	QualityUsed         int                `json:"quality_used"`
	AvgSSIM             float64            `json:"avg_ssim,omitempty"`
	AvgVMAF             float64            `json:"avg_vmaf,omitempty"`
	ProjectedVideoBytes int64              `json:"projected_video_bytes"`
	ProjectedTotalBytes int64              `json:"projected_total_bytes"`
	ProjectedSavingsPct float64            `json:"projected_savings_pct"`
	Pass                bool               `json:"pass"`
	Decision            string             `json:"decision"` // "transcode", "remux_only", "skip"
	ElapsedMillis       int64              `json:"elapsed_ms"`
}

// ExecutionPlan is the single-pass FFmpeg command plan produced by internal/planner.
type ExecutionPlan struct {
	Action           string   `json:"action"` // "transcode", "remux", "noop"
	VideoTranscode   bool     `json:"video_transcode"`
	Encoder          string   `json:"encoder,omitempty"`
	Backend          string   `json:"backend,omitempty"` // "qsv", "vaapi", "nvenc", "amf", "cpu", "copy"
	IsHWAccel        bool     `json:"is_hw_accel"`
	TargetCodec      string   `json:"target_codec,omitempty"`
	TargetBitDepth   int      `json:"target_bit_depth,omitempty"`
	QualityValue     int      `json:"quality_value,omitempty"`
	TargetContainer  string   `json:"target_container"`
	TargetExtension  string   `json:"target_extension"`
	PreserveHDR      bool     `json:"preserve_hdr"`
	InputArgs        []string `json:"input_args"`
	FilterVideo      string   `json:"filter_video,omitempty"`
	MapArgs          []string `json:"map_args"`
	VideoArgs        []string `json:"video_args"`
	AudioArgs        []string `json:"audio_args"`
	SubtitleArgs     []string `json:"subtitle_args"`
	OutputArgs       []string `json:"output_args"`
	Reasons          []string `json:"reasons"`
	KeptAudioCount   int      `json:"kept_audio_count"`
	DroppedAudio     int      `json:"dropped_audio"`
	KeptSubCount     int      `json:"kept_sub_count"`
	DroppedSubs      int      `json:"dropped_subs"`
	EstimatedAudioB  int64    `json:"estimated_audio_bytes"`
	EstimatedSubB    int64    `json:"estimated_sub_bytes"`
	CommandPreview   string   `json:"command_preview"`
}

// MediaFile represents a single indexed file inside a Library.
type MediaFile struct {
	ID           string         `json:"id"`
	LibraryID    string         `json:"library_id"`
	LibraryName  string         `json:"library_name,omitempty"`
	RelPath      string         `json:"rel_path"`
	AbsPath      string         `json:"abs_path"`
	SizeBytes    int64          `json:"size_bytes"`
	ModTimeUnix  int64          `json:"mod_time_unix"`
	Status       string         `json:"status"`
	RuleHash     string         `json:"rule_hash"`
	Probe        *ProbeResult   `json:"probe,omitempty"`
	Plan         *ExecutionPlan `json:"plan,omitempty"`
	Sample       *SampleResult  `json:"sample,omitempty"`
	OriginalSize int64          `json:"original_size"`
	NewSize      int64          `json:"new_size"`
	SavedBytes   int64          `json:"saved_bytes"`
	VideoCodec   string         `json:"video_codec"`
	Resolution   string         `json:"resolution"`
	DurationSec  float64        `json:"duration_sec"`
	IsHDR        bool           `json:"is_hdr"`
	ErrorMsg     string         `json:"error_msg,omitempty"`
	UpdatedAt    time.Time      `json:"updated_at"`
	ProcessedAt  *time.Time     `json:"processed_at,omitempty"`
}

// EncoderCapability describes a smoke-tested encoder on a worker node.
type EncoderCapability struct {
	Name          string `json:"name"`    // e.g. "hevc_qsv", "hevc_nvenc", "libsvtav1"
	Codec         string `json:"codec"`   // "hevc", "av1", "h264"
	Backend       string `json:"backend"` // "qsv", "vaapi", "nvenc", "amf", "cpu"
	IsHW          bool   `json:"is_hw"`
	Supports10Bit bool   `json:"supports_10bit"`
	Device        string `json:"device,omitempty"`
}

// HardwareCapabilities summarizes a worker's tested encoding features.
type HardwareCapabilities struct {
	OS            string              `json:"os,omitempty"`
	FFmpegVersion string              `json:"ffmpeg_version"`
	CPUCores      int                 `json:"cpu_cores"`
	VAAPIDevice   string              `json:"vaapi_device,omitempty"`
	HasVMAF       bool                `json:"has_vmaf"`
	HasSSIM       bool                `json:"has_ssim"`
	Encoders      []EncoderCapability `json:"encoders"`
}

// Node represents an embedded or remote worker node.
type Node struct {
	ID           string               `json:"id"`
	Name         string               `json:"name"`
	Mode         string               `json:"mode"` // "embedded", "remote"
	OS           string               `json:"os"`
	Arch         string               `json:"arch"`
	Hostname     string               `json:"hostname"`
	Status       string               `json:"status"`
	GPUSlots     int                  `json:"gpu_slots"`
	CPUSlots     int                  `json:"cpu_slots"`
	ActiveGPU    int                  `json:"active_gpu"`
	ActiveCPU    int                  `json:"active_cpu"`
	Paused       bool                 `json:"paused"`
	TransferMode string               `json:"transfer_mode"` // "auto", "direct", "http"
	PathMappings []PathMapping        `json:"path_mappings"`
	Capabilities HardwareCapabilities `json:"capabilities"`
	Version      string               `json:"version"`
	LastSeenAt   time.Time            `json:"last_seen_at"`
	CreatedAt    time.Time            `json:"created_at"`
}

// Job tracks an active or historical optimization run on a file.
type Job struct {
	ID            string        `json:"id"`
	FileID        string        `json:"file_id"`
	LibraryID     string        `json:"library_id"`
	FileName      string        `json:"file_name,omitempty"`
	RelPath       string        `json:"rel_path,omitempty"`
	NodeID        string        `json:"node_id"`
	NodeName      string        `json:"node_name"`
	Status        string        `json:"status"`
	Stage         string        `json:"stage"`
	ProgressPct   float64       `json:"progress_pct"`
	FPS           float64       `json:"fps"`
	Speed         float64       `json:"speed"`
	BitrateKbps   float64       `json:"bitrate_kbps"`
	ETASec        int64         `json:"eta_sec"`
	EncoderUsed   string        `json:"encoder_used"`
	BackendUsed   string        `json:"backend_used"`
	IsHWAccel     bool          `json:"is_hw_accel"`
	QualityUsed   int           `json:"quality_used"`
	OriginalSize  int64         `json:"original_size"`
	EstimatedSize int64         `json:"estimated_size"`
	OutputSize    int64         `json:"output_size"`
	SavedBytes    int64         `json:"saved_bytes"`
	CommandLine   string        `json:"command_line,omitempty"`
	Sample        *SampleResult `json:"sample,omitempty"`
	LogTail       string        `json:"log_tail,omitempty"`
	ErrorMsg      string        `json:"error_msg,omitempty"`
	StartedAt     *time.Time    `json:"started_at,omitempty"`
	FinishedAt    *time.Time    `json:"finished_at,omitempty"`
	CreatedAt     time.Time     `json:"created_at"`
}

// MediaServerConfig configures Plex, Jellyfin, or Emby stream monitoring.
type MediaServerConfig struct {
	ID                   string `json:"id"`
	Name                 string `json:"name"`
	Type                 string `json:"type"` // "plex", "jellyfin", "emby"
	URL                  string `json:"url"`
	APIKey               string `json:"api_key"`
	Enabled              bool   `json:"enabled"`
	PauseOnAnyStream     bool   `json:"pause_on_any_stream"`
	PauseOnTranscodeOnly bool   `json:"pause_on_transcode_only"`
	Action               string `json:"action"` // "hold_queue", "suspend_workers"
	MaxAllowedStreams    int    `json:"max_allowed_streams"`
}

// ActiveSession represents a live viewer stream on Plex/Jellyfin/Emby.
type ActiveSession struct {
	User        string `json:"user"`
	Title       string `json:"title"`
	Player      string `json:"player"`
	IsTranscode bool   `json:"is_transcode"`
	State       string `json:"state"`
}

// MediaServerStatus is the live polled state of a media server.
type MediaServerStatus struct {
	ServerID         string          `json:"server_id"`
	ServerName       string          `json:"server_name"`
	Type             string          `json:"type"`
	Online           bool            `json:"online"`
	ActiveStreams    int             `json:"active_streams"`
	TranscodeStreams int             `json:"transcode_streams"`
	ShouldPause      bool            `json:"should_pause"`
	Action           string          `json:"action"`
	Sessions         []ActiveSession `json:"sessions"`
	CheckedAt        time.Time       `json:"checked_at"`
	Error            string          `json:"error,omitempty"`
}

// ScheduleWindow defines an hourly scheduling window.
type ScheduleWindow struct {
	DayOfWeek  int    `json:"day_of_week"` // -1 = every day, 0=Sun..6=Sat
	StartHour  int    `json:"start_hour"`  // 0..23
	EndHour    int    `json:"end_hour"`    // 1..24
	Mode       string `json:"mode"`        // "full", "throttled", "paused"
	MaxWorkers int    `json:"max_workers"` // used when mode == "throttled"
}

// ScheduleConfig holds scheduling rules.
type ScheduleConfig struct {
	Enabled  bool             `json:"enabled"`
	Timezone string           `json:"timezone"`
	Windows  []ScheduleWindow `json:"windows"`
}

// AppSettings stores global application configuration persisted in SQLite.
type AppSettings struct {
	GlobalPaused          bool                `json:"global_paused"`
	WorkerToken           string              `json:"worker_token"`
	DefaultScratchDir     string              `json:"default_scratch_dir"`
	DefaultBackupDir      string              `json:"default_backup_dir"`
	StreamPollIntervalSec int                 `json:"stream_poll_interval_sec"`
	MediaServers          []MediaServerConfig `json:"media_servers"`
	Schedule              ScheduleConfig      `json:"schedule"`
}

// DashboardStats summarizes overall system state for the UI.
type DashboardStats struct {
	TotalFiles         int                 `json:"total_files"`
	PendingFiles       int                 `json:"pending_files"`
	QueuedFiles        int                 `json:"queued_files"`
	ProcessingFiles    int                 `json:"processing_files"`
	CompletedFiles     int                 `json:"completed_files"`
	SkippedFiles       int                 `json:"skipped_files"`
	DryRunFiles        int                 `json:"dry_run_files"`
	FailedFiles        int                 `json:"failed_files"`
	TotalOriginalBytes int64               `json:"total_original_bytes"`
	TotalSavedBytes    int64               `json:"total_saved_bytes"`
	TotalLibraryBytes  int64               `json:"total_library_bytes"`
	SavingsPercent     float64             `json:"savings_percent"`
	OnlineNodes        int                 `json:"online_nodes"`
	TotalNodes         int                 `json:"total_nodes"`
	GlobalPaused       bool                `json:"global_paused"`
	EffectivePause     bool                `json:"effective_pause"`
	PauseReason        string              `json:"pause_reason,omitempty"`
	PauseAction        string              `json:"pause_action,omitempty"`
	ActiveJobs         []Job               `json:"active_jobs"`
	RecentJobs         []Job               `json:"recent_jobs"`
	Nodes              []Node              `json:"nodes"`
	MediaServers       []MediaServerStatus `json:"media_servers"`
}

// WorkerRegisterRequest is sent by a worker when joining the server.
type WorkerRegisterRequest struct {
	ID           string               `json:"id"`
	Name         string               `json:"name"`
	Mode         string               `json:"mode"`
	OS           string               `json:"os"`
	Arch         string               `json:"arch"`
	Hostname     string               `json:"hostname"`
	GPUSlots     int                  `json:"gpu_slots"`
	CPUSlots     int                  `json:"cpu_slots"`
	TransferMode string               `json:"transfer_mode"`
	PathMappings []PathMapping        `json:"path_mappings"`
	Capabilities HardwareCapabilities `json:"capabilities"`
	Version      string               `json:"version"`
}

// WorkerHeartbeatRequest updates worker load and checks directives.
type WorkerHeartbeatRequest struct {
	NodeID    string `json:"node_id"`
	ActiveGPU int    `json:"active_gpu"`
	ActiveCPU int    `json:"active_cpu"`
}

// WorkerHeartbeatResponse sends server control directives to workers.
type WorkerHeartbeatResponse struct {
	Paused         bool     `json:"paused"`
	SuspendActive  bool     `json:"suspend_active"`
	PauseReason    string   `json:"pause_reason,omitempty"`
	CanceledJobIDs []string `json:"canceled_job_ids,omitempty"`
	GPUSlots       int      `json:"gpu_slots"`
	CPUSlots       int      `json:"cpu_slots"`
}

// WorkerClaimRequest asks the server for the next compatible job.
type WorkerClaimRequest struct {
	NodeID       string `json:"node_id"`
	FreeGPUSlots int    `json:"free_gpu_slots"`
	FreeCPUSlots int    `json:"free_cpu_slots"`
}

// JobAssignment carries everything a worker needs to process one file.
type JobAssignment struct {
	Job         Job           `json:"job"`
	File        MediaFile     `json:"file"`
	Profile     Profile       `json:"profile"`
	Plan        ExecutionPlan `json:"plan"`
	DownloadURL string        `json:"download_url"`
	UploadURL   string        `json:"upload_url"`
}

// JobProgressUpdate reports live metrics during sampling/encoding.
type JobProgressUpdate struct {
	NodeID        string        `json:"node_id"`
	Status        string        `json:"status"`
	Stage         string        `json:"stage"`
	ProgressPct   float64       `json:"progress_pct"`
	FPS           float64       `json:"fps"`
	Speed         float64       `json:"speed"`
	BitrateKbps   float64       `json:"bitrate_kbps"`
	ETASec        int64         `json:"eta_sec"`
	EncoderUsed   string        `json:"encoder_used,omitempty"`
	BackendUsed   string        `json:"backend_used,omitempty"`
	IsHWAccel     bool          `json:"is_hw_accel"`
	QualityUsed   int           `json:"quality_used,omitempty"`
	EstimatedSize int64         `json:"estimated_size,omitempty"`
	CommandLine   string        `json:"command_line,omitempty"`
	Sample        *SampleResult `json:"sample,omitempty"`
	LogTail       string        `json:"log_tail,omitempty"`
}

// JobCompleteRequest finalizes a job on the server.
type JobCompleteRequest struct {
	NodeID           string        `json:"node_id"`
	Status           string        `json:"status"`      // "completed", "skipped", "failed", "canceled"
	FileStatus       string        `json:"file_status"` // final MediaFile status
	OriginalSize     int64         `json:"original_size"`
	OutputSize       int64         `json:"output_size"`
	SavedBytes       int64         `json:"saved_bytes"`
	NewRelPath       string        `json:"new_rel_path,omitempty"`
	NewAbsPath       string        `json:"new_abs_path,omitempty"`
	NewModTimeUnix   int64         `json:"new_mod_time_unix,omitempty"`
	NewProbe         *ProbeResult  `json:"new_probe,omitempty"`
	EncoderUsed      string        `json:"encoder_used,omitempty"`
	BackendUsed      string        `json:"backend_used,omitempty"`
	QualityUsed      int           `json:"quality_used,omitempty"`
	CommandLine      string        `json:"command_line,omitempty"`
	Sample           *SampleResult `json:"sample,omitempty"`
	LogTail          string        `json:"log_tail,omitempty"`
	ErrorMsg         string        `json:"error_msg,omitempty"`
	ReplacedDirectly bool          `json:"replaced_directly"`
}

// WSEvent is broadcast over WebSocket to UI clients.
type WSEvent struct {
	Type      string    `json:"type"`
	Payload   any       `json:"payload"`
	Timestamp time.Time `json:"timestamp"`
}
