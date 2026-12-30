export function formatBytes(bytes: number): string {
  if (!bytes || bytes === 0) return '0 B';
  const sign = bytes < 0 ? '-' : '';
  const abs = Math.abs(bytes);
  const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'];
  const i = Math.min(Math.floor(Math.log(abs) / Math.log(1024)), units.length - 1);
  const val = abs / Math.pow(1024, i);
  return `${sign}${val >= 100 ? val.toFixed(0) : val >= 10 ? val.toFixed(1) : val.toFixed(2)} ${units[i]}`;
}

export function formatDuration(sec: number): string {
  if (!sec || sec <= 0) return '--';
  const h = Math.floor(sec / 3600);
  const m = Math.floor((sec % 3600) / 60);
  const s = Math.floor(sec % 60);
  if (h > 0) return `${h}h ${m}m`;
  if (m > 0) return `${m}m ${s}s`;
  return `${s}s`;
}

export function formatRelativeTime(iso?: string): string {
  if (!iso) return 'Never';
  const diff = Math.max(0, (Date.now() - new Date(iso).getTime()) / 1000);
  if (diff < 60) return `${Math.floor(diff)}s ago`;
  if (diff < 3600) return `${Math.floor(diff / 60)}m ago`;
  if (diff < 86400) return `${Math.floor(diff / 3600)}h ago`;
  return `${Math.floor(diff / 86400)}d ago`;
}

export function statusColor(status: string): string {
  switch (status) {
    case 'completed':
      return 'bg-emerald-500/15 text-emerald-300 border-emerald-500/30';
    case 'processing':
    case 'transcoding':
    case 'verifying':
    case 'uploading':
      return 'bg-cyan-500/15 text-cyan-300 border-cyan-500/30';
    case 'sampling':
      return 'bg-amber-500/15 text-amber-300 border-amber-500/30';
    case 'queued':
    case 'pending':
      return 'bg-slate-700/60 text-slate-300 border-slate-600/50';
    case 'skipped':
    case 'skipped_optimal':
    case 'skipped_low_savings':
      return 'bg-indigo-500/15 text-indigo-300 border-indigo-500/30';
    case 'dry_run_passed':
      return 'bg-purple-500/15 text-purple-300 border-purple-500/30';
    case 'failed':
    case 'canceled':
      return 'bg-rose-500/15 text-rose-300 border-rose-500/30';
    default:
      return 'bg-slate-800 text-slate-300 border-slate-700';
  }
}

export function statusLabel(status: string): string {
  switch (status) {
    case 'skipped_optimal':
      return 'Optimal';
    case 'skipped_low_savings':
      return 'Low Savings';
    case 'dry_run_passed':
      return 'Dry Run';
    default:
      return status.replace(/_/g, ' ').replace(/\b\w/g, (c) => c.toUpperCase());
  }
}
