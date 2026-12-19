import { apiFetch } from './clients';

export interface StrategyMetric {
  strategy: string;
  label: string;
  success_rate: number;
  avg_fee_cents: number;
  avg_latency_ms: number;
  timeout_rate: number;
}

export interface TimeSeriesPoint {
  time: string;
  cheapest: number | null;
  expected_cost: number | null;
}

export interface ExperimentResult {
  seeds: number;
  metrics: StrategyMetric[];
  series: TimeSeriesPoint[];
}

export function runExperiment(seeds = 30) {
  return apiFetch<ExperimentResult>('/experiments/run', {
    method: 'POST',
    body: JSON.stringify({ seeds }),
  });
}