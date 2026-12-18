import { useState } from 'react';
import { useMutation, useQuery } from '@tanstack/react-query';
import { Plus, RefreshCw, Search, X } from 'lucide-react';
import { toast } from 'sonner';
import { createPayment, getPayment, getPaymentTimeline, type Payment } from '../api/payments';
import { EmptyState } from '../components/EmptyState';
import { ErrorBanner } from '../components/ErrorBanner';
import { PaymentTimeline } from '../components/PaymentTimeline';
import { TableSkeleton } from '../components/TableSkeleton';

const STORAGE_KEY = 'spm_recent_payment_ids';
const FINAL_STATES = new Set(['SUCCEEDED', 'FAILED', 'MANUAL_REVIEW']);

function loadRecentIds(): string[] {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    return raw ? (JSON.parse(raw) as string[]) : [];
  } catch {
    return [];
  }
}

function saveRecentIds(ids: string[]) {
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(ids.slice(0, 20)));
  } catch {
    // ignore storage errors
  }
}

function getStateBadge(state: string) {
  const s = state.toUpperCase();
  if (s === 'SUCCEEDED' || s === 'APPROVED') {
    return 'bg-emerald-50 text-emerald-700 ring-1 ring-inset ring-emerald-600/20';
  }
  if (s === 'FAILED' || s === 'DECLINED' || s === 'CANCELLED') {
    return 'bg-rose-50 text-rose-700 ring-1 ring-inset ring-rose-600/20';
  }
  if (s === 'MANUAL_REVIEW' || s === 'UNKNOWN') {
    return 'bg-amber-50 text-amber-700 ring-1 ring-inset ring-amber-600/20';
  }
  return 'bg-zinc-100 text-zinc-700 ring-1 ring-inset ring-zinc-500/20';
}

function formatAmount(amount: number, currency: string) {
  return `${(amount / 100).toFixed(2)} ${currency || 'RUB'}`;
}

export default function Payments() {
  const [recentIds, setRecentIds] = useState<string[]>(loadRecentIds);
  const [searchId, setSearchId] = useState('');
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [amount, setAmount] = useState('50000');
  const [currency, setCurrency] = useState('RUB');

  const addRecentId = (id: string) => {
    setRecentIds((prev) => {
      const next = [id, ...prev.filter((item) => item !== id)].slice(0, 20);
      saveRecentIds(next);
      return next;
    });
  };

  const { data: payments, isLoading, isError, error, refetch } = useQuery({
    queryKey: ['payments', recentIds],
    queryFn: async () => {
      if (recentIds.length === 0) return [] as Payment[];
      const results = await Promise.allSettled(recentIds.map((id) => getPayment(id)));
      return results
        .filter((r): r is PromiseFulfilledResult<Payment> => r.status === 'fulfilled')
        .map((r) => r.value);
    },
    refetchInterval: 5_000,
  });

  const {
    data: selectedPayment,
    isLoading: isDetailLoading,
    isError: isDetailError,
    error: detailError,
    refetch: refetchDetail,
  } = useQuery({
    queryKey: ['payment', selectedId],
    queryFn: () => getPayment(selectedId!),
    enabled: Boolean(selectedId),
  });

  // История обновляется, пока платёж не дошёл до финального статуса.
  const { data: timeline, isError: isTimelineError } = useQuery({
    queryKey: ['payment-timeline', selectedId],
    queryFn: () => getPaymentTimeline(selectedId!),
    enabled: Boolean(selectedId),
    refetchInterval: (query) =>
      FINAL_STATES.has(query.state.data?.payment.State ?? '') ? false : 2_000,
  });

  const createMutation = useMutation({
    mutationFn: () => {
      const parsedAmount = Number(amount);
      if (!Number.isInteger(parsedAmount) || parsedAmount <= 0) {
        throw new Error('Сумма должна быть положительным целым числом (в копейках)');
      }
      return createPayment(
        { amount: parsedAmount, currency: currency.trim() || 'RUB' },
        crypto.randomUUID(),
      );
    },
    onSuccess: (created) => {
      addRecentId(created.ID);
      setSelectedId(created.ID);
      toast.success(`Платёж ${created.ID.slice(0, 8)}… создан`);
    },
    onError: (err: Error) => {
      toast.error(err.message || 'Не удалось создать платёж');
    },
  });

  const handleSearch = (e: React.FormEvent) => {
    e.preventDefault();
    const id = searchId.trim();
    if (!id) return;
    addRecentId(id);
    setSelectedId(id);
    setSearchId('');
  };

  return (
    <div className="space-y-6">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div>
          <h2 className="text-xl font-semibold tracking-tight text-zinc-900">Платежи</h2>
          <p className="mt-1 text-sm text-zinc-500">
            Создание тестовых операций и просмотр статуса по UUID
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

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        <form
          onSubmit={(e) => {
            e.preventDefault();
            createMutation.mutate();
          }}
          className="rounded-xl border border-zinc-200/80 bg-white p-5"
        >
          <h3 className="mb-3 text-xs font-semibold uppercase tracking-wider text-zinc-500">
            Новый тестовый платёж
          </h3>
          <div className="flex flex-wrap gap-2">
            <input
              type="number"
              min={1}
              step={1}
              value={amount}
              onChange={(e) => setAmount(e.target.value)}
              placeholder="Сумма в копейках"
              className="w-40 rounded-lg border border-zinc-200 bg-zinc-50 px-3 py-1.5 font-mono text-sm text-zinc-900 focus:border-zinc-400 focus:bg-white focus:outline-none"
            />
            <input
              type="text"
              value={currency}
              onChange={(e) => setCurrency(e.target.value)}
              placeholder="RUB"
              className="w-20 rounded-lg border border-zinc-200 bg-zinc-50 px-3 py-1.5 font-mono text-sm uppercase text-zinc-900 focus:border-zinc-400 focus:bg-white focus:outline-none"
            />
            <button
              type="submit"
              disabled={createMutation.isPending}
              className="inline-flex items-center gap-1.5 rounded-lg bg-zinc-900 px-3.5 py-1.5 text-sm font-medium text-white transition-colors hover:bg-zinc-800 disabled:opacity-50"
            >
              <Plus className="h-4 w-4" />
              {createMutation.isPending ? 'Создание...' : 'Создать'}
            </button>
          </div>
        </form>

        <form
          onSubmit={handleSearch}
          className="rounded-xl border border-zinc-200/80 bg-white p-5"
        >
          <h3 className="mb-3 text-xs font-semibold uppercase tracking-wider text-zinc-500">
            Поиск по ID
          </h3>
          <div className="flex gap-2">
            <input
              type="text"
              value={searchId}
              onChange={(e) => setSearchId(e.target.value)}
              placeholder="Вставьте UUID платежа"
              className="flex-1 rounded-lg border border-zinc-200 bg-zinc-50 px-3 py-1.5 font-mono text-sm text-zinc-900 focus:border-zinc-400 focus:bg-white focus:outline-none"
            />
            <button
              type="submit"
              className="inline-flex items-center gap-1.5 rounded-lg border border-zinc-200 bg-white px-3.5 py-1.5 text-sm font-medium text-zinc-700 transition-colors hover:bg-zinc-50"
            >
              <Search className="h-3.5 w-3.5" />
              Открыть
            </button>
          </div>
        </form>
      </div>

      {selectedId && (
        <div className="rounded-xl border border-zinc-200/80 bg-white p-6">
          <div className="mb-4 flex items-center justify-between">
            <h3 className="text-sm font-semibold text-zinc-900">Карточка платежа</h3>
            <button
              type="button"
              onClick={() => setSelectedId(null)}
              className="rounded-lg p-1 text-zinc-400 transition-colors hover:bg-zinc-100 hover:text-zinc-700"
            >
              <X className="h-4 w-4" />
            </button>
          </div>

          {isDetailLoading && <TableSkeleton rows={2} columns={4} />}

          {isDetailError && (
            <ErrorBanner
              title="Не удалось загрузить платёж"
              message={detailError instanceof Error ? detailError.message : 'Ошибка сервера'}
              onRetry={() => refetchDetail()}
            />
          )}

          {selectedPayment && (
            <dl className="grid grid-cols-1 gap-4 text-sm sm:grid-cols-2 lg:grid-cols-4">
              <div>
                <dt className="text-xs font-medium text-zinc-500">ID платежа</dt>
                <dd className="mt-1 break-all font-mono text-xs text-zinc-900">
                  {selectedPayment.ID}
                </dd>
              </div>
              <div>
                <dt className="text-xs font-medium text-zinc-500">Сумма</dt>
                <dd className="mt-1 font-mono font-medium text-zinc-900">
                  {formatAmount(selectedPayment.Amount, selectedPayment.Currency)}
                </dd>
              </div>
              <div>
                <dt className="text-xs font-medium text-zinc-500">Статус</dt>
                <dd className="mt-1">
                  <span
                    className={`inline-block rounded-full px-2.5 py-0.5 text-xs font-medium ${getStateBadge(selectedPayment.State)}`}
                  >
                    {selectedPayment.State}
                  </span>
                </dd>
              </div>
              <div>
                <dt className="text-xs font-medium text-zinc-500">Попыток</dt>
                <dd className="mt-1 font-mono text-zinc-900">{selectedPayment.AttemptsCount}</dd>
              </div>
              <div className="sm:col-span-2">
                <dt className="text-xs font-medium text-zinc-500">Idempotency-Key</dt>
                <dd className="mt-1 break-all font-mono text-xs text-zinc-600">
                  {selectedPayment.IdempotencyKey}
                </dd>
              </div>
              <div>
                <dt className="text-xs font-medium text-zinc-500">Создан</dt>
                <dd className="mt-1 text-zinc-700">
                  {selectedPayment.CreatedAt
                    ? new Date(selectedPayment.CreatedAt).toLocaleString()
                    : '—'}
                </dd>
              </div>
              <div>
                <dt className="text-xs font-medium text-zinc-500">Обновлён</dt>
                <dd className="mt-1 text-zinc-700">
                  {selectedPayment.UpdatedAt
                    ? new Date(selectedPayment.UpdatedAt).toLocaleString()
                    : '—'}
                </dd>
              </div>
            </dl>
          )}

          {selectedPayment && timeline && <PaymentTimeline data={timeline} />}
          {selectedPayment && isTimelineError && (
            <p className="mt-6 border-t border-zinc-100 pt-5 text-sm text-zinc-500">
              История платежа недоступна.
            </p>
          )}
        </div>
      )}

      {isLoading && <TableSkeleton rows={4} columns={5} />}

      {isError && (
        <ErrorBanner
          title="Не удалось загрузить список платежей"
          message={error instanceof Error ? error.message : 'Ошибка сервера'}
          onRetry={() => refetch()}
        />
      )}

      {!isLoading && !isError && (!payments || payments.length === 0) && (
        <EmptyState
          title="Платежей пока нет"
          description="Создайте тестовый платёж выше или найдите существующий по UUID."
        />
      )}

      {!isLoading && !isError && payments && payments.length > 0 && (
        <div className="overflow-hidden rounded-xl border border-zinc-200/80 bg-white">
          <table className="w-full text-left text-sm">
            <thead className="border-b border-zinc-200/80 bg-zinc-50/80 text-xs font-medium uppercase tracking-wider text-zinc-500">
              <tr>
                <th className="px-5 py-3">ID платежа</th>
                <th className="px-5 py-3">Сумма</th>
                <th className="px-5 py-3">Статус</th>
                <th className="px-5 py-3">Попыток</th>
                <th className="px-5 py-3">Создан</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-zinc-100">
              {payments.map((p) => (
                <tr
                  key={p.ID}
                  onClick={() => setSelectedId(p.ID)}
                  className={`cursor-pointer transition-colors hover:bg-zinc-50 ${
                    selectedId === p.ID ? 'bg-zinc-50' : ''
                  }`}
                >
                  <td className="px-5 py-3.5 font-mono text-xs text-zinc-700">{p.ID}</td>
                  <td className="px-5 py-3.5 font-mono font-medium text-zinc-900">
                    {formatAmount(p.Amount, p.Currency)}
                  </td>
                  <td className="px-5 py-3.5">
                    <span
                      className={`inline-block rounded-full px-2.5 py-0.5 text-xs font-medium ${getStateBadge(p.State)}`}
                    >
                      {p.State}
                    </span>
                  </td>
                  <td className="px-5 py-3.5 font-mono text-zinc-700">{p.AttemptsCount}</td>
                  <td className="px-5 py-3.5 text-zinc-500">
                    {p.CreatedAt ? new Date(p.CreatedAt).toLocaleString() : '—'}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </div>
  );
}