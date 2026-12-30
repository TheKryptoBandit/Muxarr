package config

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/muxarr/muxarr/internal/models"
	"gopkg.in/yaml.v3"
)

// Version is automatically updated by release-please and can be overridden at build time via -ldflags -X.
var Version = "0.1.0" // x-release-please-version

// Config holds startup configuration for Server, Worker, or All-in-One mode.
type Config struct {
	Mode            string               `yaml:"mode"`
	ListenAddr      string               `yaml:"listen_addr"`
	DataDir         string               `yaml:"data_dir"`
	ScratchDir      string               `yaml:"scratch_dir"`
	AuthToken       string               `yaml:"auth_token"`
	LogLevel        string               `yaml:"log_level"`
	FFmpegPath      string               `yaml:"ffmpeg_path"`
	FFprobePath     string               `yaml:"ffprobe_path"`
	ServerURL       string               `yaml:"server_url"`
	NodeID          string               `yaml:"node_id"`
	NodeName        string               `yaml:"node_name"`
	GPUSlots        int                  `yaml:"gpu_slots"`
	CPUSlots        int                  `yaml:"cpu_slots"`
	TransferMode    string               `yaml:"transfer_mode"` // "auto", "direct", "http"
	PathMappings    []models.PathMapping `yaml:"path_mappings"`
	LowPriority     bool                 `yaml:"low_priority"`
	ScanConcurrency int                  `yaml:"scan_concurrency"`
}

// Default returns sensible defaults for local or Docker deployment.
func Default() *Config {
	host, _ := os.Hostname()
	if host == "" {
		host = "muxarr-node"
	}
	return &Config{
		Mode:            models.ModeAllInOne,
		ListenAddr:      ":8265",
		DataDir:         "./data",
		ScratchDir:      "./scratch",
		LogLevel:        "info",
		FFmpegPath:      "ffmpeg",
		FFprobePath:     "ffprobe",
		NodeName:        host,
		GPUSlots:        1,
		CPUSlots:        1,
		TransferMode:    "auto",
		LowPriority:     true,
		ScanConcurrency: 4,
	}
}

// Load reads defaults, optional YAML file, and MUXARR_* environment overrides.
func Load(configPath string) (*Config, error) {
	cfg := Default()

	if configPath != "" {
		if data, err := os.ReadFile(configPath); err == nil {
			if err := yaml.Unmarshal(data, cfg); err != nil {
				return nil, err
			}
		} else if !os.IsNotExist(err) {
			return nil, err
		}
	}

	applyEnv(cfg)
	normalize(cfg)
	return cfg, nil
}

func applyEnv(cfg *Config) {
	if v := os.Getenv("MUXARR_MODE"); v != "" {
		cfg.Mode = strings.ToLower(strings.TrimSpace(v))
	}
	if v := os.Getenv("MUXARR_LISTEN"); v != "" {
		cfg.ListenAddr = strings.TrimSpace(v)
	}
	if v := os.Getenv("MUXARR_DATA_DIR"); v != "" {
		cfg.DataDir = strings.TrimSpace(v)
	}
	if v := os.Getenv("MUXARR_SCRATCH_DIR"); v != "" {
		cfg.ScratchDir = strings.TrimSpace(v)
	}
	if v := os.Getenv("MUXARR_TOKEN"); v != "" {
		cfg.AuthToken = strings.TrimSpace(v)
	}
	if v := os.Getenv("MUXARR_LOG_LEVEL"); v != "" {
		cfg.LogLevel = strings.ToLower(strings.TrimSpace(v))
	}
	if v := os.Getenv("MUXARR_FFMPEG"); v != "" {
		cfg.FFmpegPath = strings.TrimSpace(v)
	}
	if v := os.Getenv("MUXARR_FFPROBE"); v != "" {
		cfg.FFprobePath = strings.TrimSpace(v)
	}
	if v := os.Getenv("MUXARR_SERVER_URL"); v != "" {
		cfg.ServerURL = strings.TrimRight(strings.TrimSpace(v), "/")
	}
	if v := os.Getenv("MUXARR_NODE_ID"); v != "" {
		cfg.NodeID = strings.TrimSpace(v)
	}
	if v := os.Getenv("MUXARR_NODE_NAME"); v != "" {
		cfg.NodeName = strings.TrimSpace(v)
	}
	if v := os.Getenv("MUXARR_GPU_SLOTS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			cfg.GPUSlots = n
		}
	}
	if v := os.Getenv("MUXARR_CPU_SLOTS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			cfg.CPUSlots = n
		}
	}
	if v := os.Getenv("MUXARR_TRANSFER_MODE"); v != "" {
		cfg.TransferMode = strings.ToLower(strings.TrimSpace(v))
	}
	if v := os.Getenv("MUXARR_LOW_PRIORITY"); v != "" {
		cfg.LowPriority = v == "1" || strings.EqualFold(v, "true")
	}
	// MUXARR_PATH_MAPS format: "/media=Z:\media;/tv=Z:\tv"
	if v := os.Getenv("MUXARR_PATH_MAPS"); v != "" {
		cfg.PathMappings = ParsePathMappings(v)
	}
}

// ParsePathMappings parses "serverPrefix=localPrefix;server2=local2".
func ParsePathMappings(raw string) []models.PathMapping {
	var out []models.PathMapping
	for _, part := range strings.Split(raw, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		kv := strings.SplitN(part, "=", 2)
		if len(kv) != 2 {
			continue
		}
		s := strings.TrimSpace(kv[0])
		l := strings.TrimSpace(kv[1])
		if s != "" && l != "" {
			out = append(out, models.PathMapping{ServerPrefix: s, LocalPrefix: l})
		}
	}
	return out
}

func normalize(cfg *Config) {
	if cfg.Mode == "" {
		cfg.Mode = models.ModeAllInOne
	}
	if cfg.ListenAddr == "" {
		cfg.ListenAddr = ":8265"
	}
	if cfg.DataDir != "" {
		if abs, err := filepath.Abs(cfg.DataDir); err == nil {
			cfg.DataDir = abs
		}
	}
	if cfg.ScratchDir != "" {
		if abs, err := filepath.Abs(cfg.ScratchDir); err == nil {
			cfg.ScratchDir = abs
		}
	}
	if cfg.TransferMode == "" {
		cfg.TransferMode = "auto"
	}
	if cfg.ScanConcurrency <= 0 {
		cfg.ScanConcurrency = 4
	}
	if cfg.GPUSlots == 0 && cfg.CPUSlots == 0 {
		cfg.CPUSlots = 1
	}
}
