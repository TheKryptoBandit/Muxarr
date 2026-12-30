import { useEffect, useState } from 'react';
import {
  Eye,
  FolderPlus,
  Pencil,
  RefreshCw,
  RotateCcw,
  Search,
  SkipForward,
  Trash2,
  X,
  Film,
  Sparkles,
} from 'lucide-react';
import { api } from '../api';
import { formatBytes, formatDuration, formatRelativeTime, statusColor, statusLabel } from '../format';
import type { Library, MediaFile, Profile } from '../types';

export function LibrariesPage() {
  const [libraries, setLibraries] = useState<Library[]>([]);
  const [profiles, setProfiles] = useState<Profile[]>([]);
  const [files, setFiles] = useState<MediaFile[]>([]);
  const [totalFiles, setTotalFiles] = useState(0);

  const [selectedLib, setSelectedLib] = useState('');
  const [statusFilter, setStatusFilter] = useState('all');
  const [search, setSearch] = useState('');
  const [showAdd, setShowAdd] = useState(false);
  const [editingLib, setEditingLib] = useState<Library | null>(null);
  const [inspectFile, setInspectFile] = useState<MediaFile | null>(null);
  const [error, setError] = useState('');

  // New library form
  const [newName, setNewName] = useState('');
  const [newPath, setNewPath] = useState('');
  const [newProfileId, setNewProfileId] = useState('');
  const [newInterval, setNewInterval] = useState(60);

  const loadMeta = async () => {
    const [libs, profs] = await Promise.all([api.listLibraries(), api.listProfiles()]);
    setLibraries(libs);
    setProfiles(profs);
    if (!newProfileId && profs.length > 0) {
      setNewProfileId(profs[0].id);
    }
  };

  const loadFiles = async () => {
    const res = await api.listFiles({
      library_id: selectedLib || undefined,
      status: statusFilter,
      search: search.trim() || undefined,
      limit: 100,
    });
    setFiles(res.files || []);
    setTotalFiles(res.total || 0);
  };

  useEffect(() => {
    loadMeta();
  }, []);

  useEffect(() => {
    loadFiles();
  }, [selectedLib, statusFilter, search]);

  const handleCreateLibrary = async (e: React.FormEvent) => {
    e.preventDefault();
    setError('');
    try {
      await api.createLibrary({
        name: newName.trim(),
        path: newPath.trim(),
        profile_id: newProfileId,
        enabled: true,
        scan_interval_min: newInterval,
      });
      setNewName('');
      setNewPath('');
      setShowAdd(false);
      await loadMeta();
      setTimeout(loadFiles, 800);
    } catch (err) {
      setError((err as Error).message);
    }
  };

  const handleUpdateLibrary = async (e: React.FormEvent) => {
    e.preventDefault();
    if (!editingLib) return;
    setError('');
    try {
      await api.updateLibrary(editingLib.id, editingLib);
      setEditingLib(null);
      await loadMeta();
      setTimeout(loadFiles, 800);
    } catch (err) {
      setError((err as Error).message);
    }
  };

  const handleScan = async (id: string) => {
    await api.scanLibrary(id);
    setTimeout(() => {
      loadMeta();
      loadFiles();
    }, 1000);
  };

  const handleDeleteLib = async (id: string) => {
    if (!confirm('Remove this library from Muxarr? (No media files on disk will be deleted.)')) return;
    await api.deleteLibrary(id);
    if (selectedLib === id) setSelectedLib('');
    await loadMeta();
    await loadFiles();
  };

  const openInspector = async (id: string) => {
    const full = await api.getFile(id);
    setInspectFile(full);
  };

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div>
          <h1 className="text-2xl font-bold tracking-tight text-white">Libraries &amp; Files</h1>
          <p className="text-sm text-slate-400">
            Incremental SQLite scanner skips unchanged media in milliseconds
          </p>
        </div>
        <button onClick={() => setShowAdd(true)} className="btn-primary">
          <FolderPlus className="w-4 h-4" />
          Add Library
        </button>
      </div>

      {/* Add Library Modal */}
      {showAdd && (
        <div className="card p-5 border-cyan-500/30 space-y-4">
          <div className="flex items-center justify-between">
            <h2 className="font-semibold text-white">Add Media Library</h2>
            <button onClick={() => setShowAdd(false)} className="text-slate-400 hover:text-white">
              <X className="w-4 h-4" />
            </button>
          </div>
          {error && <div className="text-sm text-rose-400">{error}</div>}
          <form onSubmit={handleCreateLibrary} className="grid grid-cols-1 md:grid-cols-2 gap-4">
            <div>
              <label className="block text-xs text-slate-400 mb-1">Library Name</label>
              <input
                className="input w-full"
                placeholder="e.g. Movies, TV Shows"
                value={newName}
                onChange={(e) => setNewName(e.target.value)}
                required
              />
            </div>
            <div>
              <label className="block text-xs text-slate-400 mb-1">Directory Path (Server Path)</label>
              <input
                className="input w-full font-mono"
                placeholder="e.g. /media/movies or D:\Media\Movies"
                value={newPath}
                onChange={(e) => setNewPath(e.target.value)}
                required
              />
            </div>
            <div>
              <label className="block text-xs text-slate-400 mb-1">Optimization Profile</label>
              <select
                className="input w-full"
                value={newProfileId}
                onChange={(e) => setNewProfileId(e.target.value)}
              >
                {profiles.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name} {p.safety.dry_run ? '(Dry Run)' : ''}
                  </option>
                ))}
              </select>
            </div>
            <div>
              <label className="block text-xs text-slate-400 mb-1">Incremental Scan Interval (minutes)</label>
              <input
                type="number"
                min={5}
                className="input w-full"
                value={newInterval}
                onChange={(e) => setNewInterval(Number(e.target.value))}
              />
            </div>
            <div className="md:col-span-2 flex justify-end gap-2">
              <button type="button" onClick={() => setShowAdd(false)} className="btn-secondary">
                Cancel
              </button>
              <button type="submit" className="btn-primary">
                Create &amp; Scan
              </button>
            </div>
          </form>
        </div>
      )}

      {/* Edit Library Modal */}
      {editingLib && (
        <div className="card p-5 border-cyan-500/30 space-y-4">
          <div className="flex items-center justify-between">
            <h2 className="font-semibold text-white">Edit Library — {editingLib.name}</h2>
            <button onClick={() => setEditingLib(null)} className="text-slate-400 hover:text-white">
              <X className="w-4 h-4" />
            </button>
          </div>
          {error && <div className="text-sm text-rose-400">{error}</div>}
          <form onSubmit={handleUpdateLibrary} className="grid grid-cols-1 md:grid-cols-2 gap-4">
            <div>
              <label className="block text-xs text-slate-400 mb-1">Library Name</label>
              <input
                className="input w-full"
                value={editingLib.name}
                onChange={(e) => setEditingLib({ ...editingLib, name: e.target.value })}
                required
              />
            </div>
            <div>
              <label className="block text-xs text-slate-400 mb-1">Directory Path</label>
              <input
                className="input w-full font-mono"
                value={editingLib.path}
                onChange={(e) => setEditingLib({ ...editingLib, path: e.target.value })}
                required
              />
            </div>
            <div>
              <label className="block text-xs text-slate-400 mb-1">Optimization Profile</label>
              <select
                className="input w-full"
                value={editingLib.profile_id}
                onChange={(e) => setEditingLib({ ...editingLib, profile_id: e.target.value })}
              >
                {profiles.map((p) => (
                  <option key={p.id} value={p.id}>
                    {p.name} {p.safety.dry_run ? '(Dry Run)' : ''}
                  </option>
                ))}
              </select>
            </div>
            <div>
              <label className="block text-xs text-slate-400 mb-1">Scan Interval (minutes)</label>
              <input
                type="number"
                min={5}
                className="input w-full"
                value={editingLib.scan_interval_min}
                onChange={(e) => setEditingLib({ ...editingLib, scan_interval_min: Number(e.target.value) })}
              />
            </div>
            <div className="md:col-span-2 flex items-center justify-between">
              <label className="flex items-center gap-2 text-xs text-slate-300 cursor-pointer">
                <input
                  type="checkbox"
                  checked={editingLib.enabled}
                  onChange={(e) => setEditingLib({ ...editingLib, enabled: e.target.checked })}
                />
                Library Enabled
              </label>
              <div className="flex gap-2">
                <button type="button" onClick={() => setEditingLib(null)} className="btn-secondary">
                  Cancel
                </button>
                <button type="submit" className="btn-primary">
                  Save &amp; Re-evaluate
                </button>
              </div>
            </div>
          </form>
        </div>
      )}

      {/* Library Cards */}
      <div className="grid grid-cols-1 md:grid-cols-2 xl:grid-cols-3 gap-4">
        {libraries.length === 0 ? (
          <div className="card p-8 col-span-full text-center text-slate-400 text-sm">
            No libraries configured yet. Click <span className="text-cyan-400 font-medium">Add Library</span> to index your first media folder.
          </div>
        ) : (
          libraries.map((lib) => (
            <div
              key={lib.id}
              onClick={() => setSelectedLib(selectedLib === lib.id ? '' : lib.id)}
              className={`card p-4 cursor-pointer transition space-y-3 ${
                selectedLib === lib.id ? 'border-cyan-500/60 ring-1 ring-cyan-500/30' : 'hover:border-slate-700'
              }`}
            >
              <div className="flex items-start justify-between gap-2">
                <div className="min-w-0">
                  <div className="font-semibold text-white truncate">{lib.name}</div>
                  <div className="text-xs font-mono text-slate-400 truncate mt-0.5" title={lib.path}>
                    {lib.path}
                  </div>
                </div>
                <div className="flex items-center gap-1" onClick={(e) => e.stopPropagation()}>
                  <button
                    onClick={() => setEditingLib(lib)}
                    title="Edit Library & Profile"
                    className="p-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-slate-300"
                  >
                    <Pencil className="w-3.5 h-3.5" />
                  </button>
                  <button
                    onClick={() => handleScan(lib.id)}
                    title="Scan Now"
                    className="p-1.5 rounded-lg bg-slate-800 hover:bg-slate-700 text-cyan-300"
                  >
                    <RefreshCw className="w-3.5 h-3.5" />
                  </button>
                  <button
                    onClick={() => handleDeleteLib(lib.id)}
                    title="Delete Library"
                    className="p-1.5 rounded-lg bg-slate-800 hover:bg-rose-500/20 text-slate-400 hover:text-rose-300"
                  >
                    <Trash2 className="w-3.5 h-3.5" />
                  </button>
                </div>
              </div>

              <div className="text-xs text-cyan-300/90 flex items-center gap-1.5">
                <Sparkles className="w-3.5 h-3.5" />
                <span>{lib.profile_name || lib.profile_id}</span>
              </div>

              <div className="grid grid-cols-3 gap-2 pt-2 border-t border-slate-800/80 text-xs font-mono">
                <div>
                  <div className="text-slate-500">Files</div>
                  <div className="text-slate-200 font-semibold">{lib.file_count}</div>
                </div>
                <div>
                  <div className="text-slate-500">Queued</div>
                  <div className="text-amber-300 font-semibold">{lib.queued_count}</div>
                </div>
                <div>
                  <div className="text-slate-500">Saved</div>
                  <div className="text-emerald-400 font-semibold">{formatBytes(lib.saved_bytes)}</div>
                </div>
              </div>

              <div className="text-[11px] text-slate-500 flex justify-between">
                <span>Last scan: {formatRelativeTime(lib.last_scan_at)}</span>
                {lib.last_scan_duration_ms > 0 && <span>{lib.last_scan_duration_ms}ms</span>}
              </div>
            </div>
          ))
        )}
      </div>

      {/* File Table */}
      <div className="card overflow-hidden">
        <div className="p-4 border-b border-slate-800/80 flex flex-wrap items-center justify-between gap-3">
          <div className="flex flex-wrap items-center gap-1.5">
            {['all', 'queued', 'processing', 'completed', 'skipped_optimal', 'skipped_low_savings', 'dry_run_passed', 'failed'].map((st) => (
              <button
                key={st}
                onClick={() => setStatusFilter(st)}
                className={`px-2.5 py-1 rounded-lg text-xs font-medium transition ${
                  statusFilter === st
                    ? 'bg-cyan-500/20 text-cyan-300 border border-cyan-500/40'
                    : 'bg-slate-900 text-slate-400 border border-slate-800 hover:text-slate-200'
                }`}
              >
                {st === 'all' ? 'All' : statusLabel(st)}
              </button>
            ))}
          </div>

          <div className="relative w-full sm:w-64">
            <Search className="w-4 h-4 text-slate-500 absolute left-3 top-2.5" />
            <input
              className="input w-full pl-9 py-1.5 text-xs"
              placeholder="Filter files..."
              value={search}
              onChange={(e) => setSearch(e.target.value)}
            />
          </div>
        </div>

        <div className="overflow-x-auto">
          <table className="w-full text-left text-sm">
            <thead className="bg-slate-950/60 text-xs uppercase text-slate-400">
              <tr>
                <th className="px-4 py-3 font-medium">Media File</th>
                <th className="px-4 py-3 font-medium">Stream</th>
                <th className="px-4 py-3 font-medium">Status</th>
                <th className="px-4 py-3 font-medium text-right">Size / Saved</th>
                <th className="px-4 py-3 font-medium text-right">Actions</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-800/60">
              {files.length === 0 ? (
                <tr>
                  <td colSpan={5} className="px-4 py-8 text-center text-slate-500">
                    No files match this filter.
                  </td>
                </tr>
              ) : (
                files.map((f) => (
                  <tr key={f.id} className="hover:bg-slate-800/30">
                    <td className="px-4 py-3 max-w-md">
                      <div className="font-medium text-slate-200 truncate" title={f.rel_path}>
                        {f.rel_path}
                      </div>
                      <div className="text-xs text-slate-500 flex items-center gap-2">
                        <span>{f.library_name}</span>
                        <span>·</span>
                        <span>{formatDuration(f.duration_sec)}</span>
                        {f.error_msg ? (
                          <span className="text-rose-400 truncate max-w-xs">· {f.error_msg}</span>
                        ) : f.plan?.reasons?.[0] ? (
                          <span className="text-slate-400 truncate max-w-xs" title={f.plan.reasons.join(' | ')}>
                            · {f.plan.reasons[0]}
                          </span>
                        ) : null}
                      </div>
                    </td>
                    <td className="px-4 py-3 font-mono text-xs">
                      <div className="flex items-center gap-1.5">
                        <span className="px-1.5 py-0.5 rounded bg-slate-800 text-slate-200 uppercase">
                          {f.video_codec || '?'}
                        </span>
                        <span className="text-slate-400">{f.resolution}</span>
                        {f.is_hdr && (
                          <span className="px-1.5 py-0.5 rounded bg-amber-500/15 text-amber-300 border border-amber-500/30 text-[10px]">
                            HDR
                          </span>
                        )}
                      </div>
                    </td>
                    <td className="px-4 py-3">
                      <span className={`inline-flex px-2 py-0.5 rounded-full text-xs border ${statusColor(f.status)}`}>
                        {statusLabel(f.status)}
                      </span>
                    </td>
                    <td className="px-4 py-3 text-right font-mono text-xs tabular-nums">
                      <div className="text-slate-200">{formatBytes(f.size_bytes)}</div>
                      {f.saved_bytes > 0 && (
                        <div className="text-emerald-400">saved {formatBytes(f.saved_bytes)}</div>
                      )}
                    </td>
                    <td className="px-4 py-3 text-right">
                      <div className="inline-flex items-center gap-1">
                        <button
                          onClick={() => openInspector(f.id)}
                          title="Inspect Streams & Single-Pass Command"
                          className="p-1.5 rounded bg-slate-800 hover:bg-slate-700 text-cyan-300"
                        >
                          <Eye className="w-3.5 h-3.5" />
                        </button>
                        <button
                          onClick={async () => {
                            await api.requeueFile(f.id);
                            loadFiles();
                          }}
                          title="Requeue"
                          className="p-1.5 rounded bg-slate-800 hover:bg-slate-700 text-slate-300"
                        >
                          <RotateCcw className="w-3.5 h-3.5" />
                        </button>
                        <button
                          onClick={async () => {
                            await api.skipFile(f.id);
                            loadFiles();
                          }}
                          title="Mark Skipped"
                          className="p-1.5 rounded bg-slate-800 hover:bg-slate-700 text-slate-400"
                        >
                          <SkipForward className="w-3.5 h-3.5" />
                        </button>
                      </div>
                    </td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </div>
        <div className="px-4 py-2.5 border-t border-slate-800/80 text-xs text-slate-500">
          Showing {files.length} of {totalFiles} indexed files
        </div>
      </div>

      {/* File Inspector Modal */}
      {inspectFile && (
        <div className="fixed inset-0 z-50 bg-slate-950/80 backdrop-blur-sm flex items-center justify-center p-4">
          <div className="card max-w-4xl w-full max-h-[88vh] overflow-y-auto p-6 space-y-5 border-slate-700">
            <div className="flex items-start justify-between gap-4">
              <div>
                <div className="flex items-center gap-2">
                  <Film className="w-5 h-5 text-cyan-400" />
                  <h3 className="font-bold text-white text-lg break-all">{inspectFile.rel_path}</h3>
                </div>
                <p className="text-xs text-slate-400 font-mono mt-1">{inspectFile.abs_path}</p>
              </div>
              <button onClick={() => setInspectFile(null)} className="text-slate-400 hover:text-white">
                <X className="w-5 h-5" />
              </button>
            </div>

            {inspectFile.plan && (
              <div className="space-y-2">
                <h4 className="text-xs font-semibold uppercase tracking-wider text-cyan-400">
                  Single-Pass FFmpeg Plan ({inspectFile.plan.action.toUpperCase()})
                </h4>
                <ul className="list-disc list-inside text-xs text-slate-300 space-y-1">
                  {inspectFile.plan.reasons.map((r, i) => (
                    <li key={i}>{r}</li>
                  ))}
                </ul>
                <pre className="bg-slate-950 border border-slate-800 rounded-lg p-3 text-xs font-mono text-cyan-200 overflow-x-auto whitespace-pre-wrap break-all">
                  ffmpeg {inspectFile.plan.command_preview}
                </pre>
              </div>
            )}

            {inspectFile.sample?.ran && (
              <div className="space-y-2">
                <h4 className="text-xs font-semibold uppercase tracking-wider text-amber-400">
                  Pre-Encode Sample Test ({inspectFile.sample.elapsed_ms}ms)
                </h4>
                <div className="grid grid-cols-2 sm:grid-cols-4 gap-3 text-xs font-mono bg-slate-950/80 p-3 rounded-lg border border-slate-800">
                  <div>
                    <div className="text-slate-500">Projected Size</div>
                    <div className="text-white">{formatBytes(inspectFile.sample.projected_total_bytes)}</div>
                  </div>
                  <div>
                    <div className="text-slate-500">Projected Savings</div>
                    <div className={inspectFile.sample.pass ? 'text-emerald-400' : 'text-amber-400'}>
                      {inspectFile.sample.projected_savings_pct.toFixed(1)}%
                    </div>
                  </div>
                  <div>
                    <div className="text-slate-500">Decision</div>
                    <div className="text-cyan-300">{inspectFile.sample.decision}</div>
                  </div>
                  <div>
                    <div className="text-slate-500">Quality</div>
                    <div className="text-white">
                      q={inspectFile.sample.quality_used}
                      {inspectFile.sample.avg_ssim ? ` · SSIM ${inspectFile.sample.avg_ssim}` : ''}
                      {inspectFile.sample.avg_vmaf ? ` · VMAF ${inspectFile.sample.avg_vmaf}` : ''}
                    </div>
                  </div>
                </div>
              </div>
            )}

            {inspectFile.probe && (
              <div className="space-y-2">
                <h4 className="text-xs font-semibold uppercase tracking-wider text-slate-400">
                  FFprobe Streams ({inspectFile.probe.streams.length})
                </h4>
                <div className="overflow-x-auto border border-slate-800 rounded-lg">
                  <table className="w-full text-xs text-left font-mono">
                    <thead className="bg-slate-950 text-slate-400">
                      <tr>
                        <th className="px-3 py-2">#</th>
                        <th className="px-3 py-2">Type</th>
                        <th className="px-3 py-2">Codec</th>
                        <th className="px-3 py-2">Lang</th>
                        <th className="px-3 py-2">Details</th>
                      </tr>
                    </thead>
                    <tbody className="divide-y divide-slate-800/70">
                      {inspectFile.probe.streams.map((s) => (
                        <tr key={s.index}>
                          <td className="px-3 py-2 text-slate-500">0:{s.index}</td>
                          <td className="px-3 py-2 text-cyan-300">{s.codec_type}</td>
                          <td className="px-3 py-2 text-white">{s.codec_name}</td>
                          <td className="px-3 py-2 text-slate-300">{s.language || 'und'}</td>
                          <td className="px-3 py-2 text-slate-400">
                            {s.codec_type === 'video' &&
                              (s.attached_pic
                                ? 'Attached Cover Art'
                                : `${s.width}x${s.height} · ${s.bit_depth || 8}-bit ${s.is_hdr ? `· ${s.hdr_format}` : ''}`)}
                            {s.codec_type === 'audio' && `${s.channels}ch ${s.channel_layout || ''} ${s.title ? `· ${s.title}` : ''}`}
                            {s.codec_type === 'subtitle' &&
                              `${s.is_image_subtitle ? 'Image' : 'Text'} ${s.forced ? '· Forced' : ''} ${s.title ? `· ${s.title}` : ''}`}
                          </td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              </div>
            )}
          </div>
        </div>
      )}
    </div>
  );
}
