import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { AlertCircle, AlertTriangle, CheckCircle, RefreshCw, RotateCcw, ZapOff } from 'lucide-react';
import { toast } from 'sonner';
import { listChannels, setChannelCrash, type ChannelOverview } from '../api/channels';
import { EmptyState } from '../components/EmptyState';
import { ErrorBanner } from '../components/ErrorBanner';
import { TableSkeleton } from '../components/TableSkeleton';

function getStatusMeta(status: string, enabled: boolean) {
  const s = status.toUpperCase();
  if (!enabled || s === 'OPEN' || s === 'DOWN') {
    return {
      label: !enabled ? 'DISABLED' : `${s} · Авария`,
      badgeClass: 'bg-rose-50 text-rose-700 ring-1 ring-inset ring-rose-600/20',
      dotClass: 'bg-rose-500 ring-4 ring-rose-500/15',
      icon: AlertCircle,
    };
  }
  if (s === 'HALF_OPEN' || s === 'DEGRADED' || s === 'OFF_SCHEDULE') {
    return {
      label: s === 'OFF_SCHEDULE' ? 'Вне расписания' : `${s} · Восстановление`,
      badgeClass: 'bg-amber-50 text-amber-700 ring-1 ring-inset ring-amber-600/20',
      dotClass: 'bg-amber-500 ring-4 ring-amber-500/15',
      icon: AlertTriangle,
    };
  }
  return {
    label: `${s || 'CLOSED'} · Здоров`,
    badgeClass: 'bg-emerald-50 text-emerald-700 ring-1 ring-inset ring-emerald-600/20',
    dotClass: 'bg-emerald-500 ring-4 ring-emerald-500/15',
    icon: CheckCircle,
  };
}

function formatLoadPercent(load: number) {
  const normalized = load <= 1 ? load * 100 : load;
  return Math.max(0, Math.min(100, Math.round(normalized)));
}

function formatLatency(latencyMs: number) {
  if (latencyMs >= 1000) return `${(latencyMs / 1000).toFixed(2)} с`;
  return `${latencyMs} мс`;
}

export default function Channels() {
  const queryClient = useQueryClient();

  const { data: channels, isLoading, isError, error, refetch } = useQuery({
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
    <div className="space-y-6">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <div>
          <h2 className="text-xl font-semibold tracking-tight text-zinc-900">
            Состояние каналов
          </h2>
          <p className="mt-1 text-sm text-zinc-500">
            Мониторинг Circuit Breaker, текущей нагрузки и задержек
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
            const status = ch.down ? 'DOWN' : ch.in_schedule ? ch.status : 'OFF_SCHEDULE';
            const meta = getStatusMeta(status, ch.enabled);
            const StatusIcon = meta.icon;
            const loadPct = formatLoadPercent(ch.load);
            const isPending =
              crashMutation.isPending && crashMutation.variables?.id === ch.id;

            return (
              <div
                key={ch.id}
                className="rounded-xl border border-zinc-200/80 bg-white p-6 transition-colors hover:border-zinc-300"
              >
                <div className="mb-5 flex items-start justify-between gap-3">
                  <div className="flex items-center gap-3">
                    <span className={`h-2.5 w-2.5 rounded-full ${meta.dotClass}`} />
                    <div>
                      <h3 className="text-base font-semibold leading-tight text-zinc-900">
                        {ch.name}
                      </h3>
                      <p className="mt-0.5 font-mono text-xs text-zinc-400">{ch.id}</p>
                    </div>
                  </div>
                  <span
                    className={`inline-flex items-center gap-1.5 rounded-full px-2.5 py-0.5 text-xs font-medium ${meta.badgeClass}`}
                  >
                    <StatusIcon className="h-3.5 w-3.5" />
                    {meta.label}
                  </span>
                </div>

                <div className="mb-4 space-y-1.5">
                  <div className="flex justify-between text-xs">
                    <span className="font-medium text-zinc-500">Загрузка канала</span>
                    <span className="font-mono font-medium text-zinc-900">{loadPct}%</span>
                  </div>
                  <div className="h-1.5 w-full overflow-hidden rounded-full bg-zinc-100">
                    <div
                      className={`h-full rounded-full transition-all duration-300 ${
                        loadPct >= 80
                          ? 'bg-rose-500'
                          : loadPct >= 50
                            ? 'bg-amber-500'
                            : 'bg-emerald-500'
                      }`}
                      style={{ width: `${loadPct}%` }}
                    />
                  </div>
                </div>

                <div className="mb-5 flex items-center justify-between rounded-lg bg-zinc-50 px-3 py-2 text-xs">
                  <span className="text-zinc-500">Средняя задержка</span>
                  <span className="font-mono font-medium text-zinc-900">
                    {formatLatency(ch.latency_ms)}
                  </span>
                </div>

                <div className="flex gap-2">
                  <button
                    type="button"
                    disabled={isPending}
                    onClick={() => crashMutation.mutate({ id: ch.id, down: true })}
                    className="inline-flex items-center gap-1.5 rounded-lg border border-rose-200 bg-rose-50/70 px-3.5 py-1.5 text-sm font-medium text-rose-700 transition-colors hover:bg-rose-100 disabled:opacity-50"
                  >
                    <ZapOff className="h-3.5 w-3.5" />
                    {isPending && crashMutation.variables?.down ? 'Выключаем...' : 'Сломать'}
                  </button>
                  <button
                    type="button"
                    disabled={isPending}
                    onClick={() => crashMutation.mutate({ id: ch.id, down: false })}
                    className="inline-flex items-center gap-1.5 rounded-lg border border-zinc-200 bg-white px-3.5 py-1.5 text-sm font-medium text-zinc-700 transition-colors hover:bg-zinc-50 disabled:opacity-50"
                  >
                    <RotateCcw className="h-3.5 w-3.5" />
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