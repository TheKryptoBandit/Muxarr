package planner

import (
	"strings"
	"testing"

	"github.com/muxarr/muxarr/internal/models"
)

func sampleCaps() models.HardwareCapabilities {
	return models.HardwareCapabilities{
		CPUCores:    8,
		VAAPIDevice: "/dev/dri/renderD128",
		HasSSIM:     true,
		HasVMAF:     true,
		Encoders: []models.EncoderCapability{
			{Name: "hevc_qsv", Codec: "hevc", Backend: "qsv", IsHW: true, Supports10Bit: true, Device: "/dev/dri/renderD128"},
			{Name: "av1_qsv", Codec: "av1", Backend: "qsv", IsHW: true, Supports10Bit: true, Device: "/dev/dri/renderD128"},
			{Name: "hevc_nvenc", Codec: "hevc", Backend: "nvenc", IsHW: true, Supports10Bit: true},
			{Name: "hevc_vaapi", Codec: "hevc", Backend: "vaapi", IsHW: true, Supports10Bit: true, Device: "/dev/dri/renderD128"},
			{Name: "libx265", Codec: "hevc", Backend: "cpu", IsHW: false, Supports10Bit: true},
			{Name: "libsvtav1", Codec: "av1", Backend: "cpu", IsHW: false, Supports10Bit: true},
		},
	}
}

func sampleProbeHDRMultiTrack() *models.ProbeResult {
	pv := models.ProbeStream{
		Index:          0,
		CodecType:      "video",
		CodecName:      "h264",
		BitDepth:       10,
		Width:          3840,
		Height:         2160,
		BitRate:        25000000,
		ColorPrimaries: "bt2020",
		ColorTransfer:  "smpte2084",
		ColorSpace:     "bt2020nc",
		IsHDR:          true,
		HDRFormat:      "HDR10",
	}
	return &models.ProbeResult{
		Container:     "mp4",
		DurationSec:   3600,
		SizeBytes:     12 * 1024 * 1024 * 1024,
		BitRate:       28000000,
		PrimaryVideo:  &pv,
		IsHDR:         true,
		ResolutionTag: "4K",
		Streams: []models.ProbeStream{
			pv,
			{Index: 1, CodecType: "audio", CodecName: "truehd", Channels: 8, Language: "eng", BitRate: 4000000},
			{Index: 2, CodecType: "audio", CodecName: "ac3", Channels: 6, Language: "fre", BitRate: 640000},
			{Index: 3, CodecType: "subtitle", CodecName: "subrip", Language: "eng"},
			{Index: 4, CodecType: "subtitle", CodecName: "hdmv_pgs_subtitle", Language: "spa"},
			{Index: 5, CodecType: "subtitle", CodecName: "subrip", Language: "fre", Forced: true},
			{Index: 6, CodecType: "video", CodecName: "mjpeg", AttachedPic: true},
		},
	}
}

func TestSinglePassHDRAndStreamCleanup(t *testing.T) {
	prof := models.Profile{
		Video: models.VideoRules{
			Enabled:           true,
			TargetCodec:       "hevc",
			BitDepth:          "10bit",
			HDRPolicy:         "preserve",
			QualityPreset:     "balanced",
			EncoderPreference: "auto_hw",
			SkipIfTargetCodec: true,
		},
		Audio: models.AudioRules{
			Enabled:               true,
			KeepLanguages:         []string{"eng", "und"},
			StripOtherLanguages:   true,
			TranscodeCodecs:       []string{"truehd", "dts"},
			TargetCodec:           "aac",
			BitratePerChannelKbps: 64,
			MaxChannels:           6,
			AddStereoCompatTrack:  true,
		},
		Subtitle: models.SubtitleRules{
			Enabled:             true,
			KeepLanguages:       []string{"eng"},
			StripOtherLanguages: true,
			KeepForced:          true,
		},
		Container: models.ContainerRules{
			Target:           "mkv",
			PreserveMetadata: true,
			PreserveChapters: true,
			StripCoverArt:    true,
		},
	}

	plan, err := Plan(sampleProbeHDRMultiTrack(), prof, sampleCaps())
	if err != nil {
		t.Fatalf("Plan error: %v", err)
	}

	if plan.Action != "transcode" {
		t.Fatalf("expected action=transcode, got %s", plan.Action)
	}
	if plan.Encoder != "hevc_nvenc" {
		t.Fatalf("expected auto_hw to prefer discrete hevc_nvenc over iGPU qsv, got %s", plan.Encoder)
	}
	if plan.TargetBitDepth != 10 {
		t.Fatalf("expected 10-bit output, got %d", plan.TargetBitDepth)
	}
	if !plan.PreserveHDR {
		t.Fatalf("expected PreserveHDR=true")
	}
	if plan.DroppedAudio != 1 {
		t.Fatalf("expected 1 dropped audio track (fre), got %d", plan.DroppedAudio)
	}
	// Kept eng TrueHD transcoded to AAC 5.1 + added Stereo Compat track = 2 output audio streams.
	if plan.KeptAudioCount != 2 {
		t.Fatalf("expected 2 kept audio streams (primary + stereo compat), got %d", plan.KeptAudioCount)
	}
	// Kept eng subrip + fre forced subrip; dropped spa PGS.
	if plan.KeptSubCount != 2 || plan.DroppedSubs != 1 {
		t.Fatalf("expected 2 kept subs and 1 dropped, got kept=%d dropped=%d", plan.KeptSubCount, plan.DroppedSubs)
	}

	cmd := plan.CommandPreview
	for _, want := range []string{"-c:v hevc_nvenc", "-profile:v main10", "-pix_fmt p010le", "-color_trc smpte2084", "-c:a:0 aac", "-ac:a:0 6", "-ac:a:1 2", "-map 0:0"} {
		if !strings.Contains(cmd, want) {
			t.Errorf("command missing %q: %s", want, cmd)
		}
	}
	if strings.Contains(cmd, "-map 0:6") {
		t.Errorf("cover art stream 0:6 should have been stripped: %s", cmd)
	}
}

func TestAutoHWEncoderPriority(t *testing.T) {
	all := sampleCaps()

	intelOnly := models.HardwareCapabilities{VAAPIDevice: "/dev/dri/renderD128"}
	for _, e := range all.Encoders {
		if e.Backend != "nvenc" {
			intelOnly.Encoders = append(intelOnly.Encoders, e)
		}
	}

	nvenc8bitOnly := models.HardwareCapabilities{Encoders: []models.EncoderCapability{
		{Name: "hevc_nvenc", Codec: "hevc", Backend: "nvenc", IsHW: true, Supports10Bit: false},
		{Name: "hevc_qsv", Codec: "hevc", Backend: "qsv", IsHW: true, Supports10Bit: true},
	}}

	cases := []struct {
		name      string
		caps      models.HardwareCapabilities
		pref      string
		want10Bit bool
		want      string
	}{
		{"hybrid laptop prefers discrete nvenc", all, "auto_hw", true, "hevc_nvenc"},
		{"intel-only host uses qsv", intelOnly, "auto_hw", true, "hevc_qsv"},
		{"10-bit need beats priority when nvenc is 8-bit only", nvenc8bitOnly, "auto_hw", true, "hevc_qsv"},
		{"8-bit request keeps nvenc first", nvenc8bitOnly, "auto_hw", false, "hevc_nvenc"},
		{"explicit preference wins", all, "qsv", true, "hevc_qsv"},
	}
	for _, tc := range cases {
		got := selectEncoder("hevc", tc.pref, tc.want10Bit, tc.caps)
		if got == nil || got.Name != tc.want {
			t.Errorf("%s: expected %s, got %+v", tc.name, tc.want, got)
		}
	}
}

func TestNeverStripLastAudioSafeguard(t *testing.T) {
	pv := models.ProbeStream{Index: 0, CodecType: "video", CodecName: "hevc", BitDepth: 10}
	probe := &models.ProbeResult{
		Container:    "mkv",
		DurationSec:  600,
		SizeBytes:    500 * 1024 * 1024,
		PrimaryVideo: &pv,
		Streams: []models.ProbeStream{
			pv,
			{Index: 1, CodecType: "audio", CodecName: "aac", Channels: 2, Language: "jpn"},
		},
	}
	prof := models.Profile{
		Video: models.VideoRules{Enabled: true, TargetCodec: "hevc", SkipIfTargetCodec: true},
		Audio: models.AudioRules{Enabled: true, KeepLanguages: []string{"eng"}, StripOtherLanguages: true, TargetCodec: "copy"},
		Container: models.ContainerRules{Target: "mkv", PreserveMetadata: true, PreserveChapters: true, StripCoverArt: true},
	}

	plan, err := Plan(probe, prof, sampleCaps())
	if err != nil {
		t.Fatalf("Plan error: %v", err)
	}
	if plan.KeptAudioCount != 1 {
		t.Fatalf("safeguard failed: expected 1 audio track retained, got %d", plan.KeptAudioCount)
	}
	if plan.Action != "noop" {
		t.Fatalf("expected noop when already HEVC MKV and sole audio track preserved, got %s", plan.Action)
	}
}

func TestDowngradeToRemuxOnly(t *testing.T) {
	prof := models.Profile{
		Video:     models.VideoRules{Enabled: true, TargetCodec: "hevc", SkipIfTargetCodec: true},
		Audio:     models.AudioRules{Enabled: true, KeepLanguages: []string{"eng"}, StripOtherLanguages: true, TargetCodec: "copy"},
		Container: models.ContainerRules{Target: "mkv", StripCoverArt: true},
	}
	remux, err := DowngradeToRemuxOnly(sampleProbeHDRMultiTrack(), prof, sampleCaps())
	if err != nil {
		t.Fatalf("DowngradeToRemuxOnly error: %v", err)
	}
	if remux.VideoTranscode || remux.Action != "remux" {
		t.Fatalf("expected remux-only plan, got action=%s videoTranscode=%v", remux.Action, remux.VideoTranscode)
	}
	if !strings.Contains(remux.CommandPreview, "-c:v copy") {
		t.Fatalf("expected -c:v copy in remux plan: %s", remux.CommandPreview)
	}
}

func TestMP4SubtitleCompatibility(t *testing.T) {
	pv := models.ProbeStream{Index: 0, CodecType: "video", CodecName: "hevc", BitDepth: 8}
	probe := &models.ProbeResult{
		Container:    "mkv",
		DurationSec:  600,
		PrimaryVideo: &pv,
		Streams: []models.ProbeStream{
			pv,
			{Index: 1, CodecType: "audio", CodecName: "aac", Channels: 2, Language: "eng"},
			{Index: 2, CodecType: "subtitle", CodecName: "subrip", Language: "eng"},
			{Index: 3, CodecType: "subtitle", CodecName: "hdmv_pgs_subtitle", Language: "eng", IsImageSubtitle: true},
		},
	}
	prof := models.Profile{
		Video:     models.VideoRules{Enabled: false, TargetCodec: "copy"},
		Container: models.ContainerRules{Target: "mp4", FastStart: true},
	}
	plan, err := Plan(probe, prof, sampleCaps())
	if err != nil {
		t.Fatalf("Plan error: %v", err)
	}
	if plan.KeptSubCount != 1 || plan.DroppedSubs != 1 {
		t.Fatalf("expected PGS dropped and subrip converted to mov_text; got kept=%d dropped=%d", plan.KeptSubCount, plan.DroppedSubs)
	}
	if !strings.Contains(plan.CommandPreview, "-c:s:0 mov_text") || !strings.Contains(plan.CommandPreview, "-movflags +faststart") {
		t.Fatalf("unexpected MP4 remux args: %s", plan.CommandPreview)
	}
}
