import { X } from 'lucide-react';
import Avatar from '../ui/Avatar';
import { formatCents } from '../money/format';
import type { ChargeLine } from '../../types';

export interface EditableLine {
  user_id: string;
  name: string;
  profile_picture?: string;
  guest_name?: string;
  hours_played: number[];
  comped: boolean;
}

interface ParticipantRowProps {
  line: EditableLine;
  /** The costed line from the latest preview, if it has come back yet. */
  costed?: ChargeLine;
  hours: number[];
  onChange: (next: EditableLine) => void;
  onRemove: () => void;
}

/**
 * One participant on the settlement form, with a checkbox for each hour of the
 * session. Every hour is ticked by default; the admin unticks the hours a
 * player missed, whether they arrived late or left early. A row always keeps at
 * least one hour: dropping a player entirely is what the remove button is for.
 */
export default function ParticipantRow({
  line,
  costed,
  hours,
  onChange,
  onRemove,
}: ParticipantRowProps) {
  const label = line.guest_name || line.name;
  const noHours = line.hours_played.length === 0;

  return (
    <li className="flex flex-wrap items-center gap-3 px-3 py-2.5">
      <Avatar src={line.profile_picture} name={line.name} size="sm" />

      <div className="min-w-0 flex-1">
        <p className="break-words text-sm font-medium text-slate-800">
          {line.name}{line.guest_name && <span className="text-xs font-normal text-slate-600"> (for guest {line.guest_name})</span>}
        </p>
        {noHours && (
          <p role="alert" className="text-xs text-red-600">
            No hours ticked for {label}. Tick an hour or remove {label}.
          </p>
        )}
      </div>

      <div className="order-last flex w-full flex-wrap gap-3 sm:order-none sm:w-auto">
        {hours.map(hour => (
          <label key={hour} className="flex items-center gap-1 text-xs text-slate-600">
            <input type="checkbox"
              checked={line.hours_played.includes(hour)}
              disabled={line.hours_played.length === 1 && line.hours_played.includes(hour)}
              onChange={event => onChange({ ...line, hours_played: event.target.checked
                ? hours.filter(h => h === hour || line.hours_played.includes(h))
                : line.hours_played.filter(h => h !== hour) })}
            />
            Hour {hour}
          </label>
        ))}
      </div>

      <label className="flex items-center gap-1.5 text-xs text-slate-600">
        <input
          type="checkbox"
          className="rounded border-slate-300 text-primary-600 focus:ring-primary-500"
          checked={line.comped}
          onChange={(e) => onChange({ ...line, comped: e.target.checked })}
        />
        Comp
      </label>

      <span className="w-16 text-right text-sm font-medium text-slate-700 tabular-nums">
        {costed ? formatCents(costed.amount_cents) : '—'}
      </span>

      <button
        type="button"
        onClick={onRemove}
        className="p-1 text-slate-400 hover:text-red-600 rounded"
        aria-label={`Remove ${label}`}
      >
        <X className="w-4 h-4" />
      </button>
    </li>
  );
}
