package planner

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"runtime"
	"strings"

	"github.com/muxarr/muxarr/internal/models"
)

// ComputeRuleHash creates a deterministic hash of a Profile's optimization rules
// so the incremental scanner only re-evaluates files when rules actually change.
func ComputeRuleHash(p models.Profile) string {
	payload := struct {
		Video     models.VideoRules     `json:"video"`
		Audio     models.AudioRules     `json:"audio"`
		Subtitle  models.SubtitleRules  `json:"subtitle"`
		Container models.ContainerRules `json:"container"`
		DryRun    bool                  `json:"dry_run"`
	}{
		Video:     p.Video,
		Audio:     p.Audio,
		Subtitle:  p.Subtitle,
		Container: p.Container,
		DryRun:    p.Safety.DryRun,
	}
	b, _ := json.Marshal(payload)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:8])
}

// Plan builds a complete single-pass FFmpeg ExecutionPlan for a probed media file.
func Plan(probe *models.ProbeResult, profile models.Profile, caps models.HardwareCapabilities) (*models.ExecutionPlan, error) {
	if probe == nil || probe.PrimaryVideo == nil {
		return nil, fmt.Errorf("file has no primary video stream")
	}

	plan := &models.ExecutionPlan{
		Action: "noop",
	}

	// 1. Resolve target container & extension.
	targetContainer := resolveContainer(probe.Container, profile.Container.Target)
	plan.TargetContainer = targetContainer
	plan.TargetExtension = "." + targetContainer
	containerChanged := targetContainer != probe.Container

	// 2. Decide video transcode vs stream copy.
	v := probe.PrimaryVideo
	needsVideoEncode, videoReason := shouldTranscodeVideo(probe, v, profile.Video)
	var videoSkipReason string
	if !needsVideoEncode && videoReason != "" {
		videoSkipReason = videoReason
	}

	var chosenEnc *models.EncoderCapability
	if needsVideoEncode {
		want10Bit := v.IsHDR || strings.EqualFold(profile.Video.BitDepth, "10bit") || (strings.EqualFold(profile.Video.BitDepth, "preserve") && v.BitDepth >= 10)
		chosenEnc = selectEncoder(profile.Video.TargetCodec, profile.Video.EncoderPreference, want10Bit, caps)
		if chosenEnc == nil {
			return nil, fmt.Errorf("no available encoder for target codec %q", profile.Video.TargetCodec)
		}
		plan.VideoTranscode = true
		plan.Encoder = chosenEnc.Name
		plan.Backend = chosenEnc.Backend
		plan.IsHWAccel = chosenEnc.IsHW
		plan.TargetCodec = chosenEnc.Codec
		plan.TargetBitDepth = resolveBitDepth(v, profile.Video.BitDepth, chosenEnc.Supports10Bit)
		plan.QualityValue = resolveQuality(chosenEnc, profile.Video)
		plan.PreserveHDR = v.IsHDR && profile.Video.HDRPolicy == "preserve"
		plan.Reasons = append(plan.Reasons, fmt.Sprintf("%s -> %s (%s %d-bit, q=%d)",
			videoReason, chosenEnc.Codec, chosenEnc.Name, plan.TargetBitDepth, plan.QualityValue))
	} else {
		plan.VideoTranscode = false
		plan.Backend = "copy"
		plan.TargetCodec = v.CodecName
		plan.TargetBitDepth = v.BitDepth
	}

	// 3. Map video stream (automatically stripping MJPEG cover art if configured).
	attachedPicCount := 0
	for _, s := range probe.Streams {
		if s.CodecType == "video" && s.AttachedPic {
			attachedPicCount++
		}
	}
	plan.MapArgs = append(plan.MapArgs, fmt.Sprintf("-map 0:%d", v.Index))
	coverArtStripped := profile.Container.StripCoverArt && attachedPicCount > 0
	if !profile.Container.StripCoverArt && attachedPicCount > 0 {
		for _, s := range probe.Streams {
			if s.CodecType == "video" && s.AttachedPic {
				plan.MapArgs = append(plan.MapArgs, fmt.Sprintf("-map 0:%d", s.Index))
			}
		}
	}
	if coverArtStripped {
		plan.Reasons = append(plan.Reasons, fmt.Sprintf("Strip %d attached cover-art stream(s)", attachedPicCount))
	}

	// 4. Build video encoder flags.
	if plan.VideoTranscode && chosenEnc != nil {
		buildVideoArgs(plan, chosenEnc, v, caps)
	} else {
		plan.VideoArgs = []string{"-c:v", "copy"}
	}

	// 5. Audio stream filtering & single-pass transcoding.
	audioChanged := buildAudioPlan(plan, probe, profile.Audio, targetContainer)

	// 6. Subtitle stream filtering & container compatibility.
	subsChanged := buildSubtitlePlan(plan, probe, profile.Subtitle, targetContainer)

	// 7. Container, chapters, metadata & muxing safety flags.
	if containerChanged {
		plan.Reasons = append(plan.Reasons, fmt.Sprintf("Remux container %s -> %s", probe.Container, targetContainer))
	}
	if profile.Container.PreserveMetadata {
		plan.OutputArgs = append(plan.OutputArgs, "-map_metadata", "0")
	} else {
		plan.OutputArgs = append(plan.OutputArgs, "-map_metadata", "-1")
	}
	if profile.Container.PreserveChapters {
		plan.OutputArgs = append(plan.OutputArgs, "-map_chapters", "0")
	} else {
		plan.OutputArgs = append(plan.OutputArgs, "-map_chapters", "-1")
	}
	plan.OutputArgs = append(plan.OutputArgs, "-max_muxing_queue_size", "4096")
	if targetContainer == "mp4" && profile.Container.FastStart {
		plan.OutputArgs = append(plan.OutputArgs, "-movflags", "+faststart")
	}

	// 8. Determine overall action.
	switch {
	case plan.VideoTranscode:
		plan.Action = "transcode"
	case audioChanged || subsChanged || containerChanged || coverArtStripped:
		plan.Action = "remux"
	default:
		plan.Action = "noop"
		if videoSkipReason != "" {
			plan.Reasons = []string{videoSkipReason}
		} else {
			plan.Reasons = []string{"Already meets profile criteria"}
		}
	}

	plan.CommandPreview = strings.Join(BuildFullArgs(plan, "<input>", "<output>", 0), " ")
	return plan, nil
}

// DowngradeToRemuxOnly converts a transcode plan into a fast stream-copy remux plan
// when pre-encode sample testing shows video re-encoding won't save enough space,
// while preserving any needed audio/subtitle/container cleanup.
func DowngradeToRemuxOnly(probe *models.ProbeResult, profile models.Profile, caps models.HardwareCapabilities) (*models.ExecutionPlan, error) {
	copyProfile := profile
	copyProfile.Video.Enabled = false
	copyProfile.Video.TargetCodec = "copy"
	return Plan(probe, copyProfile, caps)
}

// BuildFullArgs assembles the complete argument slice for exec.Command("ffmpeg", args...).
func BuildFullArgs(plan *models.ExecutionPlan, inputPath, outputPath string, qualityOverride int) []string {
	args := []string{"-hide_banner", "-nostdin", "-y"}
	args = append(args, plan.InputArgs...)
	args = append(args, "-i", inputPath)

	for _, m := range plan.MapArgs {
		args = append(args, strings.Fields(m)...)
	}

	if plan.FilterVideo != "" {
		args = append(args, "-vf", plan.FilterVideo)
	}

	videoArgs := applyQualityOverride(plan.VideoArgs, plan.Backend, qualityOverride)
	args = append(args, videoArgs...)
	args = append(args, plan.AudioArgs...)
	args = append(args, plan.SubtitleArgs...)
	args = append(args, plan.OutputArgs...)
	args = append(args, outputPath)
	return args
}

// BuildSampleArgs builds fast video-only FFmpeg arguments for a sample segment.
func BuildSampleArgs(plan *models.ExecutionPlan, inputPath, outputPath string, startSec, durationSec float64, primaryVideoIdx, qualityOverride int) []string {
	args := []string{"-hide_banner", "-nostdin", "-y"}
	args = append(args, plan.InputArgs...)
	args = append(args,
		"-ss", fmt.Sprintf("%.3f", startSec),
		"-t", fmt.Sprintf("%.3f", durationSec),
		"-i", inputPath,
		"-map", fmt.Sprintf("0:%d", primaryVideoIdx),
		"-an", "-sn", "-dn",
	)
	if plan.FilterVideo != "" {
		args = append(args, "-vf", plan.FilterVideo)
	}
	videoArgs := applyQualityOverride(plan.VideoArgs, plan.Backend, qualityOverride)
	args = append(args, videoArgs...)
	args = append(args, "-max_muxing_queue_size", "4096", outputPath)
	return args
}

func applyQualityOverride(videoArgs []string, backend string, q int) []string {
	if q <= 0 {
		return append([]string(nil), videoArgs...)
	}
	out := append([]string(nil), videoArgs...)
	qStr := fmt.Sprintf("%d", q)
	for i := 0; i < len(out)-1; i++ {
		switch out[i] {
		case "-crf", "-cq", "-global_quality", "-qp", "-qp_i", "-qp_p":
			out[i+1] = qStr
		}
	}
	_ = backend
	return out
}

func resolveContainer(current, target string) string {
	t := strings.ToLower(strings.TrimSpace(target))
	switch t {
	case "mkv", "mp4":
		return t
	default:
		if current == "" {
			return "mkv"
		}
		return current
	}
}

func shouldTranscodeVideo(probe *models.ProbeResult, v *models.ProbeStream, rules models.VideoRules) (bool, string) {
	if !rules.Enabled || rules.TargetCodec == "" || rules.TargetCodec == "copy" {
		return false, "Video transcoding disabled in profile (stream copy)"
	}
	if rules.MinFileSizeMB > 0 && probe.SizeBytes > 0 && probe.SizeBytes < int64(rules.MinFileSizeMB)*1024*1024 {
		return false, fmt.Sprintf("File size (%.1f MB) below minimum (%d MB)", float64(probe.SizeBytes)/(1024*1024), rules.MinFileSizeMB)
	}
	if v.IsHDR && (rules.HDRPolicy == "skip_hdr" || rules.HDRPolicy == "sdr_only") {
		return false, fmt.Sprintf("HDR video (%s) skipped by profile HDR policy", v.HDRFormat)
	}

	target := normalizeCodec(rules.TargetCodec)
	current := normalizeCodec(v.CodecName)
	vBitrateKbps := effectiveVideoBitrateKbps(probe, v)

	// Already in target codec (or AV1 when targeting HEVC — don't downgrade AV1 back to HEVC).
	if current == target || (target == "hevc" && current == "av1") {
		if rules.SkipIfTargetCodec {
			if rules.MaxTargetBitrateKbps > 0 {
				if vBitrateKbps > float64(rules.MaxTargetBitrateKbps) {
					return true, fmt.Sprintf("Video %s exceeds max bitrate (%.1f > %.1f Mbps)", current, vBitrateKbps/1000.0, float64(rules.MaxTargetBitrateKbps)/1000.0)
				}
				return false, fmt.Sprintf("Already %s at %.1f Mbps (within %.1f Mbps ceiling)", current, vBitrateKbps/1000.0, float64(rules.MaxTargetBitrateKbps)/1000.0)
			}
			return false, fmt.Sprintf("Already %s (%.1f Mbps) and Skip Target Codec is enabled with no max bitrate", current, vBitrateKbps/1000.0)
		}
		return true, fmt.Sprintf("Re-encode %s (%.1f Mbps)", current, vBitrateKbps/1000.0)
	}

	return true, fmt.Sprintf("Transcode video %s", current)
}

func effectiveVideoBitrateKbps(probe *models.ProbeResult, v *models.ProbeStream) float64 {
	if v.BitRate > 0 {
		return float64(v.BitRate) / 1000.0
	}
	if probe.BitRate > 0 {
		return float64(probe.BitRate) * 0.85 / 1000.0
	}
	if probe.DurationSec > 0 && probe.SizeBytes > 0 {
		return (float64(probe.SizeBytes) * 8.0 / probe.DurationSec) * 0.85 / 1000.0
	}
	return 0
}

func normalizeCodec(c string) string {
	switch strings.ToLower(strings.TrimSpace(c)) {
	case "h265", "hevc", "x265", "libx265":
		return "hevc"
	case "av1", "av01", "libsvtav1":
		return "av1"
	case "h264", "avc", "x264", "libx264":
		return "h264"
	default:
		return strings.ToLower(strings.TrimSpace(c))
	}
}

func selectEncoder(targetCodec, pref string, want10Bit bool, caps models.HardwareCapabilities) *models.EncoderCapability {
	target := normalizeCodec(targetCodec)
	pref = strings.ToLower(strings.TrimSpace(pref))

	var matching []models.EncoderCapability
	for _, e := range caps.Encoders {
		if e.Codec == target {
			matching = append(matching, e)
		}
	}
	if len(matching) == 0 {
		// Synthetic fallback for server-side preview when no worker caps are supplied yet.
		if len(caps.Encoders) == 0 {
			switch target {
			case "av1":
				return &models.EncoderCapability{Name: "libsvtav1", Codec: "av1", Backend: "cpu", IsHW: false, Supports10Bit: true}
			default:
				return &models.EncoderCapability{Name: "libx265", Codec: "hevc", Backend: "cpu", IsHW: false, Supports10Bit: true}
			}
		}
		return nil
	}

	// Exact preferred backend match.
	if pref != "" && pref != "auto_hw" {
		for i := range matching {
			if matching[i].Backend == pref {
				return &matching[i]
			}
		}
	}

	// Auto HW priority order: NVENC -> AMF -> QSV -> VAAPI -> CPU.
	// NVENC/AMF are almost always discrete GPUs, so they win over an Intel iGPU on hybrid
	// laptops/desktops (in real tests, iGPU QSV produced larger-than-source 4K output where
	// NVENC saved ~66%). Intel-only hosts (NAS, Unraid, Arc) still get QSV/VAAPI automatically.
	// When 10-bit / HDR is desired, prefer 10-bit-capable hardware encoders first.
	priority := []string{"nvenc", "amf", "qsv", "vaapi", "cpu"}
	if want10Bit {
		for _, b := range priority {
			for i := range matching {
				if matching[i].Backend == b && matching[i].Supports10Bit {
					return &matching[i]
				}
			}
		}
	}
	for _, b := range priority {
		for i := range matching {
			if matching[i].Backend == b {
				return &matching[i]
			}
		}
	}
	return &matching[0]
}

func resolveBitDepth(v *models.ProbeStream, policy string, supports10Bit bool) int {
	if !supports10Bit {
		return 8
	}
	if v.IsHDR {
		return 10
	}
	switch strings.ToLower(policy) {
	case "8bit":
		return 8
	case "preserve":
		if v.BitDepth >= 10 {
			return 10
		}
		return 8
	default: // "10bit"
		return 10
	}
}

func resolveQuality(enc *models.EncoderCapability, rules models.VideoRules) int {
	if rules.QualityPreset == "custom" && rules.CustomQuality > 0 {
		return rules.CustomQuality
	}
	preset := strings.ToLower(rules.QualityPreset)
	if preset == "" {
		preset = "balanced"
	}

	switch enc.Name {
	case "libx265":
		switch preset {
		case "high_quality":
			return 20
		case "compact":
			return 26
		default:
			return 23
		}
	case "libsvtav1":
		switch preset {
		case "high_quality":
			return 26
		case "compact":
			return 35
		default:
			return 30
		}
	case "hevc_nvenc":
		switch preset {
		case "high_quality":
			return 22
		case "compact":
			return 29
		default:
			return 25
		}
	case "av1_nvenc":
		switch preset {
		case "high_quality":
			return 24
		case "compact":
			return 33
		default:
			return 28
		}
	case "hevc_qsv", "hevc_vaapi", "hevc_amf":
		switch preset {
		case "high_quality":
			return 20
		case "compact":
			return 27
		default:
			return 23
		}
	case "av1_qsv", "av1_vaapi", "av1_amf":
		switch preset {
		case "high_quality":
			return 22
		case "compact":
			return 32
		default:
			return 27
		}
	default:
		return 23
	}
}

func buildVideoArgs(plan *models.ExecutionPlan, enc *models.EncoderCapability, v *models.ProbeStream, caps models.HardwareCapabilities) {
	q := fmt.Sprintf("%d", plan.QualityValue)
	is10 := plan.TargetBitDepth >= 10

	switch enc.Backend {
	case "vaapi":
		dev := enc.Device
		if dev == "" {
			dev = caps.VAAPIDevice
		}
		if dev == "" {
			dev = "/dev/dri/renderD128"
		}
		plan.InputArgs = append(plan.InputArgs, "-vaapi_device", dev)
		pix := "nv12"
		if is10 {
			pix = "p010le"
		}
		plan.FilterVideo = fmt.Sprintf("format=%s,hwupload=extra_hw_frames=64", pix)
		plan.VideoArgs = append(plan.VideoArgs, "-c:v", enc.Name, "-qp", q)

	case "qsv":
		targetOS := caps.OS
		if targetOS == "" {
			if enc.Device != "" || caps.VAAPIDevice != "" {
				targetOS = "linux"
			} else {
				targetOS = runtime.GOOS
			}
		}
		dev := enc.Device
		if dev == "" {
			dev = caps.VAAPIDevice
		}
		if targetOS == "linux" && dev != "" {
			plan.InputArgs = append(plan.InputArgs,
				"-init_hw_device", "vaapi=va:"+dev,
				"-init_hw_device", "qsv=qs@va",
				"-filter_hw_device", "qs",
			)
		} else {
			plan.InputArgs = append(plan.InputArgs,
				"-init_hw_device", "qsv=qs:hw_any",
				"-filter_hw_device", "qs",
			)
		}
		if canQSVHWDecode(v) {
			plan.InputArgs = append(plan.InputArgs, "-hwaccel", "qsv", "-hwaccel_device", "qs")
		}
		pix := "nv12"
		if is10 {
			pix = "p010le"
		}
		plan.FilterVideo = fmt.Sprintf("format=%s,hwupload=extra_hw_frames=64", pix)
		plan.VideoArgs = append(plan.VideoArgs,
			"-c:v", enc.Name,
			"-preset", "medium",
			"-global_quality", q,
			"-async_depth", "4",
		)
		if enc.Name == "hevc_qsv" && is10 {
			plan.VideoArgs = append(plan.VideoArgs, "-profile:v", "main10")
		}

	case "nvenc":
		pix := "yuv420p"
		if is10 {
			pix = "p010le"
		}
		plan.VideoArgs = append(plan.VideoArgs,
			"-c:v", enc.Name,
			"-preset", "p4",
			"-rc", "vbr",
			"-cq", q,
			"-b:v", "0",
			"-pix_fmt", pix,
		)
		if enc.Name == "hevc_nvenc" && is10 {
			plan.VideoArgs = append(plan.VideoArgs, "-profile:v", "main10")
		}

	case "amf":
		pix := "nv12"
		if is10 {
			pix = "p010le"
		}
		plan.VideoArgs = append(plan.VideoArgs,
			"-c:v", enc.Name,
			"-rc", "cqp",
			"-qp_i", q,
			"-qp_p", q,
			"-quality", "balanced",
			"-pix_fmt", pix,
		)

	default: // CPU software
		pix := "yuv420p"
		if is10 {
			pix = "yuv420p10le"
		}
		switch enc.Name {
		case "libx265":
			plan.VideoArgs = append(plan.VideoArgs,
				"-c:v", "libx265",
				"-preset", "medium",
				"-crf", q,
				"-pix_fmt", pix,
			)
			if plan.PreserveHDR && v.ColorTransfer == "smpte2084" {
				plan.VideoArgs = append(plan.VideoArgs,
					"-x265-params", "hdr-opt=1:repeat-headers=1:colorprim=bt2020:transfer=smpte2084:colormatrix=bt2020nc",
				)
			}
		case "libsvtav1":
			plan.VideoArgs = append(plan.VideoArgs,
				"-c:v", "libsvtav1",
				"-preset", "6",
				"-crf", q,
				"-pix_fmt", pix,
			)
		default:
			plan.VideoArgs = append(plan.VideoArgs,
				"-c:v", enc.Name,
				"-preset", "medium",
				"-crf", q,
				"-pix_fmt", pix,
			)
		}
	}

	// Preserve HDR color signaling metadata at the container/muxer level.
	if plan.PreserveHDR {
		if v.ColorPrimaries != "" && v.ColorPrimaries != "unknown" {
			plan.VideoArgs = append(plan.VideoArgs, "-color_primaries", v.ColorPrimaries)
		}
		if v.ColorTransfer != "" && v.ColorTransfer != "unknown" {
			plan.VideoArgs = append(plan.VideoArgs, "-color_trc", v.ColorTransfer)
		}
		if v.ColorSpace != "" && v.ColorSpace != "unknown" {
			plan.VideoArgs = append(plan.VideoArgs, "-colorspace", v.ColorSpace)
		}
	}

	// Tag hvc1 for Apple/browser compatibility when outputting HEVC into MP4.
	if enc.Codec == "hevc" && plan.TargetContainer == "mp4" {
		plan.VideoArgs = append(plan.VideoArgs, "-tag:v", "hvc1")
	}
}

func buildAudioPlan(plan *models.ExecutionPlan, probe *models.ProbeResult, rules models.AudioRules, targetContainer string) bool {
	var allAudio []models.ProbeStream
	for _, s := range probe.Streams {
		if s.CodecType == "audio" {
			allAudio = append(allAudio, s)
		}
	}
	if len(allAudio) == 0 {
		return false
	}

	changed := false
	keepSet := toLowerSet(rules.KeepLanguages)
	transcodeSet := toLowerSet(rules.TranscodeCodecs)

	var kept []models.ProbeStream
	if rules.Enabled && rules.StripOtherLanguages && len(keepSet) > 0 {
		for _, a := range allAudio {
			if keepSet[a.Language] {
				kept = append(kept, a)
			}
		}
		// Safeguard: NEVER strip all audio tracks from a file that has audio.
		if len(kept) == 0 {
			kept = append(kept, allAudio[0])
		}
		if len(kept) < len(allAudio) {
			changed = true
			plan.DroppedAudio = len(allAudio) - len(kept)
			plan.Reasons = append(plan.Reasons, fmt.Sprintf("Strip %d non-preferred audio track(s)", plan.DroppedAudio))
		}
	} else {
		kept = allAudio
	}

	hasStereo := false
	for _, a := range kept {
		if a.Channels > 0 && a.Channels <= 2 {
			hasStereo = true
			break
		}
	}

	outIdx := 0
	var estAudioBitsPerSec float64
	for _, a := range kept {
		plan.MapArgs = append(plan.MapArgs, fmt.Sprintf("-map 0:%d", a.Index))

		shouldEncode := false
		if rules.Enabled && rules.TargetCodec != "" && rules.TargetCodec != "copy" {
			if len(transcodeSet) == 0 {
				if normalizeAudioCodec(a.CodecName) != normalizeAudioCodec(rules.TargetCodec) {
					shouldEncode = true
				}
			} else if matchesAudioCodec(a.CodecName, transcodeSet) {
				shouldEncode = true
			}
			if rules.MaxChannels > 0 && a.Channels > rules.MaxChannels {
				shouldEncode = true
			}
		}
		// MP4 container cannot mux raw PCM or TrueHD cleanly.
		if targetContainer == "mp4" && isMP4IncompatibleAudio(a.CodecName) {
			shouldEncode = true
		}

		if shouldEncode {
			changed = true
			codec := rules.TargetCodec
			if codec == "" || codec == "copy" {
				codec = "aac"
			}
			ffmpegAudioCodec := mapAudioEncoder(codec)
			ch := a.Channels
			if ch <= 0 {
				ch = 2
			}
			if rules.MaxChannels > 0 && ch > rules.MaxChannels {
				ch = rules.MaxChannels
			}
			bpc := rules.BitratePerChannelKbps
			if bpc <= 0 {
				bpc = 64
			}
			kbps := ch * bpc
			if kbps < 96 {
				kbps = 96
			}
			if kbps > 640 {
				kbps = 640
			}

			plan.AudioArgs = append(plan.AudioArgs,
				fmt.Sprintf("-c:a:%d", outIdx), ffmpegAudioCodec,
				fmt.Sprintf("-b:a:%d", outIdx), fmt.Sprintf("%dk", kbps),
			)
			if rules.MaxChannels > 0 && a.Channels > rules.MaxChannels {
				plan.AudioArgs = append(plan.AudioArgs, fmt.Sprintf("-ac:a:%d", outIdx), fmt.Sprintf("%d", ch))
			}
			plan.Reasons = append(plan.Reasons, fmt.Sprintf("Transcode audio #%d (%s -> %s %dk)", a.Index, a.CodecName, codec, kbps))
			estAudioBitsPerSec += float64(kbps * 1000)
		} else {
			plan.AudioArgs = append(plan.AudioArgs, fmt.Sprintf("-c:a:%d", outIdx), "copy")
			if a.BitRate > 0 {
				estAudioBitsPerSec += float64(a.BitRate)
			} else {
				estAudioBitsPerSec += 256000
			}
		}
		outIdx++
	}

	// Optional stereo compatibility track added in the same single pass.
	if rules.Enabled && rules.AddStereoCompatTrack && !hasStereo && len(kept) > 0 && kept[0].Channels > 2 {
		changed = true
		primary := kept[0]
		plan.MapArgs = append(plan.MapArgs, fmt.Sprintf("-map 0:%d", primary.Index))
		plan.AudioArgs = append(plan.AudioArgs,
			fmt.Sprintf("-c:a:%d", outIdx), "aac",
			fmt.Sprintf("-ac:a:%d", outIdx), "2",
			fmt.Sprintf("-b:a:%d", outIdx), "160k",
			fmt.Sprintf("-metadata:s:a:%d", outIdx), "title=Stereo Compatibility",
			fmt.Sprintf("-disposition:a:%d", outIdx), "0",
		)
		plan.Reasons = append(plan.Reasons, "Add AAC 2.0 compatibility audio track")
		estAudioBitsPerSec += 160000
		outIdx++
	}

	plan.KeptAudioCount = outIdx
	if probe.DurationSec > 0 {
		plan.EstimatedAudioB = int64((estAudioBitsPerSec / 8.0) * probe.DurationSec)
	}
	return changed
}

func buildSubtitlePlan(plan *models.ExecutionPlan, probe *models.ProbeResult, rules models.SubtitleRules, targetContainer string) bool {
	var allSubs []models.ProbeStream
	for _, s := range probe.Streams {
		if s.CodecType == "subtitle" {
			allSubs = append(allSubs, s)
		}
	}
	if len(allSubs) == 0 {
		return false
	}

	changed := false
	keepSet := toLowerSet(rules.KeepLanguages)

	var kept []models.ProbeStream
	for _, s := range allSubs {
		// MP4 cannot hold image-based subtitles (PGS/VobSub/DVB).
		if targetContainer == "mp4" && s.IsImageSubtitle {
			changed = true
			continue
		}
		if rules.Enabled && rules.DropImageSubtitles && s.IsImageSubtitle {
			changed = true
			continue
		}
		if rules.Enabled && rules.StripOtherLanguages && len(keepSet) > 0 {
			if keepSet[s.Language] || (rules.KeepForced && s.Forced) {
				kept = append(kept, s)
			} else {
				changed = true
			}
		} else {
			kept = append(kept, s)
		}
	}

	plan.KeptSubCount = len(kept)
	plan.DroppedSubs = len(allSubs) - len(kept)
	if plan.DroppedSubs > 0 {
		plan.Reasons = append(plan.Reasons, fmt.Sprintf("Strip %d subtitle track(s)", plan.DroppedSubs))
	}

	for outIdx, s := range kept {
		plan.MapArgs = append(plan.MapArgs, fmt.Sprintf("-map 0:%d", s.Index))
		if targetContainer == "mp4" && s.CodecName != "mov_text" {
			changed = true
			plan.SubtitleArgs = append(plan.SubtitleArgs, fmt.Sprintf("-c:s:%d", outIdx), "mov_text")
		} else {
			plan.SubtitleArgs = append(plan.SubtitleArgs, fmt.Sprintf("-c:s:%d", outIdx), "copy")
		}
	}

	// Subtitles are tiny except PGS (~20-40 kbps).
	if probe.DurationSec > 0 {
		var est float64
		for _, s := range kept {
			if s.IsImageSubtitle {
				est += 35000
			} else {
				est += 500
			}
		}
		plan.EstimatedSubB = int64((est / 8.0) * probe.DurationSec)
	}
	return changed
}

func toLowerSet(items []string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, it := range items {
		v := strings.ToLower(strings.TrimSpace(it))
		if v != "" {
			m[v] = true
		}
	}
	return m
}

func normalizeAudioCodec(c string) string {
	c = strings.ToLower(strings.TrimSpace(c))
	if strings.HasPrefix(c, "pcm") {
		return "pcm"
	}
	if strings.HasPrefix(c, "dts") {
		return "dts"
	}
	return c
}

func matchesAudioCodec(streamCodec string, set map[string]bool) bool {
	c := strings.ToLower(streamCodec)
	if set[c] {
		return true
	}
	if set[normalizeAudioCodec(c)] {
		return true
	}
	return false
}

func isMP4IncompatibleAudio(codec string) bool {
	c := strings.ToLower(codec)
	return strings.HasPrefix(c, "pcm") || c == "truehd" || c == "mlp" || c == "dts"
}

func mapAudioEncoder(codec string) string {
	switch strings.ToLower(codec) {
	case "opus":
		return "libopus"
	case "aac":
		return "aac"
	case "eac3":
		return "eac3"
	case "ac3":
		return "ac3"
	default:
		return codec
	}
}

// canQSVHWDecode returns true for codecs reliably supported by Intel QSV hardware
// decoders (notably excluding 10-bit H.264 Hi10P, which Intel Quick Sync does not decode).
func canQSVHWDecode(v *models.ProbeStream) bool {
	if v == nil {
		return false
	}
	switch strings.ToLower(v.CodecName) {
	case "h264", "avc":
		return v.BitDepth <= 8
	case "hevc", "h265", "vp9", "av1":
		return true
	default:
		return false
	}
}
