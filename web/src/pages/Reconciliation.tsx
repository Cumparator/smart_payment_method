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
  const mins = Math.round(diffSec / 60);
  return `через ${mins} мин`;
}

export default function Reconciliation() {
  const queryClient = useQueryClient();
  const [filter, setFilter] = useState<FilterMode>('ALL');
  const [recentIds] = useState<string[]>(loadRecentIds);
  const [refreshingId, setRefreshingId] = useState<string | null>(null);

  const {
    data: payments,
    isLoading,
    isError,
    error,
    refetch,
  } = useQuery({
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
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h2 className="text-2xl font-bold">Мониторинг сверки (Reconciliation)</h2>
        <button
          type="button"
          onClick={() => refetch()}
          className="inline-flex items-center gap-1.5 rounded-md border border-slate-300 bg-white px-3 py-1.5 text-sm text-slate-700 hover:bg-slate-50"
        >
          <RefreshCw className="h-4 w-4" />
          Обновить
        </button>
      </div>

      <div className="flex flex-wrap gap-2">
        {(
          [
            { key: 'ALL', label: `Все (${counts.all})` },
            { key: 'RECONCILING', label: `На сверке (${counts.reconciling})` },
            { key: 'MANUAL_REVIEW', label: `Ручная проверка (${counts.manual})` },
          ] as const
        ).map((tab) => (
          <button
            key={tab.key}
            type="button"
            onClick={() => setFilter(tab.key)}
            className={`rounded-md border px-3 py-1.5 text-sm font-medium ${
              filter === tab.key
                ? 'border-slate-900 bg-slate-900 text-white'
                : 'border-slate-200 bg-white text-slate-700 hover:bg-slate-50'
            }`}
          >
            {tab.label}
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
        <div className="overflow-hidden rounded-lg border border-slate-200 bg-white shadow-sm">
          <table className="w-full text-left text-sm">
            <thead className="border-b bg-slate-50 text-slate-600">
              <tr>
                <th className="p-4">ID платежа</th>
                <th className="p-4">Статус</th>
                <th className="p-4">Попыток</th>
                <th className="p-4">Следующая проверка</th>
                <th className="p-4">Действие</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100">
              {filtered.map((p) => {
                const isManual = isManualReviewState(p.State);
                return (
                  <tr key={p.ID} className="hover:bg-slate-50">
                    <td className="p-4 font-mono text-xs">{p.ID}</td>
                    <td className="p-4">
                      <span
                        className={`inline-flex items-center gap-1.5 rounded px-2 py-1 text-xs font-medium ${
                          isManual
                            ? 'bg-orange-100 text-orange-800'
                            : 'bg-blue-100 text-blue-800'
                        }`}
                      >
                        {isManual ? (
                          <AlertTriangle className="h-3.5 w-3.5" />
                        ) : (
                          <Clock className="h-3.5 w-3.5" />
                        )}
                        {p.State}
                      </span>
                    </td>
                    <td className="p-4 font-mono">{p.AttemptsCount}</td>
                    <td className="p-4 text-slate-600">{formatNextRun(p.NextRunAt, p.State)}</td>
                    <td className="p-4">
                      <button
                        type="button"
                        disabled={refreshingId === p.ID}
                        onClick={() => handleCheckPayment(p.ID)}
                        className="text-sm font-medium text-blue-600 hover:underline disabled:opacity-50"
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