import { useState } from 'react';
import { useMutation } from '@tanstack/react-query';
import { Play } from 'lucide-react';
import {
  CartesianGrid,
  Legend,
  Line,
  LineChart,
  ResponsiveContainer,
  Tooltip,
  XAxis,
  YAxis,
} from 'recharts';
import { toast } from 'sonner';
import { runExperiment, type ExperimentResult } from '../api/experiments';
import { ChartSkeleton } from '../components/ChartSkeleton';
import { ErrorBanner } from '../components/ErrorBanner';
import { TableSkeleton } from '../components/TableSkeleton';

const INITIAL_DATA: ExperimentResult = {
  seeds: 30,
  series: [
    { time: '10:00', cheapest: 85, expected_cost: 98 },
    { time: '10:05', cheapest: 82, expected_cost: 97 },
    { time: '10:10', cheapest: 40, expected_cost: 95 },
    { time: '10:15', cheapest: 45, expected_cost: 96 },
  ],
  metrics: [
    {
      strategy: 'cheapest',
      label: 'Самый дешёвый',
      success_rate: 63.0,
      avg_fee_cents: 120,
      avg_latency_ms: 1450,
      timeout_rate: 8.5,
    },
    {
      strategy: 'expected_cost',
      label: 'Ожидаемая цена',
      success_rate: 96.5,
      avg_fee_cents: 165,
      avg_latency_ms: 420,
      timeout_rate: 0.9,
    },
  ],
};

export default function Comparison() {
  const [seeds, setSeeds] = useState(30);
  const [result, setResult] = useState<ExperimentResult>(INITIAL_DATA);
  const [isDemo, setIsDemo] = useState(true);

  const runMutation = useMutation({
    mutationFn: () => runExperiment(seeds),
    onSuccess: (data) => {
      setResult(data);
      setIsDemo(false);
      toast.success(`Эксперимент (${data.seeds} seeds) завершён`);
    },
    onError: (err: Error) => {
      toast.error(err.message || 'Не удалось запустить эксперимент');
    },
  });

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div>
          <h2 className="text-xl font-semibold tracking-tight text-zinc-900">
            Сравнение стратегий
          </h2>
          <p className="mt-1 text-sm text-zinc-500">
            {isDemo
              ? 'Демонстрационные данные до первого запуска на сервере'
              : `Результаты последнего запуска (${result.seeds} seeds)`}
          </p>
        </div>

        <div className="flex items-center gap-2">
          <input
            type="number"
            min={1}
            max={1000}
            value={seeds}
            onChange={(e) => setSeeds(Math.min(1000, Math.max(1, Math.trunc(Number(e.target.value)) || 30)))}
            className="w-20 rounded-lg border border-zinc-200 bg-white px-2.5 py-1.5 font-mono text-sm text-zinc-900 focus:border-zinc-400 focus:outline-none"
            title="Количество seeds"
          />
          <button
            type="button"
            disabled={runMutation.isPending}
            onClick={() => runMutation.mutate()}
            className="inline-flex items-center gap-1.5 rounded-lg bg-zinc-900 px-3.5 py-1.5 text-sm font-medium text-white transition-colors hover:bg-zinc-800 disabled:opacity-50"
          >
            <Play className="h-3.5 w-3.5" />
            {runMutation.isPending ? 'Запуск...' : `Запустить (${seeds} seeds)`}
          </button>
        </div>
      </div>

      {runMutation.isError && (
        <ErrorBanner
          title="Не удалось запустить эксперимент"
          message={
            runMutation.error instanceof Error
              ? runMutation.error.message
              : 'Ошибка сервера'
          }
          onRetry={() => runMutation.mutate()}
        />
      )}

      {runMutation.isPending ? (
        <>
          <ChartSkeleton heightClass="h-80" />
          <TableSkeleton rows={2} columns={5} />
        </>
      ) : (
        <>
          <div className="rounded-xl border border-zinc-200/80 bg-white p-6">
            <h3 className="mb-4 text-sm font-semibold text-zinc-900">
              Успешность платежей во времени (%)
            </h3>
            <div className="h-72 w-full">
              <ResponsiveContainer width="100%" height="100%">
                <LineChart data={result.series}>
                  <CartesianGrid strokeDasharray="3 3" stroke="#e4e4e7" />
                  <XAxis dataKey="time" tick={{ fill: '#71717a', fontSize: 12 }} />
                  <YAxis domain={[0, 100]} tick={{ fill: '#71717a', fontSize: 12 }} />
                  <Tooltip
                    contentStyle={{
                      borderRadius: '0.75rem',
                      border: '1px solid #e4e4e7',
                      fontSize: '12px',
                    }}
                  />
                  <Legend wrapperStyle={{ fontSize: '12px' }} />
                  <Line
                    type="monotone"
                    dataKey="cheapest"
                    stroke="#f43f5e"
                    name="Самый дешёвый"
                    strokeWidth={2}
                    dot={{ r: 3 }}
                  />
                  <Line
                    type="monotone"
                    dataKey="expected_cost"
                    stroke="#10b981"
                    name="Ожидаемая цена"
                    strokeWidth={2}
                    dot={{ r: 3 }}
                  />
                </LineChart>
              </ResponsiveContainer>
            </div>
          </div>

          <div className="overflow-hidden rounded-xl border border-zinc-200/80 bg-white">
            <div className="border-b border-zinc-200/80 bg-zinc-50/80 px-5 py-3">
              <h3 className="text-xs font-semibold uppercase tracking-wider text-zinc-500">
                Сводные метрики ({result.seeds} seeds)
              </h3>
            </div>
            <table className="w-full text-left text-sm">
              <thead className="border-b border-zinc-200/80 bg-zinc-50/50 text-xs font-medium uppercase tracking-wider text-zinc-500">
                <tr>
                  <th className="px-5 py-3">Стратегия</th>
                  <th className="px-5 py-3">Успешность</th>
                  <th className="px-5 py-3">Средняя комиссия</th>
                  <th className="px-5 py-3">Средняя задержка</th>
                  <th className="px-5 py-3">Доля таймаутов</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-zinc-100">
                {result.metrics.map((m) => (
                  <tr key={m.strategy} className="transition-colors hover:bg-zinc-50">
                    <td className="px-5 py-3.5 font-medium text-zinc-900">
                      {m.label}
                      <span className="ml-2 font-mono text-xs font-normal text-zinc-400">
                        {m.strategy}
                      </span>
                    </td>
                    <td className="px-5 py-3.5 font-mono text-zinc-900">
                      {m.success_rate.toFixed(1)}%
                    </td>
                    <td className="px-5 py-3.5 font-mono text-zinc-700">
                      {m.avg_fee_cents.toFixed(1)} коп
                    </td>
                    <td className="px-5 py-3.5 font-mono text-zinc-700">
                      {Math.round(m.avg_latency_ms)} мс
                    </td>
                    <td className="px-5 py-3.5 font-mono text-zinc-700">
                      {m.timeout_rate.toFixed(1)}%
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </>
      )}
    </div>
  );
}