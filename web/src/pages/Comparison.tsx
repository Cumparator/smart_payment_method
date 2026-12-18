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
import {
  runExperiment,
  type ExperimentResult,
} from '../api/experiments';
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
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 className="text-2xl font-bold">Сравнение стратегий</h2>
          {isDemo && (
            <p className="mt-0.5 text-xs text-slate-500">
              Показаны демонстрационные данные до запуска эксперимента на сервере
            </p>
          )}
        </div>

        <div className="flex items-center gap-2">
          <input
            type="number"
            min={1}
            max={1000}
            value={seeds}
            onChange={(e) => setSeeds(Math.max(1, Number(e.target.value) || 30))}
            className="w-20 rounded-md border border-slate-300 bg-white px-2.5 py-2 text-sm font-mono"
            title="Количество seeds"
          />
          <button
            type="button"
            disabled={runMutation.isPending}
            onClick={() => runMutation.mutate()}
            className="inline-flex items-center gap-1.5 rounded-md bg-blue-600 px-4 py-2 text-sm font-medium text-white hover:bg-blue-700 disabled:opacity-50"
          >
            <Play className="h-4 w-4" />
            {runMutation.isPending
              ? 'Запуск...'
              : `Запустить эксперимент (${seeds} seeds)`}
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
          <div className="rounded-lg border border-slate-200 bg-white p-6 shadow-sm">
            <h3 className="mb-4 text-lg font-semibold">
              Успешность платежей во времени (%)
            </h3>
            <div className="h-72 w-full">
              <ResponsiveContainer width="100%" height="100%">
                <LineChart data={result.series}>
                  <CartesianGrid strokeDasharray="3 3" />
                  <XAxis dataKey="time" />
                  <YAxis domain={[0, 100]} />
                  <Tooltip />
                  <Legend />
                  <Line
                    type="monotone"
                    dataKey="cheapest"
                    stroke="#ef4444"
                    name="Самый дешёвый"
                    strokeWidth={2}
                  />
                  <Line
                    type="monotone"
                    dataKey="expected_cost"
                    stroke="#22c55e"
                    name="Ожидаемая цена"
                    strokeWidth={2}
                  />
                </LineChart>
              </ResponsiveContainer>
            </div>
          </div>

          <div className="overflow-hidden rounded-lg border border-slate-200 bg-white shadow-sm">
            <div className="border-b bg-slate-50 px-4 py-3">
              <h3 className="text-sm font-semibold text-slate-800">
                Сводные метрики ({result.seeds} seeds)
              </h3>
            </div>
            <table className="w-full text-left text-sm">
              <thead className="border-b bg-slate-50 text-slate-600">
                <tr>
                  <th className="p-4">Стратегия</th>
                  <th className="p-4">Успешность</th>
                  <th className="p-4">Средняя комиссия</th>
                  <th className="p-4">Средняя задержка</th>
                  <th className="p-4">Доля таймаутов</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-slate-100">
                {result.metrics.map((m) => (
                  <tr key={m.strategy} className="hover:bg-slate-50">
                    <td className="p-4 font-medium text-slate-900">
                      {m.label}
                      <span className="ml-2 font-mono text-xs text-slate-400">
                        {m.strategy}
                      </span>
                    </td>
                    <td className="p-4 font-mono">{m.success_rate.toFixed(1)}%</td>
                    <td className="p-4 font-mono">{m.avg_fee_cents} коп</td>
                    <td className="p-4 font-mono">{m.avg_latency_ms} мс</td>
                    <td className="p-4 font-mono">{m.timeout_rate.toFixed(1)}%</td>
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