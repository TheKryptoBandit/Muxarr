import { useEffect, useState } from 'react';
import {
  Check,
  Clock,
  KeyRound,
  Plus,
  Save,
  Trash2,
  Tv,
  Wifi,
} from 'lucide-react';
import { api } from '../api';
import type { AppSettings, MediaServerConfig, MediaServerStatus, ScheduleWindow } from '../types';

const DAYS = [
  { value: -1, label: 'Every Day' },
  { value: 0, label: 'Sunday' },
  { value: 1, label: 'Monday' },
  { value: 2, label: 'Tuesday' },
  { value: 3, label: 'Wednesday' },
  { value: 4, label: 'Thursday' },
  { value: 5, label: 'Friday' },
  { value: 6, label: 'Saturday' },
];

export function SettingsPage() {
  const [settings, setSettings] = useState<AppSettings | null>(null);
  const [saved, setSaved] = useState(false);
  const [testResults, setTestResults] = useState<Record<string, MediaServerStatus>>({});

  useEffect(() => {
    api.getSettings().then(setSettings);
  }, []);

  if (!settings) {
    return <div className="text-slate-400">Loading settings...</div>;
  }

  const handleSave = async () => {
    const updated = await api.updateSettings(settings);
    setSettings(updated);
    setSaved(true);
    setTimeout(() => setSaved(false), 2000);
  };

  const addMediaServer = () => {
    const ms: MediaServerConfig = {
      id: `ms_${Date.now()}`,
      name: 'Home Media Server',
      type: 'plex',
      url: 'http://192.168.1.10:32400',
      api_key: '',
      enabled: true,
      pause_on_any_stream: true,
      pause_on_transcode_only: false,
      action: 'suspend_workers',
      max_allowed_streams: 0,
    };
    setSettings({ ...settings, media_servers: [...settings.media_servers, ms] });
  };

  const updateMS = (idx: number, patch: Partial<MediaServerConfig>) => {
    const next = [...settings.media_servers];
    next[idx] = { ...next[idx], ...patch };
    setSettings({ ...settings, media_servers: next });
  };

  const removeMS = (idx: number) => {
    const next = settings.media_servers.filter((_, i) => i !== idx);
    setSettings({ ...settings, media_servers: next });
  };

  const testMS = async (cfg: MediaServerConfig) => {
    const res = await api.testMediaServer(cfg);
    setTestResults((prev) => ({ ...prev, [cfg.id]: res }));
  };

  const addWindow = () => {
    const w: ScheduleWindow = {
      day_of_week: -1,
      start_hour: 18,
      end_hour: 23,
      mode: 'paused',
      max_workers: 1,
    };
    setSettings({
      ...settings,
      schedule: { ...settings.schedule, windows: [...settings.schedule.windows, w] },
    });
  };

  const updateWindow = (idx: number, patch: Partial<ScheduleWindow>) => {
    const next = [...settings.schedule.windows];
    next[idx] = { ...next[idx], ...patch };
    setSettings({ ...settings, schedule: { ...settings.schedule, windows: next } });
  };

  const removeWindow = (idx: number) => {
    setSettings({
      ...settings,
      schedule: {
        ...settings.schedule,
        windows: settings.schedule.windows.filter((_, i) => i !== idx),
      },
    });
  };

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-2xl font-bold tracking-tight text-white">Settings &amp; Scheduling</h1>
          <p className="text-sm text-slate-400">
            Auto-pause during Plex / Jellyfin / Emby playback, quiet hours, and cluster auth
          </p>
        </div>
        <button onClick={handleSave} className="btn-primary">
          {saved ? <Check className="w-4 h-4" /> : <Save className="w-4 h-4" />}
          {saved ? 'Settings Saved' : 'Save All Settings'}
        </button>
      </div>

      {/* Media Server Stream Guard */}
      <div className="card p-6 space-y-4">
        <div className="flex items-center justify-between">
          <div className="flex items-center gap-2">
            <Tv className="w-5 h-5 text-amber-400" />
            <div>
              <h2 className="font-semibold text-white">Plex / Jellyfin / Emby Stream Guard</h2>
              <p className="text-xs text-slate-400">
                Automatically hold jobs or suspend active FFmpeg processes while users are watching
              </p>
            </div>
          </div>
          <button onClick={addMediaServer} className="btn-secondary text-xs">
            <Plus className="w-3.5 h-3.5" />
            Add Media Server
          </button>
        </div>

        {settings.media_servers.length === 0 ? (
          <div className="bg-slate-950/60 border border-slate-800 rounded-lg p-5 text-center text-xs text-slate-500">
            No media servers connected. Click <span className="text-slate-300">Add Media Server</span> to enable stream-aware pausing.
          </div>
        ) : (
          <div className="space-y-4">
            {settings.media_servers.map((ms, idx) => {
              const test = testResults[ms.id];
              return (
                <div key={ms.id} className="bg-slate-950/70 border border-slate-800 rounded-xl p-4 space-y-3">
                  <div className="grid grid-cols-1 md:grid-cols-4 gap-3">
                    <div>
                      <label className="block text-xs text-slate-400 mb-1">Name</label>
                      <input
                        className="input w-full"
                        value={ms.name}
                        onChange={(e) => updateMS(idx, { name: e.target.value })}
                      />
                    </div>
                    <div>
                      <label className="block text-xs text-slate-400 mb-1">Server Type</label>
                      <select
                        className="input w-full"
                        value={ms.type}
                        onChange={(e) => updateMS(idx, { type: e.target.value as MediaServerConfig['type'] })}
                      >
                        <option value="plex">Plex</option>
                        <option value="jellyfin">Jellyfin</option>
                        <option value="emby">Emby</option>
                      </select>
                    </div>
                    <div>
                      <label className="block text-xs text-slate-400 mb-1">Server URL</label>
                      <input
                        className="input w-full font-mono text-xs"
                        placeholder="http://192.168.1.10:32400"
                        value={ms.url}
                        onChange={(e) => updateMS(idx, { url: e.target.value })}
                      />
                    </div>
                    <div>
                      <label className="block text-xs text-slate-400 mb-1">
                        {ms.type === 'plex' ? 'X-Plex-Token' : 'API Key'}
                      </label>
                      <input
                        type="password"
                        className="input w-full font-mono text-xs"
                        value={ms.api_key}
                        onChange={(e) => updateMS(idx, { api_key: e.target.value })}
                      />
                    </div>
                  </div>

                  <div className="flex flex-wrap items-center justify-between gap-3 pt-2 border-t border-slate-800/80">
                    <div className="flex flex-wrap items-center gap-4 text-xs text-slate-300">
                      <label className="flex items-center gap-1.5">
                        <input
                          type="checkbox"
                          checked={ms.enabled}
                          onChange={(e) => updateMS(idx, { enabled: e.target.checked })}
                        />
                        Enabled
                      </label>
                      <select
                        className="input py-1 text-xs"
                        value={ms.pause_on_transcode_only ? 'transcode' : 'any'}
                        onChange={(e) =>
                          updateMS(idx, {
                            pause_on_transcode_only: e.target.value === 'transcode',
                            pause_on_any_stream: e.target.value === 'any',
                          })
                        }
                      >
                        <option value="any">Pause on Any Active Stream</option>
                        <option value="transcode">Pause on Transcodes Only</option>
                      </select>
                      <select
                        className="input py-1 text-xs"
                        value={ms.action}
                        onChange={(e) => updateMS(idx, { action: e.target.value as MediaServerConfig['action'] })}
                      >
                        <option value="suspend_workers">Suspend Active FFmpeg Processes (Instant)</option>
                        <option value="hold_queue">Hold New Jobs Only</option>
                      </select>
                    </div>

                    <div className="flex items-center gap-2">
                      <button onClick={() => testMS(ms)} className="btn-secondary text-xs py-1.5">
                        <Wifi className="w-3.5 h-3.5" />
                        Test Connection
                      </button>
                      <button onClick={() => removeMS(idx)} className="btn-danger text-xs py-1.5">
                        <Trash2 className="w-3.5 h-3.5" />
                      </button>
                    </div>
                  </div>

                  {test && (
                    <div
                      className={`text-xs font-mono px-3 py-2 rounded-lg border ${
                        test.online
                          ? 'bg-emerald-500/10 border-emerald-500/30 text-emerald-300'
                          : 'bg-rose-500/10 border-rose-500/30 text-rose-300'
                      }`}
                    >
                      {test.online
                        ? `Connected! Active streams: ${test.active_streams} (${test.transcode_streams} transcoding)`
                        : `Connection failed: ${test.error}`}
                    </div>
                  )}
                </div>
              );
            })}
          </div>
        )}
      </div>

      {/* Schedule Windows */}
      <div className="card p-6 space-y-4">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <div className="flex items-center gap-2">
            <Clock className="w-5 h-5 text-cyan-400" />
            <div>
              <h2 className="font-semibold text-white">Quiet &amp; Active Schedule Windows</h2>
              <p className="text-xs text-slate-400">
                Throttle or pause encoding during prime viewing hours and run full-speed overnight
              </p>
            </div>
          </div>
          <div className="flex items-center gap-3">
            <label className="flex items-center gap-2 text-xs text-slate-300">
              <input
                type="checkbox"
                checked={settings.schedule.enabled}
                onChange={(e) =>
                  setSettings({
                    ...settings,
                    schedule: { ...settings.schedule, enabled: e.target.checked },
                  })
                }
              />
              Enable Schedule
            </label>
            <button onClick={addWindow} className="btn-secondary text-xs">
              <Plus className="w-3.5 h-3.5" />
              Add Window
            </button>
          </div>
        </div>

        {settings.schedule.windows.length > 0 && (
          <div className="space-y-2.5">
            {settings.schedule.windows.map((w, idx) => (
              <div
                key={idx}
                className="grid grid-cols-2 sm:grid-cols-6 gap-2.5 items-center bg-slate-950/70 border border-slate-800 rounded-lg p-3"
              >
                <select
                  className="input text-xs"
                  value={w.day_of_week}
                  onChange={(e) => updateWindow(idx, { day_of_week: Number(e.target.value) })}
                >
                  {DAYS.map((d) => (
                    <option key={d.value} value={d.value}>
                      {d.label}
                    </option>
                  ))}
                </select>
                <input
                  type="number"
                  min={0}
                  max={23}
                  className="input text-xs font-mono"
                  value={w.start_hour}
                  onChange={(e) => updateWindow(idx, { start_hour: Number(e.target.value) })}
                  title="Start Hour (0-23)"
                />
                <input
                  type="number"
                  min={1}
                  max={24}
                  className="input text-xs font-mono"
                  value={w.end_hour}
                  onChange={(e) => updateWindow(idx, { end_hour: Number(e.target.value) })}
                  title="End Hour (1-24)"
                />
                <select
                  className="input text-xs"
                  value={w.mode}
                  onChange={(e) => updateWindow(idx, { mode: e.target.value as ScheduleWindow['mode'] })}
                >
                  <option value="paused">Paused</option>
                  <option value="throttled">Throttled</option>
                  <option value="full">Full Speed</option>
                </select>
                <input
                  type="number"
                  min={1}
                  max={16}
                  disabled={w.mode !== 'throttled'}
                  className="input text-xs font-mono disabled:opacity-40"
                  value={w.max_workers}
                  onChange={(e) => updateWindow(idx, { max_workers: Number(e.target.value) })}
                  title="Max Active Jobs"
                />
                <button onClick={() => removeWindow(idx)} className="btn-danger text-xs justify-self-end">
                  <Trash2 className="w-3.5 h-3.5" />
                </button>
              </div>
            ))}
          </div>
        )}
      </div>

      {/* Cluster Auth & Polling */}
      <div className="card p-6 space-y-4">
        <div className="flex items-center gap-2">
          <KeyRound className="w-5 h-5 text-emerald-400" />
          <h2 className="font-semibold text-white">Cluster Authentication &amp; Polling</h2>
        </div>
        <div className="grid grid-cols-1 md:grid-cols-2 gap-4">
          <div>
            <label className="block text-xs text-slate-400 mb-1">Worker Auth Token</label>
            <input
              className="input w-full font-mono text-xs"
              value={settings.worker_token}
              onChange={(e) => setSettings({ ...settings, worker_token: e.target.value })}
            />
          </div>
          <div>
            <label className="block text-xs text-slate-400 mb-1">Stream Guard Poll Interval (seconds)</label>
            <input
              type="number"
              min={5}
              max={120}
              className="input w-full font-mono text-xs"
              value={settings.stream_poll_interval_sec}
              onChange={(e) => setSettings({ ...settings, stream_poll_interval_sec: Number(e.target.value) })}
            />
          </div>
        </div>
      </div>
    </div>
  );
}
