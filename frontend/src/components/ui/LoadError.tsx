import { AlertCircle } from 'lucide-react';

interface LoadErrorProps {
  message: string;
  onRetry: () => void;
  /** `card` replaces missing content. `notice` sits above content that is still shown. */
  variant?: 'card' | 'notice';
}

/** The failed state of a read: an announced message and a way to read again. */
export default function LoadError({ message, onRetry, variant = 'card' }: LoadErrorProps) {
  if (variant === 'notice') {
    return (
      <div role="alert" className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-amber-200 bg-amber-50 p-3 text-sm text-amber-900">
        <p>{message}</p>
        <button type="button" onClick={onRetry} className="btn-outline text-sm">Retry</button>
      </div>
    );
  }
  return (
    <div role="alert" className="card p-8 text-center">
      <AlertCircle aria-hidden="true" className="mx-auto mb-4 h-12 w-12 text-red-400" />
      <p className="font-medium text-slate-700">{message}</p>
      <p className="mt-1 text-sm text-slate-500">Check your connection and try again.</p>
      <button type="button" onClick={onRetry} className="btn-outline mt-4">Retry</button>
    </div>
  );
}
