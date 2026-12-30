export interface PathMapping {
  server_prefix: string;
  local_prefix: string;
}

export interface SampleTestRules {
  enabled: boolean;
  clip_count: number;
  clip_duration_sec: number;
  quality_mode: 'fixed' | 'target_ssim' | 'target_vmaf';
  target_ssim: number;
  target_vmaf: number;
}

export interface VideoRules {
  enabled: boolean;
  target_codec: 'hevc' | 'av1' | 'copy';
  bit_depth: '10bit' | 'preserve' | '8bit';
  hdr_policy: 'preserve' | 'skip_hdr' | 'sdr_only';
  quality_preset: 'high_quality' | 'balanced' | 'compact' | 'custom';
  custom_quality: number;
  encoder_preference: 'auto_hw' | 'qsv' | 'vaapi' | 'nvenc' | 'amf' | 'cpu';
  skip_if_target_codec: boolean;
  max_target_bitrate_kbps: number;
  min_file_size_mb: number;
  min_savings_percent: number;
  sample_test: SampleTestRules;
}

export interface AudioRules {
  enabled: boolean;
  keep_languages: string[];
  strip_other_languages: boolean;
  transcode_codecs: string[];
  target_codec: 'aac' | 'opus' | 'eac3' | 'ac3' | 'copy';
  bitrate_per_channel_kbps: number;
  max_channels: number;
  add_stereo_compat_track: boolean;
}

export interface SubtitleRules {
  enabled: boolean;
  keep_languages: string[];
  strip_other_languages: boolean;
  keep_forced: boolean;
  drop_image_subtitles: boolean;
}

export interface ContainerRules {
  target: 'mkv' | 'mp4' | 'preserve';
  fast_start: boolean;
  preserve_metadata: boolean;
  preserve_chapters: boolean;
  strip_cover_art: boolean;
}

export interface SafetyRules {
  dry_run: boolean;
  backup_originals: boolean;
  backup_dir: string;
  duration_tolerance_sec: number;
  duration_tolerance_pct: number;
}

export interface Profile {
  id: string;
  name: string;
  description: string;
  is_default: boolean;
  video: VideoRules;
  audio: AudioRules;
  subtitle: SubtitleRules;
  container: ContainerRules;
  safety: SafetyRules;
  created_at?: string;
  updated_at?: string;
}

export interface Library {
  id: string;
  name: string;
  path: string;
  profile_id: string;
  profile_name?: string;
  enabled: boolean;
  scan_interval_min: number;
  extensions: string[];
  exclude_patterns: string[];
  last_scan_at?: string;
  last_scan_duration_ms: number;
  file_count: number;
  queued_count: number;
  completed_count: number;
  total_size_bytes: number;
  saved_bytes: number;
}

export interface ProbeStream {
  index: number;
  codec_type: string;
  codec_name: string;
  profile?: string;
  pix_fmt?: string;
  bit_depth?: number;
  width?: number;
  height?: number;
  frame_rate?: string;
  bit_rate?: number;
  channels?: number;
  channel_layout?: string;
  language?: string;
  title?: string;
  default: boolean;
  forced: boolean;
  attached_pic: boolean;
  is_hdr: boolean;
  hdr_format?: string;
  is_image_subtitle: boolean;
}

export interface ProbeResult {
  file_path: string;
  container: string;
  format_name: string;
  duration_sec: number;
  size_bytes: number;
  bit_rate: number;
  chapter_count: number;
  streams: ProbeStream[];
  primary_video?: ProbeStream;
  is_hdr: boolean;
  resolution_tag?: string;
}

export interface SampleClipResult {
  start_sec: number;
  duration_sec: number;
  output_bytes: number;
  bitrate_kbps: number;
  ssim?: number;
  vmaf?: number;
  elapsed_ms: number;
}

export interface SampleResult {
  ran: boolean;
  skipped_reason?: string;
  clips?: SampleClipResult[];
  quality_used: number;
  avg_ssim?: number;
  avg_vmaf?: number;
  projected_video_bytes: number;
  projected_total_bytes: number;
  projected_savings_pct: number;
  pass: boolean;
  decision: string;
  elapsed_ms: number;
}

export interface ExecutionPlan {
  action: 'transcode' | 'remux' | 'noop';
  video_transcode: boolean;
  encoder?: string;
  backend?: string;
  is_hw_accel: boolean;
  target_codec?: string;
  target_bit_depth?: number;
  quality_value?: number;
  target_container: string;
  target_extension: string;
  preserve_hdr: boolean;
  reasons: string[];
  kept_audio_count: number;
  dropped_audio: number;
  kept_sub_count: number;
  dropped_subs: number;
  command_preview: string;
}

export interface MediaFile {
  id: string;
  library_id: string;
  library_name?: string;
  rel_path: string;
  abs_path: string;
  size_bytes: number;
  status: string;
  probe?: ProbeResult;
  plan?: ExecutionPlan;
  sample?: SampleResult;
  original_size: number;
  new_size: number;
  saved_bytes: number;
  video_codec: string;
  resolution: string;
  duration_sec: number;
  is_hdr: boolean;
  error_msg?: string;
  updated_at: string;
  processed_at?: string;
}

export interface EncoderCapability {
  name: string;
  codec: string;
  backend: string;
  is_hw: boolean;
  supports_10bit: boolean;
  device?: string;
}

export interface HardwareCapabilities {
  ffmpeg_version: string;
  cpu_cores: number;
  vaapi_device?: string;
  has_vmaf: boolean;
  has_ssim: boolean;
  encoders: EncoderCapability[];
}

export interface Node {
  id: string;
  name: string;
  mode: 'embedded' | 'remote';
  os: string;
  arch: string;
  hostname: string;
  status: 'online' | 'offline' | 'paused' | 'draining';
  gpu_slots: number;
  cpu_slots: number;
  active_gpu: number;
  active_cpu: number;
  paused: boolean;
  transfer_mode: 'auto' | 'direct' | 'http';
  path_mappings: PathMapping[];
  capabilities: HardwareCapabilities;
  version: string;
  last_seen_at: string;
}

export interface Job {
  id: string;
  file_id: string;
  library_id: string;
  file_name: string;
  rel_path: string;
  node_id: string;
  node_name: string;
  status: string;
  stage: string;
  progress_pct: number;
  fps: number;
  speed: number;
  bitrate_kbps: number;
  eta_sec: number;
  encoder_used: string;
  backend_used: string;
  is_hw_accel: boolean;
  quality_used: number;
  original_size: number;
  estimated_size: number;
  output_size: number;
  saved_bytes: number;
  command_line?: string;
  sample?: SampleResult;
  log_tail?: string;
  error_msg?: string;
  started_at?: string;
  finished_at?: string;
  created_at: string;
}

export interface MediaServerConfig {
  id: string;
  name: string;
  type: 'plex' | 'jellyfin' | 'emby';
  url: string;
  api_key: string;
  enabled: boolean;
  pause_on_any_stream: boolean;
  pause_on_transcode_only: boolean;
  action: 'hold_queue' | 'suspend_workers';
  max_allowed_streams: number;
}

export interface ActiveSession {
  user: string;
  title: string;
  player: string;
  is_transcode: boolean;
  state: string;
}

export interface MediaServerStatus {
  server_id: string;
  server_name: string;
  type: string;
  online: boolean;
  active_streams: number;
  transcode_streams: number;
  should_pause: boolean;
  action: string;
  sessions: ActiveSession[];
  checked_at: string;
  error?: string;
}

export interface ScheduleWindow {
  day_of_week: number;
  start_hour: number;
  end_hour: number;
  mode: 'full' | 'throttled' | 'paused';
  max_workers: number;
}

export interface ScheduleConfig {
  enabled: boolean;
  timezone: string;
  windows: ScheduleWindow[];
}

export interface AppSettings {
  global_paused: boolean;
  worker_token: string;
  default_scratch_dir: string;
  default_backup_dir: string;
  stream_poll_interval_sec: number;
  media_servers: MediaServerConfig[];
  schedule: ScheduleConfig;
}

export interface DashboardStats {
  total_files: number;
  pending_files: number;
  queued_files: number;
  processing_files: number;
  completed_files: number;
  skipped_files: number;
  dry_run_files: number;
  failed_files: number;
  total_original_bytes: number;
  total_saved_bytes: number;
  total_library_bytes: number;
  savings_percent: number;
  online_nodes: number;
  total_nodes: number;
  global_paused: boolean;
  effective_pause: boolean;
  pause_reason?: string;
  pause_action?: string;
  active_jobs: Job[];
  recent_jobs: Job[];
  nodes: Node[];
  media_servers: MediaServerStatus[];
}
