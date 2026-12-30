import { useCallback, useEffect, useState } from 'react';
import {
  FolderKanban,
  LayoutDashboard,
  Server,
  Settings,
  Sliders,
  Zap,
} from 'lucide-react';
import { api } from './api';
import { DashboardPage } from './pages/DashboardPage';
import { LibrariesPage } from './pages/LibrariesPage';
import { NodesPage } from './pages/NodesPage';
import { ProfilesPage } from './pages/ProfilesPage';
import { SettingsPage } from './pages/SettingsPage';
import type { DashboardStats, Job } from './types';

type Tab = 'dashboard' | 'libraries' | 'profiles' | 'nodes' | 'settings';

export function App() {
  const [tab, setTab] = useState<Tab>('dashboard');
  const [stats, setStats] = useState<DashboardStats | null>(null);
  const [wsOnline, setWsOnline] = useState(false);
  const [appVersion, setAppVersion] = useState('dev');

  const refreshDashboard = useCallback(async () => {
    try {
      const data = await api.getDashboard();
      setStats(data);
    } catch {
      // ignore transient network errors
    }
  }, []);

  useEffect(() => {
    refreshDashboard();
    fetch('/api/health')
      .then((r) => r.json())
      .then((d) => {
        if (d?.version) setAppVersion(d.version);
      })
      .catch(() => {});
    const interval = setInterval(refreshDashboard, 6000);

    const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
    let ws: WebSocket | null = null;
    let closed = false;

    const connect = () => {
      if (closed) return;
      ws = new WebSocket(`${proto}//${window.location.host}/api/ws`);
      ws.onopen = () => setWsOnline(true);
      ws.onclose = () => {
        setWsOnline(false);
        if (!closed) setTimeout(connect, 3000);
      };
      ws.onmessage = (ev) => {
        try {
          const msg = JSON.parse(ev.data);
          if (msg.type === 'job_progress' && msg.payload) {
            const updatedJob = msg.payload as Job;
            setStats((prev) => {
              if (!prev) return prev;
              const exists = prev.active_jobs.some((j) => j.id === updatedJob.id);
              const active = exists
                ? prev.active_jobs.map((j) => (j.id === updatedJob.id ? updatedJob : j))
                : [updatedJob, ...prev.active_jobs];
              return { ...prev, active_jobs: active };
            });
          } else {
            refreshDashboard();
          }
        } catch {
          // ignore
        }
      };
    };

    connect();
    return () => {
      closed = true;
      clearInterval(interval);
      ws?.close();
    };
  }, [refreshDashboard]);

  const navItems: { id: Tab; label: string; icon: typeof LayoutDashboard; badge?: number }[] = [
    { id: 'dashboard', label: 'Dashboard', icon: LayoutDashboard, badge: stats?.active_jobs.length || 0 },
    { id: 'libraries', label: 'Libraries & Files', icon: FolderKanban, badge: stats?.queued_files || 0 },
    { id: 'profiles', label: 'Profiles', icon: Sliders },
    { id: 'nodes', label: 'Worker Nodes', icon: Server, badge: stats?.online_nodes || 0 },
    { id: 'settings', label: 'Settings', icon: Settings },
  ];

  return (
    <div className="min-h-screen flex flex-col md:flex-row">
      {/* Sidebar */}
      <aside className="w-full md:w-64 shrink-0 border-b md:border-b-0 md:border-r border-slate-800/90 bg-slate-950/95 flex flex-col">
        <div className="p-5 border-b border-slate-800/80 flex items-center justify-between">
          <div className="flex items-center gap-2.5">
            <div className="w-9 h-9 rounded-xl bg-gradient-to-br from-cyan-400 to-emerald-400 flex items-center justify-center text-slate-950 shadow-lg shadow-cyan-500/20">
              <Zap className="w-5 h-5 stroke-[2.5]" />
            </div>
            <div>
              <div className="font-bold text-lg leading-none tracking-tight text-white">Muxarr</div>
              <div className="text-[11px] text-slate-400 mt-0.5">Single-Pass Optimizer</div>
            </div>
          </div>
        </div>

        <nav className="p-3 flex md:flex-col gap-1 overflow-x-auto flex-1">
          {navItems.map((item) => {
            const Icon = item.icon;
            const active = tab === item.id;
            return (
              <button
                key={item.id}
                onClick={() => setTab(item.id)}
                className={`flex items-center justify-between gap-2.5 px-3.5 py-2.5 rounded-lg text-sm font-medium transition whitespace-nowrap ${
                  active
                    ? 'bg-cyan-500/15 text-cyan-300 border border-cyan-500/30'
                    : 'text-slate-400 hover:text-slate-100 hover:bg-slate-900 border border-transparent'
                }`}
              >
                <span className="flex items-center gap-2.5">
                  <Icon className="w-4 h-4" />
                  {item.label}
                </span>
                {item.badge !== undefined && item.badge > 0 && (
                  <span className="text-[11px] font-mono px-1.5 py-0.5 rounded-full bg-slate-800 text-slate-200">
                    {item.badge}
                  </span>
                )}
              </button>
            );
          })}
        </nav>

        <div className="hidden md:flex items-center justify-between px-4 py-3 border-t border-slate-800/80 text-xs text-slate-500">
          <span className="flex items-center gap-2">
            <span className={`w-2 h-2 rounded-full ${wsOnline ? 'bg-emerald-400' : 'bg-amber-400'}`} />
            {wsOnline ? 'Live Stream' : 'Reconnecting'}
          </span>
          <span className="font-mono">v{appVersion}</span>
        </div>
      </aside>

      {/* Main Content */}
      <main className="flex-1 min-w-0 p-5 md:p-8 max-w-7xl mx-auto w-full">
        {tab === 'dashboard' && <DashboardPage stats={stats} onRefresh={refreshDashboard} />}
        {tab === 'libraries' && <LibrariesPage />}
        {tab === 'profiles' && <ProfilesPage />}
        {tab === 'nodes' && <NodesPage />}
        {tab === 'settings' && <SettingsPage />}
      </main>
    </div>
  );
}
