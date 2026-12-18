import { useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { AlertTriangle, Clock, RefreshCw } from 'lucide-react';
import { toast } from 'sonner';
import { getPayment, type Payment } from '../api/payments';
import { EmptyState } from '../components/EmptyState';
import { ErrorBanner } from '../components/ErrorBanner';
import { TableSkeleton } from '../components/TableSkeleton';

const STORAGE_KEY = 'spm_recent_payment_ids';

type FilterMode = 'ALL' | 'RECONCILING' | 'MANUAL_REVIEW';

function loadRecentIds(): string[] {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    return raw ? (JSON.parse(raw) as string[]) : [];
  } catch {
    return [];
  }
}

function isReconcilingState(state: string) {
  const s = state.toUpperCase();
  return s === 'RECONCILING' || s === 'UNKNOWN' || s === 'PENDING';
}

function isManualReviewState(state: string) {
  return state.toUpperCase() === 'MANUAL_REVIEW';
}

function formatNextRun(nextRunAt: string, state: string) {
  if (isManualReviewState(state) || !nextRunAt) return '—';
  const target = new Date(nextRunAt).getTime();
  if (Number.isNaN(target)) return '—';
  const diffSec = Math.round((target - Date.now()) / 1000);
  if (diffSec <= 0) return 'сейчас';
  if (diffSec < 60) return `через ${diffSec} с`;
  return `через ${Math.round(diffSec / 60)} мин`;
}

export default function Reconciliation() {
  const queryClient = useQueryClient();
  const [filter, setFilter] = useState<FilterMode>('ALL');
  const [recentIds] = useState<string[]>(loadRecentIds);
  const [refreshingId, setRefreshingId] = useState<string | null>(null);

  const { data: payments, isLoading, isError, error, refetch } = useQuery({
    queryKey: ['reconciliation-payments', recentIds],
    queryFn: async () => {
      if (recentIds.length === 0) return [] as Payment[];
      const results = await Promise.allSettled(recentIds.map((id) => getPayment(id)));
      return results
        .filter((r): r is PromiseFulfilledResult<Payment> => r.status === 'fulfilled')
        .map((r) => r.value)
        .filter((p) => isReconcilingState(p.State) || isManualReviewState(p.State));
    },
    refetchInterval: 5_000,
  });

  const filtered = useMemo(() => {
    if (!payments) return [];
    if (filter === 'RECONCILING') return payments.filter((p) => isReconcilingState(p.State));
    if (filter === 'MANUAL_REVIEW') return payments.filter((p) => isManualReviewState(p.State));
    return payments;
  }, [payments, filter]);

  const counts = useMemo(() => {
    const list = payments ?? [];
    return {
      all: list.length,
      reconciling: list.filter((p) => isReconcilingState(p.State)).length,
      manual: list.filter((p) => isManualReviewState(p.State)).length,
    };
  }, [payments]);

  const handleCheckPayment = async (id: string) => {
    setRefreshingId(id);
    try {
      const updated = await getPayment(id);
      queryClient.invalidateQueries({ queryKey: ['reconciliation-payments'] });
      toast.success(`Статус платежа ${id.slice(0, 8)}…: ${updated.State}`);
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Не удалось проверить статус платежа');
    } finally {
      setRefreshingId(null);
    }
  };

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div>
          <h2 className="text-xl font-semibold tracking-tight text-zinc-900">
            Мониторинг сверки
          </h2>
          <p className="mt-1 text-sm text-zinc-500">
            Платежи в ожидании подтверждения и на ручной проверке
          </p>
        </div>
        <button
          type="button"
          onClick={() => refetch()}
          className="inline-flex items-center gap-1.5 rounded-lg border border-zinc-200 bg-white px-3 py-1.5 text-sm font-medium text-zinc-700 transition-colors hover:bg-zinc-50"
        >
          <RefreshCw className="h-3.5 w-3.5" />
          Обновить
        </button>
      </div>

      <div className="inline-flex rounded-lg border border-zinc-200/80 bg-zinc-100/80 p-1">
        {(
          [
            { key: 'ALL', label: `Все`, count: counts.all },
            { key: 'RECONCILING', label: 'На сверке', count: counts.reconciling },
            { key: 'MANUAL_REVIEW', label: 'Ручная проверка', count: counts.manual },
          ] as const
        ).map((tab) => (
          <button
            key={tab.key}
            type="button"
            onClick={() => setFilter(tab.key)}
            className={`inline-flex items-center gap-1.5 rounded-md px-3 py-1.5 text-xs font-medium transition-all ${
              filter === tab.key
                ? 'bg-white text-zinc-900 shadow-sm ring-1 ring-zinc-200/60'
                : 'text-zinc-600 hover:text-zinc-900'
            }`}
          >
            {tab.label}
            <span className="font-mono text-[11px] text-zinc-400">{tab.count}</span>
          </button>
        ))}
      </div>

      {isLoading && <TableSkeleton rows={3} columns={5} />}

      {isError && (
        <ErrorBanner
          title="Не удалось загрузить платежи для сверки"
          message={error instanceof Error ? error.message : 'Ошибка сервера'}
          onRetry={() => refetch()}
        />
      )}

      {!isLoading && !isError && filtered.length === 0 && (
        <EmptyState
          title="Нет платежей в выбранной категории"
          description="Платежи в статусах RECONCILING / UNKNOWN / MANUAL_REVIEW появятся здесь автоматически."
        />
      )}

      {!isLoading && !isError && filtered.length > 0 && (
        <div className="overflow-hidden rounded-xl border border-zinc-200/80 bg-white">
          <table className="w-full text-left text-sm">
            <thead className="border-b border-zinc-200/80 bg-zinc-50/80 text-xs font-medium uppercase tracking-wider text-zinc-500">
              <tr>
                <th className="px-5 py-3">ID платежа</th>
                <th className="px-5 py-3">Статус</th>
                <th className="px-5 py-3">Попыток</th>
                <th className="px-5 py-3">Следующая проверка</th>
                <th className="px-5 py-3">Действие</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-zinc-100">
              {filtered.map((p) => {
                const isManual = isManualReviewState(p.State);
                return (
                  <tr key={p.ID} className="transition-colors hover:bg-zinc-50">
                    <td className="px-5 py-3.5 font-mono text-xs text-zinc-700">{p.ID}</td>
                    <td className="px-5 py-3.5">
                      <span
                        className={`inline-flex items-center gap-1.5 rounded-full px-2.5 py-0.5 text-xs font-medium ${
                          isManual
                            ? 'bg-amber-50 text-amber-700 ring-1 ring-inset ring-amber-600/20'
                            : 'bg-sky-50 text-sky-700 ring-1 ring-inset ring-sky-600/20'
                        }`}
                      >
                        {isManual ? (
                          <AlertTriangle className="h-3 w-3" />
                        ) : (
                          <Clock className="h-3 w-3" />
                        )}
                        {p.State}
                      </span>
                    </td>
                    <td className="px-5 py-3.5 font-mono text-zinc-700">{p.AttemptsCount}</td>
                    <td className="px-5 py-3.5 text-zinc-500">
                      {formatNextRun(p.NextRunAt, p.State)}
                    </td>
                    <td className="px-5 py-3.5">
                      <button
                        type="button"
                        disabled={refreshingId === p.ID}
                        onClick={() => handleCheckPayment(p.ID)}
                        className="text-xs font-medium text-zinc-900 underline-offset-4 hover:underline disabled:opacity-50"
                      >
                        {refreshingId === p.ID ? 'Проверяем...' : 'Проверить статус'}
                      </button>
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}