import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { AlertCircle, AlertTriangle, CheckCircle, RotateCcw, ZapOff } from 'lucide-react';
import { toast } from 'sonner';
import { listChannels, setChannelCrash, type ChannelOverview } from '../api/channels';
import { EmptyState } from '../components/EmptyState';
import { ErrorBanner } from '../components/ErrorBanner';
import { TableSkeleton } from '../components/TableSkeleton';

function getStatusMeta(status: string, enabled: boolean) {
  const s = status.toUpperCase();
  if (!enabled || s === 'OPEN' || s === 'DOWN') {
    return {
      label: !enabled ? 'DISABLED' : `${s} (Авария)`,
      badgeClass: 'bg-red-50 text-red-700 border-red-200',
      dotClass: 'bg-red-500',
      icon: AlertCircle,
      isDown: true,
    };
  }
  if (s === 'HALF_OPEN' || s === 'DEGRADED') {
    return {
      label: `${s} (Восстановление)`,
      badgeClass: 'bg-amber-50 text-amber-700 border-amber-200',
      dotClass: 'bg-amber-500',
      icon: AlertTriangle,
      isDown: false,
    };
  }
  return {
    label: `${s || 'CLOSED'} (Здоров)`,
    badgeClass: 'bg-green-50 text-green-700 border-green-200',
    dotClass: 'bg-green-500',
    icon: CheckCircle,
    isDown: false,
  };
}

function formatLoadPercent(load: number) {
  const normalized = load <= 1 ? load * 100 : load;
  return Math.max(0, Math.min(100, Math.round(normalized)));
}

function formatLatency(latencyMs: number) {
  if (latencyMs >= 1000) {
    return `${(latencyMs / 1000).toFixed(2)} с`;
  }
  return `${latencyMs} мс`;
}

export default function Channels() {
  const queryClient = useQueryClient();

  const {
    data: channels,
    isLoading,
    isError,
    error,
    refetch,
  } = useQuery({
    queryKey: ['channels'],
    queryFn: listChannels,
    refetchInterval: 5_000,
  });

  const crashMutation = useMutation({
    mutationFn: ({ id, down }: { id: string; down: boolean }) => setChannelCrash(id, down),
    onSuccess: (res) => {
      queryClient.invalidateQueries({ queryKey: ['channels'] });
      if (res.down) {
        toast.warning(`Канал ${res.id} переведён в аварийный режим`);
      } else {
        toast.success(`Канал ${res.id} восстановлен`);
      }
    },
    onError: (err: Error) => {
      toast.error(err.message || 'Не удалось изменить состояние канала');
    },
  });

  return (
    <div>
      <div className="mb-6 flex items-center justify-between">
        <h2 className="text-2xl font-bold">Состояние каналов (Circuit Breaker)</h2>
        <button
          type="button"
          onClick={() => refetch()}
          className="rounded-md border border-slate-300 bg-white px-3 py-1.5 text-sm text-slate-700 hover:bg-slate-50"
        >
          Обновить
        </button>
      </div>

      {isLoading && <TableSkeleton rows={3} columns={4} />}

      {isError && (
        <ErrorBanner
          title="Не удалось загрузить каналы"
          message={error instanceof Error ? error.message : 'Ошибка сервера'}
          onRetry={() => refetch()}
        />
      )}

      {!isLoading && !isError && (!channels || channels.length === 0) && (
        <EmptyState
          title="Каналы не найдены"
          description="В базе данных пока нет настроенных платёжных каналов."
        />
      )}

      {!isLoading && !isError && channels && channels.length > 0 && (
        <div className="grid grid-cols-1 gap-4 md:grid-cols-2">
          {channels.map((ch: ChannelOverview) => {
            const meta = getStatusMeta(ch.status, ch.enabled);
            const StatusIcon = meta.icon;
            const loadPct = formatLoadPercent(ch.load);
            const isPending =
              crashMutation.isPending && crashMutation.variables?.id === ch.id;

            return (
              <div
                key={ch.id}
                className="rounded-lg border border-slate-200 bg-white p-6 shadow-sm"
              >
                <div className="mb-4 flex items-center justify-between gap-2">
                  <div className="flex items-center gap-2.5">
                    <span className={`h-3 w-3 rounded-full ${meta.dotClass}`} />
                    <div>
                      <h3 className="text-lg font-semibold leading-tight">{ch.name}</h3>
                      <p className="font-mono text-xs text-slate-500">{ch.id}</p>
                    </div>
                  </div>
                  <span
                    className={`inline-flex items-center gap-1.5 rounded-full border px-2.5 py-1 text-xs font-medium ${meta.badgeClass}`}
                  >
                    <StatusIcon className="h-3.5 w-3.5" />
                    {meta.label}
                  </span>
                </div>

                <div className="mb-3">
                  <div className="mb-1 flex justify-between text-sm">
                    <span className="text-slate-600">Текущая загрузка</span>
                    <span className="font-mono font-medium">{loadPct}%</span>
                  </div>
                  <div className="h-2 w-full overflow-hidden rounded-full bg-slate-100">
                    <div
                      className={`h-full rounded-full transition-all ${
                        loadPct >= 80
                          ? 'bg-red-500'
                          : loadPct >= 50
                            ? 'bg-amber-500'
                            : 'bg-green-500'
                      }`}
                      style={{ width: `${loadPct}%` }}
                    />
                  </div>
                </div>

                <p className="mb-5 text-sm text-slate-600">
                  Задержка:{' '}
                  <span className="font-mono font-medium text-slate-900">
                    {formatLatency(ch.latency_ms)}
                  </span>
                </p>

                <div className="flex gap-2">
                  <button
                    type="button"
                    disabled={isPending}
                    onClick={() => crashMutation.mutate({ id: ch.id, down: true })}
                    className="inline-flex items-center gap-1.5 rounded border border-red-200 bg-red-50 px-3.5 py-2 text-sm font-medium text-red-700 hover:bg-red-100 disabled:opacity-50"
                  >
                    <ZapOff className="h-4 w-4" />
                    {isPending && crashMutation.variables?.down ? 'Выключаем...' : 'Сломать'}
                  </button>
                  <button
                    type="button"
                    disabled={isPending}
                    onClick={() => crashMutation.mutate({ id: ch.id, down: false })}
                    className="inline-flex items-center gap-1.5 rounded border border-slate-200 bg-white px-3.5 py-2 text-sm font-medium text-slate-700 hover:bg-slate-50 disabled:opacity-50"
                  >
                    <RotateCcw className="h-4 w-4" />
                    {isPending && !crashMutation.variables?.down ? 'Восстанавливаем...' : 'Восстановить'}
                  </button>
                </div>
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}