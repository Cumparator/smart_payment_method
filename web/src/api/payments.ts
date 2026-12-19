import { apiFetch } from './clients';

export interface Payment {
  ID: string;
  IdempotencyKey: string;
  Amount: number;
  Currency: string;
  State: string;
  AttemptsCount: number;
  NextRunAt: string;
  CreatedAt: string;
  UpdatedAt: string;
}

export interface CreatePaymentRequest {
  amount: number;
  currency: string;
}

export function createPayment(body: CreatePaymentRequest, idempotencyKey: string) {
  return apiFetch<Payment>('/payments', {
    method: 'POST',
    headers: {
      'Idempotency-Key': idempotencyKey,
    },
    body: JSON.stringify(body),
  });
}

export function listPayments(reconciliation = false) {
  return apiFetch<Payment[]>(reconciliation ? '/payments?reconciliation=true' : '/payments');
}

export function getPayment(id: string) {
  return apiFetch<Payment>(`/payments/${encodeURIComponent(id)}`);
}
export interface TimelineAttempt {
  attempt_no: number;
  channel_id: string;
  state: string;
  started_at: string;
  finished_at?: string;
}

// Запись истории: смена статуса (type "state") или решение маршрутизатора
// перед попыткой (type "decision") с готовой фразой-объяснением.
export interface TimelineEntry {
  at: string;
  type: 'state' | 'decision';
  from?: string;
  to?: string;
  reason?: string;
  attempt_no?: number;
  strategy?: string;
  channel_id?: string;
  explanation?: string;
}

export interface PaymentTimeline {
  payment: Payment;
  attempts: TimelineAttempt[];
  timeline: TimelineEntry[];
}

export function getPaymentTimeline(id: string) {
  return apiFetch<PaymentTimeline>(`/payments/${encodeURIComponent(id)}/timeline`);
}
