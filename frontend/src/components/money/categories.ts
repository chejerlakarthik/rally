import { ArrowLeftRight, ArrowUpRight, Clapperboard, Coffee, Landmark, PiggyBank, ReceiptText, RotateCcw, Utensils } from 'lucide-react';
import type { ComponentType, SVGProps } from 'react';
import ShuttleIcon from './ShuttleIcon';
import type { LedgerEntryView } from '../../types';

/** The icon and label for each ledger category, shared by single entries and grouped rows. */
export const CATEGORIES: Record<LedgerEntryView['category'], { label: string; Icon: ComponentType<SVGProps<SVGSVGElement>>; style: string }> = {
  topup: { label: 'Top-up', Icon: PiggyBank, style: 'bg-emerald-50 text-emerald-700' },
  session: { label: 'Session', Icon: ShuttleIcon, style: 'bg-primary-50 text-primary-700' },
  food: { label: 'Food and drink', Icon: Utensils, style: 'bg-orange-50 text-orange-700' },
  coffee: { label: 'Coffee', Icon: Coffee, style: 'bg-orange-50 text-orange-700' },
  entertainment: { label: 'Entertainment', Icon: Clapperboard, style: 'bg-violet-50 text-violet-700' },
  shuttles: { label: 'Shuttles', Icon: ShuttleIcon, style: 'bg-primary-50 text-primary-700' },
  court_credit: { label: 'Court credit', Icon: Landmark, style: 'bg-sky-50 text-sky-700' },
  transfer: { label: 'Member transfer', Icon: ArrowLeftRight, style: 'bg-slate-100 text-slate-600' },
  withdrawal: { label: 'Paid out', Icon: ArrowUpRight, style: 'bg-slate-100 text-slate-600' },
  reversal: { label: 'Reversal', Icon: RotateCcw, style: 'bg-slate-100 text-slate-600' },
  opening_balance: { label: 'Opening balance', Icon: ReceiptText, style: 'bg-slate-100 text-slate-600' },
  other: { label: 'Other transaction', Icon: ReceiptText, style: 'bg-slate-100 text-slate-600' },
};

export const SHARED_EXPENSE: (typeof CATEGORIES)['other'] = { label: 'Shared expense', Icon: ReceiptText, style: 'bg-orange-50 text-orange-700' };
