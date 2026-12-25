import { useState } from 'react';
import { Check, X, HelpCircle, Loader2, Hourglass } from 'lucide-react';
import type { RSVPStatus, SelectableRSVPStatus } from '../../types';

interface RSVPButtonProps {
  currentStatus?: RSVPStatus;
  onRSVP: (status: SelectableRSVPStatus) => Promise<void>;
  disabled?: boolean;
  /** New attendance requests close when the session starts. */
  inDisabled?: boolean;
  /** Session is at capacity, so picking "in" will join the waitlist instead. */
  isFull?: boolean;
  /** 1-based queue position when the current user is waitlisted. */
  waitlistPosition?: number;
}

export default function RSVPButton({
  currentStatus,
  onRSVP,
  disabled,
  inDisabled,
  isFull,
  waitlistPosition,
}: RSVPButtonProps) {
  const [isLoading, setIsLoading] = useState(false);
  const [loadingStatus, setLoadingStatus] = useState<SelectableRSVPStatus | null>(null);

  const isWaitlisted = currentStatus === 'waitlisted';

  const handleClick = async (status: SelectableRSVPStatus) => {
    if (isLoading || disabled || (status === 'in' && inDisabled)) return;

    setIsLoading(true);
    setLoadingStatus(status);
    try {
      await onRSVP(status);
    } finally {
      setIsLoading(false);
      setLoadingStatus(null);
    }
  };

  // The "in" button doubles as the waitlist control: when the session is full it
  // joins the queue, and when already queued it reflects the position.
  const queueing = isWaitlisted || isFull;
  const inLabel = isWaitlisted
    ? waitlistPosition
      ? `Waitlisted #${waitlistPosition}`
      : 'Waitlisted'
    : isFull
      ? 'Join Waitlist'
      : "I'm In";

  const buttons: {
    status: SelectableRSVPStatus;
    icon: typeof Check;
    label: string;
    activeClass: string;
  }[] = [
    {
      status: 'in',
      icon: queueing ? Hourglass : Check,
      label: inLabel,
      activeClass: isWaitlisted
        ? 'bg-amber-700 text-white border-amber-700'
        : 'bg-green-700 text-white border-green-700',
    },
    {
      status: 'maybe',
      icon: HelpCircle,
      label: 'Maybe',
      activeClass: 'bg-amber-700 text-white border-amber-700',
    },
    {
      status: 'out',
      icon: X,
      label: "Can't Make It",
      activeClass: 'bg-red-600 text-white border-red-600',
    },
  ];

  return (
    <div className="flex gap-2">
      {buttons.map(({ status, icon: Icon, label, activeClass }) => {
        // A waitlisted player is queued for the "in" spot, so that button reads active.
        const isActive = currentStatus === status || (status === 'in' && isWaitlisted);
        const isDisabled = disabled || (status === 'in' && inDisabled);
        const isLoadingThis = loadingStatus === status;

        // Disabled buttons keep full-opacity colours so the label stays readable:
        // a grey fill marks an unavailable choice, and a locked answer keeps its fill.
        return (
          <button
            key={status}
            aria-label={label}
            aria-pressed={isActive}
            onClick={() => handleClick(status)}
            disabled={isDisabled || isLoading}
            className={`
              min-w-0 flex-1 flex flex-col sm:flex-row items-center justify-center gap-2 px-2 sm:px-4 py-3 rounded-lg border-2 text-xs sm:text-base font-medium transition-all focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-primary-700 focus-visible:ring-offset-2
              ${isActive
                ? activeClass
                : isDisabled
                  ? 'border-slate-200 bg-slate-100 text-slate-600'
                  : 'border-slate-300 text-slate-600 hover:border-slate-400 hover:bg-slate-50'
              }
              ${isDisabled ? 'cursor-not-allowed' : ''}
            `}
          >
            {isLoadingThis ? (
              <Loader2 className="w-5 h-5 animate-spin" />
            ) : (
              <Icon className="w-5 h-5" />
            )}
            <span>{label}</span>
          </button>
        );
      })}
    </div>
  );
}
