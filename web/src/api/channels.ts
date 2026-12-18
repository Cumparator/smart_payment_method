import { apiFetch } from './clients';

export interface ChannelStats {
  total?: number;
  approved?: number;
  declined?: number;
  errors?: number;
  timeouts?: number;
}

export interface ChannelOverview {
  id: string;
  name: string;
  status: string;
  enabled: boolean;
  load: number;
  latency_ms: number;
  stats: ChannelStats;
}

export interface CrashResponse {
  id: string;
  down: boolean;
}

export function listChannels() {
  return apiFetch<ChannelOverview[]>('/channels');
}

export function setChannelCrash(id: string, down: boolean) {
  return apiFetch<CrashResponse>(`/channels/${encodeURIComponent(id)}/crash`, {
    method: 'POST',
    body: JSON.stringify({ down }),
  });
}