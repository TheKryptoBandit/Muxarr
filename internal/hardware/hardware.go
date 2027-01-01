package hardware

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/muxarr/muxarr/internal/models"
)

type candidateEncoder struct {
	Name    string
	Codec   string
	Backend string
	IsHW    bool
	Pix8    string
	Pix10   string
}

var allCandidates = []candidateEncoder{
	// Intel Quick Sync
	{Name: "hevc_qsv", Codec: "hevc", Backend: "qsv", IsHW: true, Pix8: "nv12", Pix10: "p010le"},
	{Name: "av1_qsv", Codec: "av1", Backend: "qsv", IsHW: true, Pix8: "nv12", Pix10: "p010le"},
	// NVIDIA NVENC
	{Name: "hevc_nvenc", Codec: "hevc", Backend: "nvenc", IsHW: true, Pix8: "yuv420p", Pix10: "p010le"},
	{Name: "av1_nvenc", Codec: "av1", Backend: "nvenc", IsHW: true, Pix8: "yuv420p", Pix10: "p010le"},
	// AMD AMF (Windows)
	{Name: "hevc_amf", Codec: "hevc", Backend: "amf", IsHW: true, Pix8: "nv12", Pix10: "p010le"},
	{Name: "av1_amf", Codec: "av1", Backend: "amf", IsHW: true, Pix8: "nv12", Pix10: "p010le"},
	// Linux VAAPI (Intel & AMD)
	{Name: "hevc_vaapi", Codec: "hevc", Backend: "vaapi", IsHW: true, Pix8: "nv12", Pix10: "p010le"},
	{Name: "av1_vaapi", Codec: "av1", Backend: "vaapi", IsHW: true, Pix8: "nv12", Pix10: "p010le"},
	// Software CPU fallbacks
	{Name: "libx265", Codec: "hevc", Backend: "cpu", IsHW: false, Pix8: "yuv420p", Pix10: "yuv420p10le"},
	{Name: "libsvtav1", Codec: "av1", Backend: "cpu", IsHW: false, Pix8: "yuv420p", Pix10: "yuv420p10le"},
	{Name: "libx264", Codec: "h264", Backend: "cpu", IsHW: false, Pix8: "yuv420p", Pix10: "yuv420p10le"},
}

// Detect inspects ffmpeg version, filters, VAAPI render nodes, and runs fast
// synthetic 5-frame smoke tests against every compiled encoder so only truly
// functional hardware and 10-bit modes are advertised.
func Detect(ctx context.Context, ffmpegPath string) models.HardwareCapabilities {
	if ffmpegPath == "" {
		ffmpegPath = "ffmpeg"
	}

	caps := models.HardwareCapabilities{
		OS:          runtime.GOOS,
		CPUCores:    runtime.NumCPU(),
		VAAPIDevice: findVAAPIDevice(),
	}

	caps.FFmpegVersion = readFFmpegVersion(ctx, ffmpegPath)
	compiledEncoders := readList(ctx, ffmpegPath, "-encoders")
	compiledFilters := readList(ctx, ffmpegPath, "-filters")

	caps.HasVMAF = strings.Contains(compiledFilters, "libvmaf")
	caps.HasSSIM = strings.Contains(compiledFilters, " ssim ")

	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		detected = make([]models.EncoderCapability, 0, len(allCandidates))
	)

	for _, c := range allCandidates {
		if !strings.Contains(compiledEncoders, " "+c.Name+" ") {
			continue
		}
		if c.Backend == "vaapi" && caps.VAAPIDevice == "" {
			continue
		}
		if c.Backend == "amf" && runtime.GOOS != "windows" {
			continue
		}

		cand := c
		wg.Add(1)
		go func() {
			defer wg.Done()
			if !smokeTestEncoder(ctx, ffmpegPath, cand, cand.Pix8, caps.VAAPIDevice) {
				// Some encoders (e.g. 10-bit-only builds or specific hardware) might only succeed on 10-bit
				if !smokeTestEncoder(ctx, ffmpegPath, cand, cand.Pix10, caps.VAAPIDevice) {
					return
				}
				mu.Lock()
				detected = append(detected, models.EncoderCapability{
					Name:          cand.Name,
					Codec:         cand.Codec,
					Backend:       cand.Backend,
					IsHW:          cand.IsHW,
					Supports10Bit: true,
					Device:        deviceFor(cand, caps.VAAPIDevice),
				})
				mu.Unlock()
				return
			}

			supports10 := false
			if cand.Pix10 != "" {
				supports10 = smokeTestEncoder(ctx, ffmpegPath, cand, cand.Pix10, caps.VAAPIDevice)
			}

			mu.Lock()
			detected = append(detected, models.EncoderCapability{
				Name:          cand.Name,
				Codec:         cand.Codec,
				Backend:       cand.Backend,
				IsHW:          cand.IsHW,
				Supports10Bit: supports10,
				Device:        deviceFor(cand, caps.VAAPIDevice),
			})
			mu.Unlock()
		}()
	}

	wg.Wait()

	// Preserve deterministic candidate ordering.
	order := make(map[string]int, len(allCandidates))
	for i, c := range allCandidates {
		order[c.Name] = i
	}
	sorted := make([]models.EncoderCapability, 0, len(detected))
	for _, c := range allCandidates {
		for _, d := range detected {
			if d.Name == c.Name {
				sorted = append(sorted, d)
			}
		}
	}
	caps.Encoders = sorted
	return caps
}

func deviceFor(c candidateEncoder, vaapiDevice string) string {
	if c.Backend == "vaapi" {
		return vaapiDevice
	}
	if c.Backend == "qsv" && runtime.GOOS == "linux" {
		return vaapiDevice
	}
	return ""
}

func findVAAPIDevice() string {
	if runtime.GOOS != "linux" {
		return ""
	}
	if env := os.Getenv("MUXARR_VAAPI_DEVICE"); env != "" {
		if _, err := os.Stat(env); err == nil {
			return env
		}
	}
	matches, err := filepath.Glob("/dev/dri/renderD*")
	if err == nil && len(matches) > 0 {
		return matches[0]
	}
	return ""
}

func readFFmpegVersion(ctx context.Context, ffmpegPath string) string {
	tctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(tctx, ffmpegPath, "-version").Output()
	if err != nil {
		return "unknown"
	}
	line := strings.SplitN(string(out), "\n", 2)[0]
	return strings.TrimSpace(line)
}

func readList(ctx context.Context, ffmpegPath, flag string) string {
	tctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(tctx, ffmpegPath, "-hide_banner", flag).Output()
	if err != nil {
		return ""
	}
	return string(out)
}

func smokeTestEncoder(ctx context.Context, ffmpegPath string, cand candidateEncoder, pixFmt, vaapiDev string) bool {
	tctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	args := []string{"-hide_banner", "-loglevel", "error"}
	if cand.Backend == "vaapi" && vaapiDev != "" {
		args = append(args, "-vaapi_device", vaapiDev)
	} else if cand.Backend == "qsv" {
		if runtime.GOOS == "linux" && vaapiDev != "" {
			args = append(args,
				"-init_hw_device", "vaapi=va:"+vaapiDev,
				"-init_hw_device", "qsv=qs@va",
				"-filter_hw_device", "qs",
			)
		} else {
			args = append(args,
				"-init_hw_device", "qsv=qs:hw_any",
				"-filter_hw_device", "qs",
			)
		}
	}

	args = append(args,
		"-f", "lavfi",
		"-i", "color=c=black:s=256x144:r=25:d=0.2",
		"-frames:v", "5",
	)

	if cand.Backend == "vaapi" || cand.Backend == "qsv" {
		args = append(args, "-vf", "format="+pixFmt+",hwupload=extra_hw_frames=64")
	} else {
		args = append(args, "-pix_fmt", pixFmt)
	}

	args = append(args, "-c:v", cand.Name)
	if cand.Backend == "qsv" {
		args = append(args, "-async_depth", "4")
	}
	if (cand.Name == "hevc_nvenc" || cand.Name == "hevc_qsv") && pixFmt == "p010le" {
		args = append(args, "-profile:v", "main10")
	}
	args = append(args, "-f", "null", "-")

	cmd := exec.CommandContext(tctx, ffmpegPath, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	return cmd.Run() == nil
}
