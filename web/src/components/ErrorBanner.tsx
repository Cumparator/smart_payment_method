type ErrorBannerProps = {
  title?: string;
  message?: string;
  onRetry?: () => void;
};

export function ErrorBanner({
  title = 'Не удалось загрузить данные',
  message,
  onRetry,
}: ErrorBannerProps) {
  return (
    <div
      role="alert"
      className="flex items-start justify-between gap-4 rounded-lg border border-red-200 bg-red-50 px-4 py-3 text-sm text-red-800"
    >
      <div>
        <p className="font-medium">{title}</p>
        {message && <p className="mt-1 text-red-700">{message}</p>}
      </div>
      {onRetry && (
        <button
          type="button"
          onClick={onRetry}
          className="shrink-0 rounded-md border border-red-300 bg-white px-3 py-1.5 text-xs font-medium text-red-700 hover:bg-red-100"
        >
          Повторить
        </button>
      )}
    </div>
  );
}