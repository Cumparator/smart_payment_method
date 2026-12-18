type ChartSkeletonProps = {
  heightClass?: string;
};

export function ChartSkeleton({ heightClass = 'h-72' }: ChartSkeletonProps) {
  return (
    <div
      className={`flex ${heightClass} w-full items-end gap-3 rounded-lg border border-slate-200 bg-white p-6`}
    >
      {[40, 65, 50, 80, 60, 90, 45, 70].map((height, idx) => (
        <div
          key={idx}
          className="flex-1 animate-pulse rounded-t bg-slate-200"
          style={{ height: `${height}%` }}
        />
      ))}
    </div>
  );
}