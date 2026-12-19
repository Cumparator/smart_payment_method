import { apiFetch } from './clients';

export interface ChannelStats {
  attempts: number;
  approved: number;
  declined: number;
  channel_errors: number;
  started: number;
  unknown: number;
  cancelled: number;
  in_flight: number;
}

export interface ChannelOverview {
  id: string;
  name: string;
  status: string;
  enabled: boolean;
  down: boolean;
  in_schedule: boolean;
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