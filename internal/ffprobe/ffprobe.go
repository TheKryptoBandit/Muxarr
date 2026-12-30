package ffprobe

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/muxarr/muxarr/internal/models"
)

type rawProbe struct {
	Format   rawFormat    `json:"format"`
	Streams  []rawStream  `json:"streams"`
	Chapters []rawChapter `json:"chapters"`
}

type rawFormat struct {
	Filename   string            `json:"filename"`
	FormatName string            `json:"format_name"`
	Duration   string            `json:"duration"`
	Size       string            `json:"size"`
	BitRate    string            `json:"bit_rate"`
	Tags       map[string]string `json:"tags"`
}

type rawSideData struct {
	SideDataType string `json:"side_data_type"`
}

type rawStream struct {
	Index            int               `json:"index"`
	CodecType        string            `json:"codec_type"`
	CodecName        string            `json:"codec_name"`
	CodecLongName    string            `json:"codec_long_name"`
	Profile          string            `json:"profile"`
	PixFmt           string            `json:"pix_fmt"`
	BitsPerRawSample string            `json:"bits_per_raw_sample"`
	Width            int               `json:"width"`
	Height           int               `json:"height"`
	AvgFrameRate     string            `json:"avg_frame_rate"`
	RFrameRate       string            `json:"r_frame_rate"`
	BitRate          string            `json:"bit_rate"`
	Channels         int               `json:"channels"`
	ChannelLayout    string            `json:"channel_layout"`
	SampleRate       string            `json:"sample_rate"`
	ColorSpace       string            `json:"color_space"`
	ColorTransfer    string            `json:"color_transfer"`
	ColorPrimaries   string            `json:"color_primaries"`
	ColorRange       string            `json:"color_range"`
	Disposition      map[string]int    `json:"disposition"`
	Tags             map[string]string `json:"tags"`
	SideDataList     []rawSideData     `json:"side_data_list"`
}

type rawChapter struct {
	ID int64 `json:"id"`
}

var imageSubtitleCodecs = map[string]bool{
	"hdmv_pgs_subtitle": true,
	"pgssub":            true,
	"dvd_subtitle":      true,
	"dvdsub":            true,
	"dvb_subtitle":      true,
	"dvbsub":            true,
	"xsub":              true,
}

// Probe executes ffprobe against a media file and returns normalized metadata.
func Probe(ctx context.Context, ffprobePath, filePath string) (*models.ProbeResult, error) {
	if ffprobePath == "" {
		ffprobePath = "ffprobe"
	}
	probeCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()

	cmd := exec.CommandContext(probeCtx, ffprobePath,
		"-v", "quiet",
		"-print_format", "json",
		"-show_format",
		"-show_streams",
		"-show_chapters",
		filePath,
	)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("ffprobe failed for %s: %w (%s)", filePath, err, strings.TrimSpace(stderr.String()))
	}

	return ParseJSON(stdout.Bytes(), filePath)
}

// ParseJSON parses raw ffprobe JSON output into a ProbeResult (exposed for testing).
func ParseJSON(data []byte, filePath string) (*models.ProbeResult, error) {
	var raw rawProbe
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parse ffprobe json: %w", err)
	}

	dur, _ := strconv.ParseFloat(raw.Format.Duration, 64)
	size, _ := strconv.ParseInt(raw.Format.Size, 10, 64)
	bitrate, _ := strconv.ParseInt(raw.Format.BitRate, 10, 64)

	ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(filePath)), ".")
	container := normalizeContainer(ext, raw.Format.FormatName)

	res := &models.ProbeResult{
		FilePath:     filePath,
		Container:    container,
		FormatName:   raw.Format.FormatName,
		DurationSec:  dur,
		SizeBytes:    size,
		BitRate:      bitrate,
		ChapterCount: len(raw.Chapters),
		Streams:      make([]models.ProbeStream, 0, len(raw.Streams)),
	}

	for _, s := range raw.Streams {
		ps := models.ProbeStream{
			Index:          s.Index,
			CodecType:      strings.ToLower(s.CodecType),
			CodecName:      strings.ToLower(s.CodecName),
			CodecLongName:  s.CodecLongName,
			Profile:        s.Profile,
			PixFmt:         strings.ToLower(s.PixFmt),
			Width:          s.Width,
			Height:         s.Height,
			Channels:       s.Channels,
			ChannelLayout:  s.ChannelLayout,
			ColorSpace:     strings.ToLower(s.ColorSpace),
			ColorTransfer:  strings.ToLower(s.ColorTransfer),
			ColorPrimaries: strings.ToLower(s.ColorPrimaries),
			ColorRange:     strings.ToLower(s.ColorRange),
			Default:        s.Disposition["default"] == 1,
			Forced:         s.Disposition["forced"] == 1,
			AttachedPic:    s.Disposition["attached_pic"] == 1,
		}

		if s.AvgFrameRate != "" && s.AvgFrameRate != "0/0" {
			ps.FrameRate = s.AvgFrameRate
		} else {
			ps.FrameRate = s.RFrameRate
		}

		ps.BitRate = parseStreamBitrate(s)
		if sr, err := strconv.Atoi(s.SampleRate); err == nil {
			ps.SampleRate = sr
		}
		ps.Language = normalizeLang(tagCI(s.Tags, "language"))
		ps.Title = tagCI(s.Tags, "title")

		if ps.CodecType == "video" && !ps.AttachedPic {
			ps.BitDepth = detectBitDepth(s.BitsPerRawSample, ps.PixFmt, ps.Profile)
			ps.IsHDR, ps.HDRFormat = detectHDR(ps, s.SideDataList)
			if res.PrimaryVideo == nil {
				cp := ps
				res.PrimaryVideo = &cp
				res.IsHDR = ps.IsHDR
				res.ResolutionTag = resolutionTag(ps.Width, ps.Height)
			}
		}

		if ps.CodecType == "subtitle" {
			ps.IsImageSubtitle = imageSubtitleCodecs[ps.CodecName]
		}

		res.Streams = append(res.Streams, ps)
	}

	return res, nil
}

func normalizeContainer(ext, formatName string) string {
	switch ext {
	case "mkv", "mka", "mks":
		return "mkv"
	case "mp4", "m4v":
		return "mp4"
	case "avi":
		return "avi"
	case "mov":
		return "mov"
	case "ts", "m2ts":
		return "ts"
	case "webm":
		return "webm"
	}
	fn := strings.ToLower(formatName)
	switch {
	case strings.Contains(fn, "matroska"):
		return "mkv"
	case strings.Contains(fn, "mp4") || strings.Contains(fn, "mov"):
		return "mp4"
	case strings.Contains(fn, "avi"):
		return "avi"
	default:
		if ext != "" {
			return ext
		}
		return fn
	}
}

func parseStreamBitrate(s rawStream) int64 {
	if s.BitRate != "" {
		if v, err := strconv.ParseInt(s.BitRate, 10, 64); err == nil && v > 0 {
			return v
		}
	}
	for _, k := range []string{"BPS", "BPS-eng", "bps"} {
		if val := tagCI(s.Tags, k); val != "" {
			if v, err := strconv.ParseInt(val, 10, 64); err == nil && v > 0 {
				return v
			}
		}
	}
	return 0
}

func tagCI(tags map[string]string, key string) string {
	if len(tags) == 0 {
		return ""
	}
	if v, ok := tags[key]; ok {
		return strings.TrimSpace(v)
	}
	lower := strings.ToLower(key)
	for k, v := range tags {
		if strings.ToLower(k) == lower {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func normalizeLang(lang string) string {
	l := strings.ToLower(strings.TrimSpace(lang))
	if l == "" {
		return "und"
	}
	// Map common 2-letter ISO-639-1 codes to 3-letter ISO-639-2 codes.
	iso2to3 := map[string]string{
		"en": "eng", "es": "spa", "fr": "fre", "de": "ger", "it": "ita",
		"pt": "por", "ja": "jpn", "ko": "kor", "zh": "chi", "ru": "rus",
		"nl": "dut", "pl": "pol", "sv": "swe", "no": "nor", "da": "dan",
		"fi": "fin", "ar": "ara", "hi": "hin", "tr": "tur", "uk": "ukr",
	}
	if mapped, ok := iso2to3[l]; ok {
		return mapped
	}
	if l == "deu" {
		return "ger"
	}
	if l == "fra" {
		return "fre"
	}
	if l == "zho" {
		return "chi"
	}
	if l == "nld" {
		return "dut"
	}
	return l
}

func detectBitDepth(rawBits, pixFmt, profile string) int {
	if v, err := strconv.Atoi(rawBits); err == nil && v >= 8 {
		return v
	}
	switch {
	case strings.Contains(pixFmt, "12le") || strings.Contains(pixFmt, "12be") || strings.Contains(pixFmt, "p12"):
		return 12
	case strings.Contains(pixFmt, "10le") || strings.Contains(pixFmt, "10be") || strings.Contains(pixFmt, "p010") || strings.Contains(pixFmt, "p10"):
		return 10
	case strings.Contains(strings.ToLower(profile), "main 10") || strings.Contains(strings.ToLower(profile), "high 10"):
		return 10
	default:
		return 8
	}
}

func detectHDR(ps models.ProbeStream, sideData []rawSideData) (bool, string) {
	hasDV := false
	hasMastering := false
	for _, sd := range sideData {
		t := strings.ToLower(sd.SideDataType)
		if strings.Contains(t, "dovi") || strings.Contains(t, "dolby vision") {
			hasDV = true
		}
		if strings.Contains(t, "mastering display") || strings.Contains(t, "content light level") {
			hasMastering = true
		}
	}
	if hasDV {
		return true, "DolbyVision"
	}
	if ps.ColorTransfer == "smpte2084" {
		return true, "HDR10"
	}
	if ps.ColorTransfer == "arib-std-b67" {
		return true, "HLG"
	}
	if ps.ColorPrimaries == "bt2020" && (hasMastering || ps.BitDepth >= 10) {
		return true, "HDR10"
	}
	return false, ""
}

func resolutionTag(w, h int) string {
	maxDim := w
	if h > maxDim {
		maxDim = h
	}
	switch {
	case w >= 3200 || h >= 1800:
		return "4K"
	case w >= 2200 || h >= 1300:
		return "1440p"
	case w >= 1600 || h >= 900:
		return "1080p"
	case w >= 1100 || h >= 640:
		return "720p"
	case maxDim > 0:
		return "SD"
	default:
		return "Unknown"
	}
}
