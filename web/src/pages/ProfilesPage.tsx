import { useEffect, useState } from 'react';
import { Check, Plus, Save, ShieldCheck, Trash2 } from 'lucide-react';
import { api } from '../api';
import type { Profile } from '../types';

export function ProfilesPage() {
  const [profiles, setProfiles] = useState<Profile[]>([]);
  const [selected, setSelected] = useState<Profile | null>(null);
  const [savedNotice, setSavedNotice] = useState(false);
  const [error, setError] = useState('');

  const load = async (selectId?: string) => {
    const list = await api.listProfiles();
    setProfiles(list);
    if (selectId) {
      const found = list.find((p) => p.id === selectId);
      if (found) {
        setSelected(found);
        return;
      }
    }
    if (!selected && list.length > 0) setSelected(list[0]);
  };

  useEffect(() => {
    load();
  }, []);

  const handleSave = async () => {
    if (!selected) return;
    setError('');
    try {
      await api.updateProfile(selected.id, selected);
      setSavedNotice(true);
      setTimeout(() => setSavedNotice(false), 2000);
      await load(selected.id);
    } catch (err) {
      setError((err as Error).message);
    }
  };

  const handleCreate = async () => {
    const base = selected || profiles[0];
    if (!base) return;
    const copy: Partial<Profile> = {
      ...base,
      id: '',
      name: `${base.name} (Copy)`,
      is_default: false,
    };
    const created = await api.createProfile(copy);
    await load(created.id);
  };

  const handleDelete = async (id: string) => {
    if (!confirm('Delete this profile?')) return;
    setError('');
    try {
      await api.deleteProfile(id);
      setSelected(null);
      await load();
    } catch (err) {
      setError((err as Error).message);
    }
  };

  const splitCSV = (s: string) =>
    s
      .split(',')
      .map((x) => x.trim().toLowerCase())
      .filter(Boolean);

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-2xl font-bold tracking-tight text-white">Optimization Profiles</h1>
          <p className="text-sm text-slate-400">
            Clean declarative rules compiled into a single-pass FFmpeg command — zero plugin spaghetti
          </p>
        </div>
        <button onClick={handleCreate} className="btn-primary">
          <Plus className="w-4 h-4" />
          Duplicate / New Profile
        </button>
      </div>

      {error && (
        <div className="card border-rose-500/40 bg-rose-500/10 p-3 text-sm text-rose-300">
          {error}
        </div>
      )}

      <div className="grid grid-cols-1 lg:grid-cols-12 gap-6">
        {/* Sidebar list */}
        <div className="lg:col-span-4 space-y-2.5">
          {profiles.map((p) => (
            <button
              key={p.id}
              onClick={() => setSelected(p)}
              className={`w-full text-left card p-4 transition ${
                selected?.id === p.id
                  ? 'border-cyan-500/60 bg-slate-900 ring-1 ring-cyan-500/30'
                  : 'hover:border-slate-700'
              }`}
            >
              <div className="flex items-center justify-between gap-2">
                <span className="font-semibold text-white text-sm">{p.name}</span>
                <div className="flex items-center gap-1">
                  {p.safety.dry_run && (
                    <span className="text-[10px] px-1.5 py-0.5 rounded bg-purple-500/20 text-purple-300 border border-purple-500/30">
                      DRY RUN
                    </span>
                  )}
                  <span className="text-[10px] font-mono px-1.5 py-0.5 rounded bg-slate-800 text-cyan-300 uppercase">
                    {p.video.enabled ? p.video.target_codec : 'copy'}
                  </span>
                </div>
              </div>
              <p className="text-xs text-slate-400 mt-1 line-clamp-2">{p.description}</p>
            </button>
          ))}
        </div>

        {/* Editor */}
        {selected && (
          <div className="lg:col-span-8 card p-6 space-y-6">
            <div className="flex flex-wrap items-center justify-between gap-3 border-b border-slate-800 pb-4">
              <div className="flex-1 min-w-[200px] space-y-2">
                <input
                  className="input w-full text-base font-semibold"
                  value={selected.name}
                  onChange={(e) => setSelected({ ...selected, name: e.target.value })}
                />
                <input
                  className="input w-full text-xs text-slate-300"
                  placeholder="Profile description..."
                  value={selected.description}
                  onChange={(e) => setSelected({ ...selected, description: e.target.value })}
                />
              </div>
              <div className="flex items-center gap-2">
                <button onClick={() => handleDelete(selected.id)} className="btn-danger">
                  <Trash2 className="w-4 h-4" />
                </button>
                <button onClick={handleSave} className="btn-primary">
                  {savedNotice ? <Check className="w-4 h-4" /> : <Save className="w-4 h-4" />}
                  {savedNotice ? 'Saved!' : 'Save Profile'}
                </button>
              </div>
            </div>

            {/* Video Section */}
            <section className="space-y-3">
              <div className="flex items-center justify-between">
                <h3 className="text-xs font-semibold uppercase tracking-wider text-cyan-400">Video Compression</h3>
                <label className="flex items-center gap-2 text-xs text-slate-300 cursor-pointer">
                  <input
                    type="checkbox"
                    checked={selected.video.enabled}
                    onChange={(e) =>
                      setSelected({ ...selected, video: { ...selected.video, enabled: e.target.checked } })
                    }
                  />
                  Enable Video Transcode
                </label>
              </div>

              <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
                <div>
                  <label className="block text-xs text-slate-400 mb-1">Target Codec</label>
                  <select
                    className="input w-full"
                    value={selected.video.target_codec}
                    onChange={(e) =>
                      setSelected({ ...selected, video: { ...selected.video, target_codec: e.target.value as Profile['video']['target_codec'] } })
                    }
                  >
                    <option value="hevc">HEVC (H.265)</option>
                    <option value="av1">AV1</option>
                    <option value="copy">Copy Only (No Video Encode)</option>
                  </select>
                </div>

                <div>
                  <label className="block text-xs text-slate-400 mb-1">Encoder Preference</label>
                  <select
                    className="input w-full"
                    value={selected.video.encoder_preference}
                    onChange={(e) =>
                      setSelected({
                        ...selected,
                        video: { ...selected.video, encoder_preference: e.target.value as Profile['video']['encoder_preference'] },
                      })
                    }
                  >
                    <option value="auto_hw">Auto (Best Hardware First)</option>
                    <option value="qsv">Intel Quick Sync (QSV)</option>
                    <option value="nvenc">NVIDIA NVENC</option>
                    <option value="vaapi">Linux VAAPI (Intel/AMD)</option>
                    <option value="amf">AMD AMF (Windows)</option>
                    <option value="cpu">CPU Software (x265 / SVT-AV1)</option>
                  </select>
                </div>

                <div>
                  <label className="block text-xs text-slate-400 mb-1">Quality Preset</label>
                  <select
                    className="input w-full"
                    value={selected.video.quality_preset}
                    onChange={(e) =>
                      setSelected({
                        ...selected,
                        video: { ...selected.video, quality_preset: e.target.value as Profile['video']['quality_preset'] },
                      })
                    }
                  >
                    <option value="high_quality">High Quality (Archival)</option>
                    <option value="balanced">Balanced (Recommended)</option>
                    <option value="compact">Compact (Max Savings)</option>
                    <option value="custom">Custom CQ / CRF</option>
                  </select>
                </div>

                <div>
                  <label className="block text-xs text-slate-400 mb-1">Bit Depth</label>
                  <select
                    className="input w-full"
                    value={selected.video.bit_depth}
                    onChange={(e) =>
                      setSelected({
                        ...selected,
                        video: { ...selected.video, bit_depth: e.target.value as Profile['video']['bit_depth'] },
                      })
                    }
                  >
                    <option value="10bit">10-bit (Better Compression)</option>
                    <option value="preserve">Preserve Source Bit Depth</option>
                    <option value="8bit">8-bit</option>
                  </select>
                </div>

                <div>
                  <label className="block text-xs text-slate-400 mb-1">HDR Policy</label>
                  <select
                    className="input w-full"
                    value={selected.video.hdr_policy}
                    onChange={(e) =>
                      setSelected({
                        ...selected,
                        video: { ...selected.video, hdr_policy: e.target.value as Profile['video']['hdr_policy'] },
                      })
                    }
                  >
                    <option value="preserve">Preserve HDR10 / HLG Metadata</option>
                    <option value="skip_hdr">Skip HDR Files</option>
                  </select>
                </div>

                <div>
                  <label className="block text-xs text-slate-400 mb-1">Min Space Savings (%)</label>
                  <input
                    type="number"
                    min={0}
                    max={90}
                    className="input w-full font-mono"
                    value={selected.video.min_savings_percent}
                    onChange={(e) =>
                      setSelected({
                        ...selected,
                        video: { ...selected.video, min_savings_percent: Number(e.target.value) },
                      })
                    }
                  />
                </div>

                <div>
                  <label className="block text-xs text-slate-400 mb-1" title="Re-encode even if already target codec when video bitrate exceeds this value (0 = never re-encode same codec)">
                    Max Same-Codec Bitrate (kbps)
                  </label>
                  <input
                    type="number"
                    min={0}
                    step={500}
                    placeholder="e.g. 15000 (15 Mbps)"
                    className="input w-full font-mono"
                    value={selected.video.max_target_bitrate_kbps}
                    onChange={(e) =>
                      setSelected({
                        ...selected,
                        video: { ...selected.video, max_target_bitrate_kbps: Number(e.target.value) },
                      })
                    }
                  />
                </div>

                <div>
                  <label className="block text-xs text-slate-400 mb-1">Min File Size (MB)</label>
                  <input
                    type="number"
                    min={0}
                    className="input w-full font-mono"
                    value={selected.video.min_file_size_mb}
                    onChange={(e) =>
                      setSelected({
                        ...selected,
                        video: { ...selected.video, min_file_size_mb: Number(e.target.value) },
                      })
                    }
                  />
                </div>

                {selected.video.quality_preset === 'custom' ? (
                  <div>
                    <label className="block text-xs text-slate-400 mb-1">Custom CQ / CRF (lower = higher quality)</label>
                    <input
                      type="number"
                      min={10}
                      max={45}
                      className="input w-full font-mono"
                      value={selected.video.custom_quality || 23}
                      onChange={(e) =>
                        setSelected({
                          ...selected,
                          video: { ...selected.video, custom_quality: Number(e.target.value) },
                        })
                      }
                    />
                  </div>
                ) : (
                  <div className="flex items-end pb-2">
                    <label className="flex items-center gap-2 text-xs text-slate-300 cursor-pointer">
                      <input
                        type="checkbox"
                        checked={selected.video.skip_if_target_codec}
                        onChange={(e) =>
                          setSelected({
                            ...selected,
                            video: { ...selected.video, skip_if_target_codec: e.target.checked },
                          })
                        }
                      />
                      Skip if already target codec (unless &gt; Max Bitrate)
                    </label>
                  </div>
                )}
              </div>

              {selected.video.quality_preset === 'custom' && (
                <label className="flex items-center gap-2 text-xs text-slate-300 cursor-pointer">
                  <input
                    type="checkbox"
                    checked={selected.video.skip_if_target_codec}
                    onChange={(e) =>
                      setSelected({
                        ...selected,
                        video: { ...selected.video, skip_if_target_codec: e.target.checked },
                      })
                    }
                  />
                  Skip if already target codec (unless bitrate exceeds Max Same-Codec Bitrate)
                </label>
              )}

              {/* Pre-encode Sample Testing */}
              <div className="bg-slate-950/70 border border-slate-800 rounded-lg p-4 space-y-3">
                <div className="flex items-center justify-between">
                  <span className="text-xs font-semibold text-amber-300 uppercase tracking-wider">
                    Pre-Encode Sample Testing (No Wasted Hours)
                  </span>
                  <label className="flex items-center gap-2 text-xs text-slate-300 cursor-pointer">
                    <input
                      type="checkbox"
                      checked={selected.video.sample_test.enabled}
                      onChange={(e) =>
                        setSelected({
                          ...selected,
                          video: {
                            ...selected.video,
                            sample_test: { ...selected.video.sample_test, enabled: e.target.checked },
                          },
                        })
                      }
                    />
                    Enabled
                  </label>
                </div>
                <div className="grid grid-cols-1 sm:grid-cols-3 gap-3">
                  <div>
                    <label className="block text-xs text-slate-400 mb-1">Sample Mode</label>
                    <select
                      className="input w-full"
                      value={selected.video.sample_test.quality_mode}
                      onChange={(e) =>
                        setSelected({
                          ...selected,
                          video: {
                            ...selected.video,
                            sample_test: {
                              ...selected.video.sample_test,
                              quality_mode: e.target.value as Profile['video']['sample_test']['quality_mode'],
                            },
                          },
                        })
                      }
                    >
                      <option value="fixed">Fixed Preset (Size Check)</option>
                      <option value="target_ssim">Adaptive SSIM Search</option>
                      <option value="target_vmaf">Adaptive VMAF Search</option>
                    </select>
                  </div>
                  <div>
                    <label className="block text-xs text-slate-400 mb-1">Clip Count × Seconds</label>
                    <div className="flex gap-2">
                      <input
                        type="number"
                        min={1}
                        max={5}
                        className="input w-1/2 font-mono"
                        value={selected.video.sample_test.clip_count}
                        onChange={(e) =>
                          setSelected({
                            ...selected,
                            video: {
                              ...selected.video,
                              sample_test: { ...selected.video.sample_test, clip_count: Number(e.target.value) },
                            },
                          })
                        }
                      />
                      <input
                        type="number"
                        min={3}
                        max={30}
                        className="input w-1/2 font-mono"
                        value={selected.video.sample_test.clip_duration_sec}
                        onChange={(e) =>
                          setSelected({
                            ...selected,
                            video: {
                              ...selected.video,
                              sample_test: { ...selected.video.sample_test, clip_duration_sec: Number(e.target.value) },
                            },
                          })
                        }
                      />
                    </div>
                  </div>
                  <div>
                    <label className="block text-xs text-slate-400 mb-1">
                      {selected.video.sample_test.quality_mode === 'target_vmaf' ? 'Target VMAF (0-100)' : 'Target SSIM (0.95-0.999)'}
                    </label>
                    <input
                      type="number"
                      step={selected.video.sample_test.quality_mode === 'target_vmaf' ? '0.5' : '0.002'}
                      className="input w-full font-mono"
                      value={
                        selected.video.sample_test.quality_mode === 'target_vmaf'
                          ? selected.video.sample_test.target_vmaf
                          : selected.video.sample_test.target_ssim
                      }
                      onChange={(e) => {
                        const val = Number(e.target.value);
                        setSelected({
                          ...selected,
                          video: {
                            ...selected.video,
                            sample_test: {
                              ...selected.video.sample_test,
                              ...(selected.video.sample_test.quality_mode === 'target_vmaf'
                                ? { target_vmaf: val }
                                : { target_ssim: val }),
                            },
                          },
                        });
                      }}
                    />
                  </div>
                </div>
              </div>
            </section>

            {/* Audio & Subtitles */}
            <section className="grid grid-cols-1 md:grid-cols-2 gap-6 pt-2 border-t border-slate-800/80">
              <div className="space-y-3">
                <h3 className="text-xs font-semibold uppercase tracking-wider text-cyan-400">Audio Cleanup</h3>
                <div>
                  <label className="block text-xs text-slate-400 mb-1">Keep Languages (ISO-639-2 CSV)</label>
                  <input
                    className="input w-full font-mono text-xs"
                    value={(selected.audio.keep_languages || []).join(', ')}
                    onChange={(e) =>
                      setSelected({
                        ...selected,
                        audio: { ...selected.audio, keep_languages: splitCSV(e.target.value) },
                      })
                    }
                  />
                </div>
                <div>
                  <label className="block text-xs text-slate-400 mb-1">Transcode Bloated Codecs (CSV)</label>
                  <input
                    className="input w-full font-mono text-xs"
                    placeholder="truehd, dts, pcm, flac"
                    value={(selected.audio.transcode_codecs || []).join(', ')}
                    onChange={(e) =>
                      setSelected({
                        ...selected,
                        audio: { ...selected.audio, transcode_codecs: splitCSV(e.target.value) },
                      })
                    }
                  />
                </div>
                <div className="grid grid-cols-2 gap-2">
                  <div>
                    <label className="block text-xs text-slate-400 mb-1">Target Audio Codec</label>
                    <select
                      className="input w-full"
                      value={selected.audio.target_codec}
                      onChange={(e) =>
                        setSelected({
                          ...selected,
                          audio: { ...selected.audio, target_codec: e.target.value as Profile['audio']['target_codec'] },
                        })
                      }
                    >
                      <option value="copy">Copy (Keep Original)</option>
                      <option value="aac">AAC</option>
                      <option value="opus">Opus</option>
                      <option value="eac3">E-AC-3 (DD+)</option>
                      <option value="ac3">AC-3</option>
                    </select>
                  </div>
                  <div>
                    <label className="block text-xs text-slate-400 mb-1">Max Channels</label>
                    <select
                      className="input w-full"
                      value={selected.audio.max_channels}
                      onChange={(e) =>
                        setSelected({
                          ...selected,
                          audio: { ...selected.audio, max_channels: Number(e.target.value) },
                        })
                      }
                    >
                      <option value={0}>Preserve</option>
                      <option value={6}>5.1 (6ch)</option>
                      <option value={2}>Stereo (2ch)</option>
                    </select>
                  </div>
                </div>
                <label className="flex items-center gap-2 text-xs text-slate-300">
                  <input
                    type="checkbox"
                    checked={selected.audio.strip_other_languages}
                    onChange={(e) =>
                      setSelected({
                        ...selected,
                        audio: { ...selected.audio, strip_other_languages: e.target.checked },
                      })
                    }
                  />
                  Strip non-preferred languages (always keeps ≥1 track)
                </label>
                <label className="flex items-center gap-2 text-xs text-slate-300">
                  <input
                    type="checkbox"
                    checked={selected.audio.add_stereo_compat_track}
                    onChange={(e) =>
                      setSelected({
                        ...selected,
                        audio: { ...selected.audio, add_stereo_compat_track: e.target.checked },
                      })
                    }
                  />
                  Add AAC 2.0 stereo compatibility track for surround files
                </label>
              </div>

              <div className="space-y-3">
                <h3 className="text-xs font-semibold uppercase tracking-wider text-cyan-400">Subtitles &amp; Container</h3>
                <div>
                  <label className="block text-xs text-slate-400 mb-1">Keep Subtitle Languages (CSV)</label>
                  <input
                    className="input w-full font-mono text-xs"
                    value={(selected.subtitle.keep_languages || []).join(', ')}
                    onChange={(e) =>
                      setSelected({
                        ...selected,
                        subtitle: { ...selected.subtitle, keep_languages: splitCSV(e.target.value) },
                      })
                    }
                  />
                </div>
                <div>
                  <label className="block text-xs text-slate-400 mb-1">Target Container</label>
                  <select
                    className="input w-full"
                    value={selected.container.target}
                    onChange={(e) =>
                      setSelected({
                        ...selected,
                        container: { ...selected.container, target: e.target.value as Profile['container']['target'] },
                      })
                    }
                  >
                    <option value="mkv">MKV (Matroska — Best Subtitle/Codec Support)</option>
                    <option value="mp4">MP4 (FastStart + hvc1)</option>
                    <option value="preserve">Preserve Original Container</option>
                  </select>
                </div>
                <label className="flex items-center gap-2 text-xs text-slate-300">
                  <input
                    type="checkbox"
                    checked={selected.subtitle.strip_other_languages}
                    onChange={(e) =>
                      setSelected({
                        ...selected,
                        subtitle: { ...selected.subtitle, strip_other_languages: e.target.checked },
                      })
                    }
                  />
                  Strip non-preferred subtitle languages
                </label>
                <label className="flex items-center gap-2 text-xs text-slate-300">
                  <input
                    type="checkbox"
                    checked={selected.subtitle.keep_forced}
                    onChange={(e) =>
                      setSelected({
                        ...selected,
                        subtitle: { ...selected.subtitle, keep_forced: e.target.checked },
                      })
                    }
                  />
                  Always keep Forced subtitles
                </label>
                <label className="flex items-center gap-2 text-xs text-slate-300">
                  <input
                    type="checkbox"
                    checked={selected.container.strip_cover_art}
                    onChange={(e) =>
                      setSelected({
                        ...selected,
                        container: { ...selected.container, strip_cover_art: e.target.checked },
                      })
                    }
                  />
                  Strip embedded cover art (prevents HW encoder crashes)
                </label>
              </div>
            </section>

            {/* Safety */}
            <section className="pt-3 border-t border-slate-800/80 space-y-3">
              <div className="flex items-center gap-2 text-xs font-semibold uppercase tracking-wider text-emerald-400">
                <ShieldCheck className="w-4 h-4" />
                <span>Safety &amp; Verification</span>
              </div>
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
                <label className="flex items-center gap-2.5 text-sm text-purple-200 bg-purple-500/10 border border-purple-500/25 rounded-lg p-3 cursor-pointer">
                  <input
                    type="checkbox"
                    checked={selected.safety.dry_run}
                    onChange={(e) =>
                      setSelected({ ...selected, safety: { ...selected.safety, dry_run: e.target.checked } })
                    }
                  />
                  <div>
                    <div className="font-medium">Dry-Run Audit Mode</div>
                    <div className="text-xs text-purple-300/80">Run sample predictions only — never modify media files</div>
                  </div>
                </label>

                <label className="flex items-center gap-2.5 text-sm text-slate-200 bg-slate-950/70 border border-slate-800 rounded-lg p-3 cursor-pointer">
                  <input
                    type="checkbox"
                    checked={selected.safety.backup_originals}
                    onChange={(e) =>
                      setSelected({ ...selected, safety: { ...selected.safety, backup_originals: e.target.checked } })
                    }
                  />
                  <div>
                    <div className="font-medium">Backup Originals</div>
                    <div className="text-xs text-slate-400">Copy originals before replacing</div>
                  </div>
                </label>
              </div>
            </section>
          </div>
        )}
      </div>
    </div>
  );
}
