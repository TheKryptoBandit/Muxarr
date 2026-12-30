package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/muxarr/muxarr/internal/config"
	"github.com/muxarr/muxarr/internal/db"
	"github.com/muxarr/muxarr/internal/hardware"
	"github.com/muxarr/muxarr/internal/models"
	"github.com/muxarr/muxarr/internal/server"
	"github.com/muxarr/muxarr/internal/worker"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "probe":
			runProbe(os.Args[2:])
			return
		case "version", "--version", "-v":
			fmt.Printf("muxarr %s\n", config.Version)
			return
		case "run":
			os.Args = append([]string{os.Args[0]}, os.Args[2:]...)
		}
	}

	var (
		configPath   string
		mode         string
		listenAddr   string
		dataDir      string
		scratchDir   string
		serverURL    string
		authToken    string
		nodeName     string
		nodeID       string
		gpuSlots     int
		cpuSlots     int
		transferMode string
		pathMaps     string
		ffmpegPath   string
		ffprobePath  string
	)

	flag.StringVar(&configPath, "config", "", "Path to optional YAML config file")
	flag.StringVar(&mode, "mode", "", "Run mode: all-in-one | server | worker")
	flag.StringVar(&listenAddr, "listen", "", "HTTP listen address (default :8265)")
	flag.StringVar(&dataDir, "data", "", "Data directory for SQLite database")
	flag.StringVar(&scratchDir, "scratch", "", "Local fast scratch directory for transcoding")
	flag.StringVar(&serverURL, "server", "", "Server URL when running in worker mode (e.g. http://192.168.1.10:8265)")
	flag.StringVar(&authToken, "token", "", "Worker authentication token")
	flag.StringVar(&nodeName, "name", "", "Human-readable worker node name")
	flag.StringVar(&nodeID, "node-id", "", "Stable worker node ID")
	flag.IntVar(&gpuSlots, "gpu-slots", -1, "Concurrent hardware GPU encode slots")
	flag.IntVar(&cpuSlots, "cpu-slots", -1, "Concurrent CPU/remux worker slots")
	flag.StringVar(&transferMode, "transfer", "", "Worker file transfer mode: auto | direct | http")
	flag.StringVar(&pathMaps, "path-map", "", "Semicolon-separated path maps: /media=Z:\\media;/tv=Z:\\tv")
	flag.StringVar(&ffmpegPath, "ffmpeg", "", "Path to ffmpeg executable")
	flag.StringVar(&ffprobePath, "ffprobe", "", "Path to ffprobe executable")
	flag.Parse()

	cfg, err := config.Load(configPath)
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	if mode != "" {
		cfg.Mode = strings.ToLower(mode)
	}
	if listenAddr != "" {
		cfg.ListenAddr = listenAddr
	}
	if dataDir != "" {
		cfg.DataDir = dataDir
	}
	if scratchDir != "" {
		cfg.ScratchDir = scratchDir
	}
	if serverURL != "" {
		cfg.ServerURL = strings.TrimRight(serverURL, "/")
	}
	if authToken != "" {
		cfg.AuthToken = authToken
	}
	if nodeName != "" {
		cfg.NodeName = nodeName
	}
	if nodeID != "" {
		cfg.NodeID = nodeID
	}
	if gpuSlots >= 0 {
		cfg.GPUSlots = gpuSlots
	}
	if cpuSlots >= 0 {
		cfg.CPUSlots = cpuSlots
	}
	if transferMode != "" {
		cfg.TransferMode = strings.ToLower(transferMode)
	}
	if pathMaps != "" {
		cfg.PathMappings = config.ParsePathMappings(pathMaps)
	}
	if ffmpegPath != "" {
		cfg.FFmpegPath = ffmpegPath
	}
	if ffprobePath != "" {
		cfg.FFprobePath = ffprobePath
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	switch cfg.Mode {
	case models.ModeWorker:
		if cfg.ServerURL == "" {
			log.Fatal("worker mode requires --server (or MUXARR_SERVER_URL)")
		}
		if cfg.AuthToken == "" {
			log.Fatal("worker mode requires --token (or MUXARR_TOKEN)")
		}
		agent := worker.New(cfg, cfg.ServerURL, cfg.AuthToken, "remote")
		if err := agent.Run(ctx); err != nil && ctx.Err() == nil {
			log.Fatalf("worker exited with error: %v", err)
		}

	case models.ModeServer, models.ModeAllInOne:
		store, err := db.Open(cfg.DataDir, cfg.AuthToken, cfg.ScratchDir)
		if err != nil {
			log.Fatalf("open database: %v", err)
		}
		defer store.Close()

		settings, err := store.GetSettings()
		if err != nil {
			log.Fatalf("load settings: %v", err)
		}
		log.Printf("[muxarr] worker join token: %s", settings.WorkerToken)

		srv := server.New(cfg, store)

		if cfg.Mode == models.ModeAllInOne {
			localURL := localServerURL(cfg.ListenAddr)
			agent := worker.New(cfg, localURL, settings.WorkerToken, "embedded")
			go func() {
				if err := agent.Run(ctx); err != nil && ctx.Err() == nil {
					log.Printf("[embedded-worker] exited: %v", err)
				}
			}()
		}

		if err := srv.Start(ctx); err != nil {
			log.Fatalf("server error: %v", err)
		}

	default:
		log.Fatalf("unknown mode %q (expected all-in-one, server, or worker)", cfg.Mode)
	}
}

func runProbe(args []string) {
	fs := flag.NewFlagSet("probe", flag.ExitOnError)
	ffmpeg := fs.String("ffmpeg", "ffmpeg", "Path to ffmpeg executable")
	_ = fs.Parse(args)
	caps := hardware.Detect(context.Background(), *ffmpeg)
	b, _ := json.MarshalIndent(caps, "", "  ")
	fmt.Println(string(b))
}

func localServerURL(listenAddr string) string {
	host, port, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return "http://127.0.0.1:8265"
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return fmt.Sprintf("http://%s:%s", host, port)
}
