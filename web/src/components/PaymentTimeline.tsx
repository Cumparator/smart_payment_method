import { ArrowRight, Route } from 'lucide-react';
import type { PaymentTimeline as Timeline, TimelineEntry } from '../api/payments';

const ATTEMPT_LABELS: Record<string, string> = {
  STARTED: 'отправлена',
  APPROVED: 'списано',
  DECLINED: 'отказ',
  CHANNEL_ERROR: 'ошибка канала',
  UNKNOWN: 'исход неизвестен',
  CANCELLED: 'отменена',
};

function attemptBadge(state: string) {
  if (state === 'APPROVED') return 'bg-emerald-50 text-emerald-700 ring-emerald-600/20';
  if (state === 'DECLINED' || state === 'CHANNEL_ERROR' || state === 'CANCELLED') {
    return 'bg-rose-50 text-rose-700 ring-rose-600/20';
  }
  if (state === 'UNKNOWN') return 'bg-amber-50 text-amber-700 ring-amber-600/20';
  return 'bg-zinc-100 text-zinc-700 ring-zinc-500/20';
}

function time(at: string) {
  return new Date(at).toLocaleTimeString(undefined, {
    hour: '2-digit',
    minute: '2-digit',
    second: '2-digit',
    fractionalSecondDigits: 3,
  });
}

function StateRow({ entry }: { entry: TimelineEntry }) {
  return (
    <div className="flex flex-wrap items-center gap-1.5 text-sm text-zinc-700">
      <span className="font-mono text-xs text-zinc-500">{entry.from || '—'}</span>
      <ArrowRight className="h-3 w-3 text-zinc-400" />
      <span className="font-mono text-xs font-medium text-zinc-900">{entry.to}</span>
      {entry.reason && <span className="text-zinc-500">· {entry.reason}</span>}
    </div>
  );
}

function DecisionRow({ entry }: { entry: TimelineEntry }) {
  return (
    <div className="rounded-lg border border-zinc-200/80 bg-zinc-50 px-3 py-2">
      <div className="mb-1 flex flex-wrap items-center gap-2 text-xs text-zinc-500">
        <Route className="h-3.5 w-3.5" />
        <span>Выбор канала для попытки {entry.attempt_no}</span>
        {entry.strategy && (
          <span className="rounded-full bg-white px-2 py-0.5 font-mono ring-1 ring-inset ring-zinc-200">
            {entry.strategy}
          </span>
        )}
      </div>
      <p className="text-sm text-zinc-800">{entry.explanation}</p>
    </div>
  );
}

// История платежа: попытки по каналам и одна хронология смен статуса и
// решений маршрутизатора с объяснением выбора (GET /payments/{id}/timeline).
export function PaymentTimeline({ data }: { data: Timeline }) {
  return (
    <div className="mt-6 grid grid-cols-1 gap-6 border-t border-zinc-100 pt-5 lg:grid-cols-3">
      <section>
        <h4 className="mb-3 text-xs font-semibold uppercase tracking-wider text-zinc-500">Попытки</h4>
        {data.attempts.length === 0 ? (
          <p className="text-sm text-zinc-500">Попыток ещё не было — платёж ждёт воркера.</p>
        ) : (
          <ol className="space-y-2">
            {data.attempts.map((a) => (
              <li
                key={a.attempt_no}
                className="flex items-center justify-between gap-2 rounded-lg border border-zinc-200/80 px-3 py-2"
              >
                <div>
                  <div className="text-sm font-medium text-zinc-900">
                    #{a.attempt_no} · <span className="font-mono">{a.channel_id}</span>
                  </div>
                  <div className="text-xs text-zinc-500">{time(a.started_at)}</div>
                </div>
                <span
                  className={`inline-block rounded-full px-2.5 py-0.5 text-xs font-medium ring-1 ring-inset ${attemptBadge(a.state)}`}
                >
                  {ATTEMPT_LABELS[a.state] ?? a.state}
                </span>
              </li>
            ))}
          </ol>
        )}
      </section>

      <section className="lg:col-span-2">
        <h4 className="mb-3 text-xs font-semibold uppercase tracking-wider text-zinc-500">
          История и объяснение выбора
        </h4>
        <ol className="relative space-y-3 border-l border-zinc-200 pl-4">
          {data.timeline.map((entry, i) => (
            <li key={`${entry.at}-${entry.type}-${i}`} className="relative">
              <span
                className={`absolute -left-[21px] top-1.5 h-2.5 w-2.5 rounded-full ring-4 ring-white ${
                  entry.type === 'decision' ? 'bg-zinc-900' : 'bg-zinc-300'
                }`}
              />
              <div className="mb-1 font-mono text-[11px] text-zinc-400">{time(entry.at)}</div>
              {entry.type === 'decision' ? <DecisionRow entry={entry} /> : <StateRow entry={entry} />}
            </li>
          ))}
        </ol>
      </section>
    </div>
  );
}
