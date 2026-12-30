import type {
  AppSettings,
  DashboardStats,
  Job,
  Library,
  MediaFile,
  MediaServerConfig,
  MediaServerStatus,
  Node,
  Profile,
} from './types';

async function request<T>(path: string, init?: RequestInit): Promise<T> {
  const res = await fetch(path, {
    headers: { 'Content-Type': 'application/json', ...(init?.headers || {}) },
    ...init,
  });
  if (!res.ok) {
    let msg = `HTTP ${res.status}`;
    try {
      const data = await res.json();
      if (data?.error) msg = data.error;
    } catch {
      // ignore
    }
    throw new Error(msg);
  }
  if (res.status === 204) return undefined as T;
  return res.json() as Promise<T>;
}

export const api = {
  getDashboard: () => request<DashboardStats>('/api/dashboard'),

  // Libraries
  listLibraries: () => request<Library[]>('/api/libraries'),
  createLibrary: (lib: Partial<Library>) =>
    request<Library>('/api/libraries', { method: 'POST', body: JSON.stringify(lib) }),
  updateLibrary: (id: string, lib: Partial<Library>) =>
    request<Library>(`/api/libraries/${id}`, { method: 'PUT', body: JSON.stringify(lib) }),
  deleteLibrary: (id: string) => request<void>(`/api/libraries/${id}`, { method: 'DELETE' }),
  scanLibrary: (id: string) => request<void>(`/api/libraries/${id}/scan`, { method: 'POST' }),

  // Files
  listFiles: (params: { library_id?: string; status?: string; search?: string; limit?: number; offset?: number }) => {
    const q = new URLSearchParams();
    if (params.library_id) q.set('library_id', params.library_id);
    if (params.status && params.status !== 'all') q.set('status', params.status);
    if (params.search) q.set('search', params.search);
    if (params.limit) q.set('limit', String(params.limit));
    if (params.offset) q.set('offset', String(params.offset));
    return request<{ files: MediaFile[]; total: number }>(`/api/files?${q.toString()}`);
  },
  getFile: (id: string) => request<MediaFile>(`/api/files/${id}`),
  requeueFile: (id: string) => request<void>(`/api/files/${id}/requeue`, { method: 'POST' }),
  skipFile: (id: string) => request<void>(`/api/files/${id}/skip`, { method: 'POST' }),

  // Profiles
  listProfiles: () => request<Profile[]>('/api/profiles'),
  createProfile: (p: Partial<Profile>) =>
    request<Profile>('/api/profiles', { method: 'POST', body: JSON.stringify(p) }),
  updateProfile: (id: string, p: Profile) =>
    request<Profile>(`/api/profiles/${id}`, { method: 'PUT', body: JSON.stringify(p) }),
  deleteProfile: (id: string) => request<void>(`/api/profiles/${id}`, { method: 'DELETE' }),

  // Nodes
  listNodes: () => request<Node[]>('/api/nodes'),
  updateNode: (id: string, body: Partial<Node>) =>
    request<Node>(`/api/nodes/${id}`, { method: 'PUT', body: JSON.stringify(body) }),
  deleteNode: (id: string) => request<void>(`/api/nodes/${id}`, { method: 'DELETE' }),

  // Jobs
  listJobs: (active = false, limit = 50) =>
    request<Job[]>(`/api/jobs?active=${active ? '1' : '0'}&limit=${limit}`),
  cancelJob: (id: string) => request<void>(`/api/jobs/${id}/cancel`, { method: 'POST' }),

  // Settings
  getSettings: () => request<AppSettings>('/api/settings'),
  updateSettings: (s: AppSettings) =>
    request<AppSettings>('/api/settings', { method: 'PUT', body: JSON.stringify(s) }),
  setPaused: (paused: boolean) =>
    request<AppSettings>('/api/settings/pause', { method: 'POST', body: JSON.stringify({ paused }) }),
  testMediaServer: (cfg: MediaServerConfig) =>
    request<MediaServerStatus>('/api/settings/test-mediaserver', { method: 'POST', body: JSON.stringify(cfg) }),
};
