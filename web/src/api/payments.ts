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

export function getPayment(id: string) {
  return apiFetch<Payment>(`/payments/${encodeURIComponent(id)}`);
}