import { useState } from 'react';
import { useMutation, useQuery } from '@tanstack/react-query';
import { Plus, RefreshCw, Search, X } from 'lucide-react';
import { toast } from 'sonner';
import { createPayment, getPayment, type Payment } from '../api/payments';
import { EmptyState } from '../components/EmptyState';
import { ErrorBanner } from '../components/ErrorBanner';
import { TableSkeleton } from '../components/TableSkeleton';

const STORAGE_KEY = 'spm_recent_payment_ids';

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
    return 'bg-green-100 text-green-800';
  }
  if (s === 'FAILED' || s === 'DECLINED' || s === 'CANCELLED') {
    return 'bg-red-100 text-red-800';
  }
  if (s === 'MANUAL_REVIEW' || s === 'UNKNOWN') {
    return 'bg-amber-100 text-amber-800';
  }
  return 'bg-slate-100 text-slate-800';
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

  const {
    data: payments,
    isLoading,
    isError,
    error,
    refetch,
  } = useQuery({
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

  const createMutation = useMutation({
    mutationFn: () => {
      const parsedAmount = Number(amount);
      if (!Number.isInteger(parsedAmount) || parsedAmount <= 0) {
        throw new Error('Сумма должна быть положительным целым числом (в копейках)');
      }
      const key = crypto.randomUUID();
      return createPayment({ amount: parsedAmount, currency: currency.trim() || 'RUB' }, key);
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
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h2 className="text-2xl font-bold">Платежи</h2>
        <button
          type="button"
          onClick={() => refetch()}
          className="inline-flex items-center gap-1.5 rounded-md border border-slate-300 bg-white px-3 py-1.5 text-sm text-slate-700 hover:bg-slate-50"
        >
          <RefreshCw className="h-4 w-4" />
          Обновить
        </button>
      </div>

      <div className="grid grid-cols-1 gap-4 lg:grid-cols-2">
        <form
          onSubmit={(e) => {
            e.preventDefault();
            createMutation.mutate();
          }}
          className="rounded-lg border border-slate-200 bg-white p-4 shadow-sm"
        >
          <h3 className="mb-3 text-sm font-semibold text-slate-800">Создать тестовый платёж</h3>
          <div className="flex flex-wrap gap-2">
            <input
              type="number"
              min={1}
              step={1}
              value={amount}
              onChange={(e) => setAmount(e.target.value)}
              placeholder="Сумма в копейках"
              className="w-40 rounded-md border border-slate-300 px-3 py-1.5 text-sm"
            />
            <input
              type="text"
              value={currency}
              onChange={(e) => setCurrency(e.target.value)}
              placeholder="RUB"
              className="w-24 rounded-md border border-slate-300 px-3 py-1.5 text-sm uppercase"
            />
            <button
              type="submit"
              disabled={createMutation.isPending}
              className="inline-flex items-center gap-1.5 rounded-md bg-slate-900 px-3.5 py-1.5 text-sm font-medium text-white hover:bg-slate-800 disabled:opacity-50"
            >
              <Plus className="h-4 w-4" />
              {createMutation.isPending ? 'Создание...' : 'Создать'}
            </button>
          </div>
        </form>

        <form
          onSubmit={handleSearch}
          className="rounded-lg border border-slate-200 bg-white p-4 shadow-sm"
        >
          <h3 className="mb-3 text-sm font-semibold text-slate-800">Найти платёж по ID</h3>
          <div className="flex gap-2">
            <input
              type="text"
              value={searchId}
              onChange={(e) => setSearchId(e.target.value)}
              placeholder="Вставьте UUID платежа"
              className="flex-1 rounded-md border border-slate-300 px-3 py-1.5 font-mono text-sm"
            />
            <button
              type="submit"
              className="inline-flex items-center gap-1.5 rounded-md border border-slate-300 bg-white px-3.5 py-1.5 text-sm font-medium text-slate-700 hover:bg-slate-50"
            >
              <Search className="h-4 w-4" />
              Открыть
            </button>
          </div>
        </form>
      </div>

      {selectedId && (
        <div className="rounded-lg border border-slate-200 bg-white p-5 shadow-sm">
          <div className="mb-4 flex items-center justify-between">
            <h3 className="text-lg font-semibold">Карточка платежа</h3>
            <button
              type="button"
              onClick={() => setSelectedId(null)}
              className="rounded p-1 text-slate-400 hover:bg-slate-100 hover:text-slate-700"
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
            <dl className="grid grid-cols-1 gap-3 text-sm sm:grid-cols-2 lg:grid-cols-4">
              <div>
                <dt className="text-slate-500">ID платежа</dt>
                <dd className="break-all font-mono text-slate-900">{selectedPayment.ID}</dd>
              </div>
              <div>
                <dt className="text-slate-500">Сумма</dt>
                <dd className="font-medium text-slate-900">
                  {formatAmount(selectedPayment.Amount, selectedPayment.Currency)} ({selectedPayment.Amount} коп)
                </dd>
              </div>
              <div>
                <dt className="text-slate-500">Статус</dt>
                <dd>
                  <span className={`inline-block rounded px-2 py-0.5 text-xs font-medium ${getStateBadge(selectedPayment.State)}`}>
                    {selectedPayment.State}
                  </span>
                </dd>
              </div>
              <div>
                <dt className="text-slate-500">Попыток</dt>
                <dd className="font-mono text-slate-900">{selectedPayment.AttemptsCount}</dd>
              </div>
              <div className="sm:col-span-2">
                <dt className="text-slate-500">Idempotency-Key</dt>
                <dd className="break-all font-mono text-slate-700">{selectedPayment.IdempotencyKey}</dd>
              </div>
              <div>
                <dt className="text-slate-500">Создан</dt>
                <dd className="text-slate-700">
                  {selectedPayment.CreatedAt ? new Date(selectedPayment.CreatedAt).toLocaleString() : '—'}
                </dd>
              </div>
              <div>
                <dt className="text-slate-500">Обновлён</dt>
                <dd className="text-slate-700">
                  {selectedPayment.UpdatedAt ? new Date(selectedPayment.UpdatedAt).toLocaleString() : '—'}
                </dd>
              </div>
            </dl>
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
        <div className="overflow-hidden rounded-lg border border-slate-200 bg-white shadow-sm">
          <table className="w-full text-left text-sm">
            <thead className="border-b bg-slate-50 text-slate-600">
              <tr>
                <th className="p-4">ID платежа</th>
                <th className="p-4">Сумма</th>
                <th className="p-4">Статус</th>
                <th className="p-4">Попыток</th>
                <th className="p-4">Создан</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-slate-100">
              {payments.map((p) => (
                <tr
                  key={p.ID}
                  onClick={() => setSelectedId(p.ID)}
                  className={`cursor-pointer hover:bg-slate-50 ${selectedId === p.ID ? 'bg-slate-50' : ''}`}
                >
                  <td className="p-4 font-mono text-xs">{p.ID}</td>
                  <td className="p-4">{formatAmount(p.Amount, p.Currency)}</td>
                  <td className="p-4">
                    <span className={`rounded px-2 py-1 text-xs font-medium ${getStateBadge(p.State)}`}>
                      {p.State}
                    </span>
                  </td>
                  <td className="p-4 font-mono">{p.AttemptsCount}</td>
                  <td className="p-4 text-slate-500">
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