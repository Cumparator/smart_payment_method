import { BrowserRouter, NavLink, Route, Routes } from 'react-router-dom';
import {
  Activity,
  BarChart3,
  CreditCard,
  GitCompareArrows,
  ShieldCheck,
} from 'lucide-react';
import Channels from './pages/Channels';
import Payments from './pages/Payments';
import Comparison from './pages/Comparison';
import Reconciliation from './pages/Reconciliation';

const NAV_ITEMS = [
  { to: '/', label: 'Каналы', icon: Activity, end: true },
  { to: '/payments', label: 'Платежи', icon: CreditCard },
  { to: '/reconciliation', label: 'Сверка', icon: ShieldCheck },
  { to: '/comparison', label: 'Сравнение', icon: BarChart3 },
];

export default function App() {
  return (
    <BrowserRouter>
      <div className="flex h-screen bg-zinc-50 text-zinc-900">
        <aside className="flex w-64 shrink-0 flex-col border-r border-zinc-800 bg-zinc-950 text-zinc-300">
          <div className="flex items-center gap-3 border-b border-zinc-800/80 px-5 py-5">
            <div className="flex h-9 w-9 items-center justify-center rounded-lg bg-emerald-500/15 text-emerald-400 ring-1 ring-emerald-500/30">
              <GitCompareArrows className="h-5 w-5" />
            </div>
            <div>
              <h1 className="text-sm font-semibold tracking-tight text-white">
                Smart Routing
              </h1>
              <p className="text-[11px] text-zinc-500">Payment Orchestrator</p>
            </div>
          </div>

          <nav className="flex-1 space-y-1 px-3 py-4">
            <p className="px-3 pb-2 text-[11px] font-medium uppercase tracking-wider text-zinc-500">
              Мониторинг
            </p>
            {NAV_ITEMS.map(({ to, label, icon: Icon, end }) => (
              <NavLink
                key={to}
                to={to}
                end={end}
                className={({ isActive }) =>
                  `group flex items-center gap-3 rounded-lg px-3 py-2 text-sm font-medium transition-colors ${
                    isActive
                      ? 'bg-zinc-800/90 text-white shadow-sm ring-1 ring-zinc-700/60'
                      : 'text-zinc-400 hover:bg-zinc-900 hover:text-zinc-100'
                  }`
                }
              >
                <Icon className="h-4 w-4 shrink-0 opacity-80 transition-opacity group-hover:opacity-100" />
                {label}
              </NavLink>
            ))}
          </nav>

          <div className="border-t border-zinc-800/80 px-5 py-4">
            <div className="flex items-center gap-2.5 text-xs text-zinc-400">
              <span className="relative flex h-2 w-2">
                <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-emerald-400 opacity-75" />
                <span className="relative inline-flex h-2 w-2 rounded-full bg-emerald-500" />
              </span>
              <span>Dashboard ready</span>
            </div>
          </div>
        </aside>

        <main className="flex-1 overflow-auto">
          <div className="mx-auto max-w-6xl px-8 py-8">
            <Routes>
              <Route path="/" element={<Channels />} />
              <Route path="/payments" element={<Payments />} />
              <Route path="/comparison" element={<Comparison />} />
              <Route path="/reconciliation" element={<Reconciliation />} />
            </Routes>
          </div>
        </main>
      </div>
    </BrowserRouter>
  );
}