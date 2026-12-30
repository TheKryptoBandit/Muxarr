import {
  Activity,
  Cpu,
  HardDrive,
  Pause,
  Play,
  Server,
  Tv,
  XCircle,
  Zap,
  CheckCircle2,
  SkipForward,
  AlertTriangle,
} from 'lucide-react';
import { api } from '../api';
import { formatBytes, formatDuration, formatRelativeTime, statusColor, statusLabel } from '../format';
import type { DashboardStats, Job } from '../types';

interface Props {
  stats: DashboardStats | null;
  onRefresh: () => void;
}

export function DashboardPage({ stats, onRefresh }: Props) {
  if (!stats) {
    return (
      <div className="flex items-center justify-center h-64 text-slate-400">
        Loading cluster metrics...
      </div>
    );
  }

  const totalStreams = stats.media_servers.reduce((acc, s) => acc + s.active_streams, 0);
  const totalTranscodes = stats.media_servers.reduce((acc, s) => acc + s.transcode_streams, 0);

  const togglePause = async () => {
    await api.setPaused(!stats.global_paused);
    onRefresh();
  };

  const cancelJob = async (id: string) => {
    await api.cancelJob(id);
    onRefresh();
  };

  return (
    <div className="space-y-6">
      {/* Header */}
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-2xl font-bold tracking-tight text-white">Dashboard</h1>
          <p className="text-sm text-slate-400">
            Single-pass transcoding cluster overview &amp; live telemetry
          </p>
        </div>
        <button
          onClick={togglePause}
          className={stats.global_paused ? 'btn-primary' : 'btn-secondary'}
        >
          {stats.global_paused ? <Play className="w-4 h-4" /> : <Pause className="w-4 h-4" />}
          {stats.global_paused ? 'Resume Queue' : 'Pause All'}
        </button>
      </div>

      {/* Effective Pause / Stream Guard Alert */}
      {stats.effective_pause && (
        <div className="card border-amber-500/40 bg-amber-500/10 p-4 flex items-center justify-between gap-4">
          <div className="flex items-center gap-3">
            <AlertTriangle className="w-5 h-5 text-amber-400 shrink-0" />
            <div>
              <div className="font-semibold text-amber-200 text-sm">
                Optimization Paused {stats.pause_action === 'suspend_workers' ? '(Active Encodes Suspended)' : '(Holding New Jobs)'}
              </div>
              <div className="text-xs text-amber-300/80">{stats.pause_reason}</div>
            </div>
          </div>
          {stats.global_paused && (
            <button onClick={togglePause} className="btn-secondary text-xs py-1.5">
              Resume Now
            </button>
          )}
        </div>
      )}

      {/* KPI Cards */}
      <div className="grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-4 gap-4">
        <div className="card p-5">
          <div className="flex items-center justify-between text-slate-400 text-xs uppercase tracking-wider font-medium">
            <span>Total Space Saved</span>
            <HardDrive className="w-4 h-4 text-emerald-400" />
          </div>
          <div className="mt-2 flex items-baseline gap-2.5">
            <span className="text-2xl font-bold text-emerald-400 font-mono tabular-nums">
              {formatBytes(stats.total_saved_bytes)}
            </span>
            {stats.savings_percent > 0 && (
              <span className="text-xs font-mono text-emerald-300/90 bg-emerald-500/15 px-2 py-0.5 rounded-full">
                -{stats.savings_percent.toFixed(1)}%
              </span>
            )}
          </div>
          <div className="mt-1.5 text-xs text-slate-500">
            Library footprint: <span className="text-slate-300 font-mono">{formatBytes(stats.total_library_bytes)}</span>
          </div>
        </div>

        <div className="card p-5">
          <div className="flex items-center justify-between text-slate-400 text-xs uppercase tracking-wider font-medium">
            <span>Media Queue</span>
            <Activity className="w-4 h-4 text-cyan-400" />
          </div>
          <div className="mt-2 flex items-baseline gap-2">
            <span className="text-2xl font-bold text-white font-mono tabular-nums">
              {stats.queued_files + stats.processing_files}
            </span>
            <span className="text-xs text-slate-400">remaining of {stats.total_files}</span>
          </div>
          <div className="mt-2 flex flex-wrap gap-2 text-[11px] font-mono">
            <span className="text-emerald-400">{stats.completed_files} done</span>
            <span className="text-indigo-400">{stats.skipped_files} skipped</span>
            {stats.dry_run_files > 0 && <span className="text-purple-400">{stats.dry_run_files} dry-run</span>}
            {stats.failed_files > 0 && <span className="text-rose-400">{stats.failed_files} failed</span>}
          </div>
        </div>

        <div className="card p-5">
          <div className="flex items-center justify-between text-slate-400 text-xs uppercase tracking-wider font-medium">
            <span>Worker Cluster</span>
            <Server className="w-4 h-4 text-indigo-400" />
          </div>
          <div className="mt-2 flex items-baseline gap-2">
            <span className="text-2xl font-bold text-white font-mono tabular-nums">
              {stats.online_nodes}
            </span>
            <span className="text-xs text-slate-400">/ {stats.total_nodes} nodes online</span>
          </div>
          <div className="mt-2 text-xs text-slate-500">
            Active jobs: <span className="text-cyan-300 font-mono">{stats.active_jobs.length}</span>
          </div>
        </div>

        <div className="card p-5">
          <div className="flex items-center justify-between text-slate-400 text-xs uppercase tracking-wider font-medium">
            <span>Stream Guard</span>
            <Tv className="w-4 h-4 text-amber-400" />
          </div>
          <div className="mt-2 flex items-baseline gap-2">
            <span className="text-2xl font-bold text-white font-mono tabular-nums">
              {totalStreams}
            </span>
            <span className="text-xs text-slate-400">
              active stream{totalStreams === 1 ? '' : 's'}
            </span>
          </div>
          <div className="mt-2 text-xs text-slate-500">
            {stats.media_servers.length === 0
              ? 'No Plex/Jellyfin/Emby configured'
              : `${stats.media_servers.filter((s) => s.online).length}/${stats.media_servers.length} online · ${totalTranscodes} transcode`}
          </div>
        </div>
      </div>

      {/* Active Jobs */}
      <div className="space-y-3">
        <div className="flex items-center justify-between">
          <h2 className="text-sm font-semibold uppercase tracking-wider text-slate-300">
            Active Workers ({stats.active_jobs.length})
          </h2>
        </div>

        {stats.active_jobs.length === 0 ? (
          <div className="card p-8 text-center text-slate-400 text-sm">
            No active transcodes right now. Add a library or run a scan to queue media.
          </div>
        ) : (
          <div className="grid grid-cols-1 lg:grid-cols-2 gap-4">
            {stats.active_jobs.map((job) => (
              <ActiveJobCard key={job.id} job={job} onCancel={() => cancelJob(job.id)} />
            ))}
          </div>
        )}
      </div>

      {/* Recent Job History */}
      <div className="card overflow-hidden">
        <div className="px-5 py-3.5 border-b border-slate-800/80 flex items-center justify-between">
          <h2 className="text-sm font-semibold uppercase tracking-wider text-slate-300">
            Recent Activity
          </h2>
          <span className="text-xs text-slate-500">Last {stats.recent_jobs.length} jobs</span>
        </div>
        <div className="overflow-x-auto">
          <table className="w-full text-left text-sm">
            <thead className="bg-slate-950/60 text-xs uppercase text-slate-400">
              <tr>
                <th className="px-4 py-3 font-medium">File</th>
                <th className="px-4 py-3 font-medium">Node</th>
                <th className="px-4 py-3 font-medium">Encoder</th>
                <th className="px-4 py-3 font-medium">Status</th>
                <th className="px-4 py-3 font-medium text-right">Size Change</th>
                <th className="px-4 py-3 font-medium text-right">When</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-800/60">
              {stats.recent_jobs.length === 0 ? (
                <tr>
                  <td colSpan={6} className="px-4 py-8 text-center text-slate-500">
                    No completed jobs yet.
                  </td>
                </tr>
              ) : (
                stats.recent_jobs.map((j) => (
                  <tr key={j.id} className="hover:bg-slate-800/30">
                    <td className="px-4 py-3 max-w-xs truncate font-medium text-slate-200" title={j.rel_path}>
                      {j.file_name || j.rel_path}
                    </td>
                    <td className="px-4 py-3 text-slate-400 text-xs">{j.node_name}</td>
                    <td className="px-4 py-3 font-mono text-xs text-slate-300">
                      {j.encoder_used || j.backend_used || '--'}
                    </td>
                    <td className="px-4 py-3">
                      <span className={`inline-flex items-center gap-1 px-2 py-0.5 rounded-full text-xs border ${statusColor(j.status)}`}>
                        {j.status === 'completed' && <CheckCircle2 className="w-3 h-3" />}
                        {j.status === 'skipped' && <SkipForward className="w-3 h-3" />}
                        {statusLabel(j.status)}
                      </span>
                    </td>
                    <td className="px-4 py-3 text-right font-mono text-xs tabular-nums">
                      {j.output_size > 0 ? (
                        <div>
                          <span className="text-slate-400">{formatBytes(j.original_size)}</span>
                          <span className="mx-1 text-slate-600">→</span>
                          <span className="text-slate-200">{formatBytes(j.output_size)}</span>
                          {j.saved_bytes > 0 && (
                            <span className="ml-2 text-emerald-400">
                              (-{((j.saved_bytes / Math.max(1, j.original_size)) * 100).toFixed(0)}%)
                            </span>
                          )}
                        </div>
                      ) : j.sample?.ran ? (
                        <span className="text-indigo-300">
                          Sample est: {j.sample.projected_savings_pct.toFixed(1)}%
                        </span>
                      ) : (
                        <span className="text-slate-500">--</span>
                      )}
                    </td>
                    <td className="px-4 py-3 text-right text-xs text-slate-500">
                      {formatRelativeTime(j.finished_at || j.created_at)}
                    </td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </div>
      </div>
    </div>
  );
}

function ActiveJobCard({ job, onCancel }: { job: Job; onCancel: () => void }) {
  const pct = Math.min(100, Math.max(0, job.progress_pct || 0));
  return (
    <div className="card p-4 space-y-3 border-cyan-500/25">
      <div className="flex items-start justify-between gap-3">
        <div className="min-w-0">
          <div className="font-semibold text-slate-100 truncate" title={job.rel_path}>
            {job.file_name || job.rel_path}
          </div>
          <div className="mt-1 flex flex-wrap items-center gap-2 text-xs text-slate-400">
            <span>{job.node_name}</span>
            <span>·</span>
            <span className="inline-flex items-center gap-1 font-mono text-cyan-300 bg-cyan-500/10 border border-cyan-500/20 px-1.5 py-0.5 rounded">
              {job.is_hw_accel ? <Zap className="w-3 h-3" /> : <Cpu className="w-3 h-3" />}
              {job.encoder_used || job.backend_used || 'copy'}
              {job.quality_used > 0 ? ` q=${job.quality_used}` : ''}
            </span>
            <span className={`px-2 py-0.5 rounded-full border text-[11px] ${statusColor(job.status)}`}>
              {job.stage ? job.stage.replace('_', ' ') : statusLabel(job.status)}
            </span>
          </div>
        </div>
        <button
          onClick={onCancel}
          title="Cancel job"
          className="text-slate-400 hover:text-rose-400 transition p-1"
        >
          <XCircle className="w-4 h-4" />
        </button>
      </div>

      {/* Progress bar */}
      <div className="space-y-1.5">
        <div className="h-2 w-full rounded-full bg-slate-800 overflow-hidden">
          <div
            className="h-full rounded-full bg-gradient-to-r from-cyan-500 to-emerald-400 transition-all duration-500"
            style={{ width: `${pct}%` }}
          />
        </div>
        <div className="flex items-center justify-between text-xs font-mono tabular-nums text-slate-300">
          <span>{pct.toFixed(1)}%</span>
          <div className="flex items-center gap-3 text-slate-400">
            {job.fps > 0 && <span>{job.fps.toFixed(0)} fps</span>}
            {job.speed > 0 && <span className="text-cyan-300">{job.speed.toFixed(2)}x</span>}
            {job.eta_sec > 0 && <span>ETA {formatDuration(job.eta_sec)}</span>}
          </div>
        </div>
      </div>

      {job.sample?.ran && (
        <div className="text-xs text-slate-400 bg-slate-950/70 rounded-lg px-3 py-1.5 flex items-center justify-between font-mono">
          <span>Sample prediction: {formatBytes(job.sample.projected_total_bytes)}</span>
          <span className="text-emerald-400">
            est -{job.sample.projected_savings_pct.toFixed(1)}%
            {job.sample.avg_ssim ? ` · SSIM ${job.sample.avg_ssim.toFixed(4)}` : ''}
            {job.sample.avg_vmaf ? ` · VMAF ${job.sample.avg_vmaf.toFixed(1)}` : ''}
          </span>
        </div>
      )}
    </div>
  );
}
