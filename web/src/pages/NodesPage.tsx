import { useEffect, useState } from 'react';
import {
  Check,
  Copy,
  Cpu,
  Pause,
  Play,
  Server,
  Terminal,
  Trash2,
  Zap,
} from 'lucide-react';
import { api } from '../api';
import { formatRelativeTime } from '../format';
import type { AppSettings, Node } from '../types';

export function NodesPage() {
  const [nodes, setNodes] = useState<Node[]>([]);
  const [settings, setSettings] = useState<AppSettings | null>(null);
  const [copiedKey, setCopiedKey] = useState('');

  const load = async () => {
    const [n, s] = await Promise.all([api.listNodes(), api.getSettings()]);
    setNodes(n);
    setSettings(s);
  };

  useEffect(() => {
    load();
  }, []);

  const updateNode = async (node: Node, patch: Partial<Node>) => {
    await api.updateNode(node.id, {
      name: patch.name ?? node.name,
      gpu_slots: patch.gpu_slots ?? node.gpu_slots,
      cpu_slots: patch.cpu_slots ?? node.cpu_slots,
      paused: patch.paused ?? node.paused,
      transfer_mode: patch.transfer_mode ?? node.transfer_mode,
      path_mappings: patch.path_mappings ?? node.path_mappings,
    });
    await load();
  };

  const deleteNode = async (id: string) => {
    if (!confirm('Remove this worker node record?')) return;
    await api.deleteNode(id);
    await load();
  };

  const copyText = (key: string, text: string) => {
    navigator.clipboard.writeText(text);
    setCopiedKey(key);
    setTimeout(() => setCopiedKey(''), 1800);
  };

  const serverOrigin = window.location.origin;
  const token = settings?.worker_token || '<WORKER_TOKEN>';

  const winCmd = `muxarr.exe --mode=worker --server=${serverOrigin} --token=${token} --gpu-slots=1 --cpu-slots=1 --path-map="/media=Z:\\media"`;
  const dockerIntelCmd = `docker run -d --name muxarr-worker --restart unless-stopped --device /dev/dri:/dev/dri -e MUXARR_MODE=worker -e MUXARR_SERVER_URL=${serverOrigin} -e MUXARR_TOKEN=${token} -e MUXARR_GPU_SLOTS=2 -v /mnt/media:/media -v /tmp/muxarr-scratch:/scratch muxarr:latest`;
  const dockerNvidiaCmd = `docker run -d --name muxarr-worker --restart unless-stopped --gpus all -e MUXARR_MODE=worker -e MUXARR_SERVER_URL=${serverOrigin} -e MUXARR_TOKEN=${token} -e MUXARR_GPU_SLOTS=2 -v /mnt/media:/media -v /tmp/muxarr-scratch:/scratch muxarr:latest`;

  return (
    <div className="space-y-6">
      <div>
        <h1 className="text-2xl font-bold tracking-tight text-white">Worker Cluster</h1>
        <p className="text-sm text-slate-400">
          Smoke-tested hardware encoders across Docker Linux nodes &amp; native Windows/Linux workers
        </p>
      </div>

      {/* Node Cards */}
      <div className="grid grid-cols-1 lg:grid-cols-2 gap-4">
        {nodes.length === 0 ? (
          <div className="card p-8 col-span-full text-center text-slate-400 text-sm">
            No worker nodes registered yet.
          </div>
        ) : (
          nodes.map((node) => {
            const isOnline = node.status !== 'offline';
            return (
              <div key={node.id} className="card p-5 space-y-4">
                <div className="flex items-start justify-between gap-3">
                  <div className="flex items-center gap-3">
                    <div
                      className={`w-10 h-10 rounded-xl flex items-center justify-center border ${
                        isOnline
                          ? 'bg-emerald-500/10 border-emerald-500/30 text-emerald-400'
                          : 'bg-slate-800 border-slate-700 text-slate-500'
                      }`}
                    >
                      <Server className="w-5 h-5" />
                    </div>
                    <div>
                      <div className="flex items-center gap-2">
                        <span className="font-semibold text-white">{node.name}</span>
                        <span className="text-[10px] font-mono uppercase px-1.5 py-0.5 rounded bg-slate-800 text-slate-300">
                          {node.mode}
                        </span>
                        <span
                          className={`text-[10px] font-mono uppercase px-1.5 py-0.5 rounded border ${
                            node.status === 'online'
                              ? 'bg-emerald-500/15 text-emerald-300 border-emerald-500/30'
                              : node.status === 'paused'
                              ? 'bg-amber-500/15 text-amber-300 border-amber-500/30'
                              : 'bg-slate-800 text-slate-400 border-slate-700'
                          }`}
                        >
                          {node.status}
                        </span>
                      </div>
                      <div className="text-xs text-slate-400 font-mono mt-0.5">
                        {node.os}/{node.arch} · {node.capabilities.cpu_cores} cores · Transfer: {node.transfer_mode} · Seen{' '}
                        {formatRelativeTime(node.last_seen_at)}
                      </div>
                    </div>
                  </div>

                  <div className="flex items-center gap-1.5">
                    <button
                      onClick={() => updateNode(node, { paused: !node.paused })}
                      className="btn-secondary text-xs py-1.5 px-2.5"
                      title={node.paused ? 'Resume Node' : 'Pause Node'}
                    >
                      {node.paused ? <Play className="w-3.5 h-3.5" /> : <Pause className="w-3.5 h-3.5" />}
                    </button>
                    {node.mode === 'remote' && (
                      <button
                        onClick={() => deleteNode(node.id)}
                        className="btn-danger text-xs py-1.5 px-2.5"
                        title="Remove Node"
                      >
                        <Trash2 className="w-3.5 h-3.5" />
                      </button>
                    )}
                  </div>
                </div>

                {/* Concurrency Sliders */}
                <div className="grid grid-cols-2 gap-3 bg-slate-950/70 rounded-lg p-3 border border-slate-800/80">
                  <div>
                    <div className="flex justify-between text-xs mb-1">
                      <span className="text-slate-400">GPU Slots</span>
                      <span className="font-mono text-cyan-300">
                        {node.active_gpu} / {node.gpu_slots}
                      </span>
                    </div>
                    <input
                      type="range"
                      min={0}
                      max={6}
                      value={node.gpu_slots}
                      onChange={(e) => updateNode(node, { gpu_slots: Number(e.target.value) })}
                      className="w-full accent-cyan-400"
                    />
                  </div>
                  <div>
                    <div className="flex justify-between text-xs mb-1">
                      <span className="text-slate-400">CPU / Remux Slots</span>
                      <span className="font-mono text-emerald-300">
                        {node.active_cpu} / {node.cpu_slots}
                      </span>
                    </div>
                    <input
                      type="range"
                      min={0}
                      max={6}
                      value={node.cpu_slots}
                      onChange={(e) => updateNode(node, { cpu_slots: Number(e.target.value) })}
                      className="w-full accent-emerald-400"
                    />
                  </div>
                </div>

                {/* Detected Smoke-Tested Encoders */}
                <div>
                  <div className="text-[11px] uppercase tracking-wider text-slate-500 mb-2 flex items-center justify-between">
                    <span>Verified Encoders (Smoke-Tested)</span>
                    <span className="font-mono text-slate-400">
                      {node.capabilities.has_ssim ? 'SSIM ✓' : ''} {node.capabilities.has_vmaf ? 'VMAF ✓' : ''}
                    </span>
                  </div>
                  <div className="flex flex-wrap gap-1.5">
                    {node.capabilities.encoders.map((enc) => (
                      <span
                        key={enc.name}
                        className={`inline-flex items-center gap-1 text-xs font-mono px-2 py-0.5 rounded border ${
                          enc.is_hw
                            ? 'bg-cyan-500/15 text-cyan-200 border-cyan-500/30'
                            : 'bg-slate-800/80 text-slate-300 border-slate-700'
                        }`}
                      >
                        {enc.is_hw ? <Zap className="w-3 h-3 text-cyan-400" /> : <Cpu className="w-3 h-3 text-slate-400" />}
                        {enc.name}
                        {enc.supports_10bit && <span className="text-[10px] text-emerald-300">10b</span>}
                      </span>
                    ))}
                  </div>
                </div>
              </div>
            );
          })
        )}
      </div>

      {/* Add Remote Node Instructions */}
      <div className="card p-6 space-y-4">
        <div className="flex items-center gap-2 text-white font-semibold">
          <Terminal className="w-5 h-5 text-cyan-400" />
          <h2>Attach Additional Worker Nodes</h2>
        </div>
        <p className="text-xs text-slate-400">
          Workers automatically detect Intel QSV/VAAPI, NVIDIA NVENC, AMD AMF, or CPU encoders. If a remote PC doesn&apos;t have
          your NAS mounted, omit <code className="text-cyan-300">--path-map</code> and Muxarr automatically transfers files over HTTP!
        </p>

        <div className="space-y-3">
          <CommandBlock
            title="Windows Native Worker (Zero Docker GPU Passthrough — Intel / NVIDIA / AMD)"
            cmd={winCmd}
            copied={copiedKey === 'win'}
            onCopy={() => copyText('win', winCmd)}
          />
          <CommandBlock
            title="Linux Docker Worker — Intel Quick Sync / VAAPI (/dev/dri)"
            cmd={dockerIntelCmd}
            copied={copiedKey === 'intel'}
            onCopy={() => copyText('intel', dockerIntelCmd)}
          />
          <CommandBlock
            title="Linux Docker Worker — NVIDIA NVENC"
            cmd={dockerNvidiaCmd}
            copied={copiedKey === 'nvidia'}
            onCopy={() => copyText('nvidia', dockerNvidiaCmd)}
          />
        </div>
      </div>
    </div>
  );
}

function CommandBlock({
  title,
  cmd,
  copied,
  onCopy,
}: {
  title: string;
  cmd: string;
  copied: boolean;
  onCopy: () => void;
}) {
  return (
    <div className="space-y-1">
      <div className="flex items-center justify-between">
        <span className="text-xs font-medium text-slate-300">{title}</span>
        <button onClick={onCopy} className="text-xs text-cyan-400 hover:text-cyan-300 inline-flex items-center gap-1">
          {copied ? <Check className="w-3.5 h-3.5" /> : <Copy className="w-3.5 h-3.5" />}
          {copied ? 'Copied' : 'Copy'}
        </button>
      </div>
      <pre className="bg-slate-950 border border-slate-800 rounded-lg p-3 text-xs font-mono text-slate-200 overflow-x-auto">
        {cmd}
      </pre>
    </div>
  );
}
