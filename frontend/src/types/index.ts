export type UserRole = 'pending' | 'player' | 'admin';
/**
 * `removed` is a member an admin has taken out of the club. The row is never
 * deleted — RSVPs, ledger entries and settlements point at it — so removal is
 * reversible and their history stays intact.
 */
export type MembershipStatus = 'pending' | 'approved' | 'rejected' | 'removed';
export type RSVPStatus = 'in' | 'out' | 'maybe' | 'waitlisted';
/** Statuses a player may choose. "waitlisted" is assigned by the server. */
export type SelectableRSVPStatus = Exclude<RSVPStatus, 'waitlisted'>;
export type SessionStatus = 'open' | 'closed' | 'cancelled';

/**
 * What one approved member may see of another: enough to name them and draw
 * their avatar. Every member nested in a session, RSVP, guest or roster has this
 * shape. It has no email, phone number or sign-in identity, by design: the
 * backend does not send them on member-facing routes.
 */
export interface PublicMember {
  id: string;
  /** Full name. Use it to tell apart two members who share a first name. */
  name: string;
  /** What the club calls them. Prefer `displayName(member)` over reading this. */
  nickname: string;
  /** Computed by the server: nickname, else first name. Never an email address. */
  display_name?: string;
  profile_picture: string;
}

/**
 * The full member record, contact data included. The backend returns it only
 * for the signed-in member's own record and on admin member management.
 */
export interface User extends PublicMember {
  email: string;
  phone_number: string;
  role: UserRole;
  is_player: boolean;
  membership_status: MembershipStatus;
  /** False for a member an admin added who has not signed in yet. */
  has_signed_in: boolean;
  created_at: string;
  updated_at: string;
}

/** A member as an admin sees them on the member-management screens. */
export interface AdminMember extends User {
  /** Present on the admin roll; registrations do not prove delivery. */
  push_device_count?: number;
}

export interface InviteMemberInput {
  email: string;
  name: string;
  nickname?: string;
  phone_number?: string;
  role?: Extract<UserRole, 'player' | 'admin'>;
}

export interface InvitationDelivery {
  id: string;
  user_id: string;
  recipient_email: string;
  is_test: boolean;
  status: 'pending' | 'accepted' | 'failed' | 'unknown';
  message: string;
  accepted_at?: string;
  created_at: string;
}

export interface InvitationPreview {
  subject: string;
  html: string;
  text: string;
  login_url: string;
  recipient_email: string;
  from_email: string;
  test_recipient: string;
  can_send: boolean;
  can_test: boolean;
  send_blocked_reason?: string;
  test_blocked_reason?: string;
  last_invitation?: InvitationDelivery;
  last_test?: InvitationDelivery;
}

/** Every field optional: an omitted one is left unchanged by the backend. */
export interface UpdateMemberInput {
  name?: string;
  nickname?: string;
  phone_number?: string;
  email?: string;
  role?: UserRole;
  is_player?: boolean;
}

/** The fields a member may change about themselves. */
export interface UpdateProfileInput {
  phone_number?: string;
  /** Empty clears it, falling the display name back to their first name. */
  nickname?: string;
}

export type TimeFormat = '12h' | '24h';

export interface Club {
	 notifications_paused?: boolean;
  id: string;
  name: string;
  venue_name: string;
  venue_address: string;
  court_number?: number;
  time_format?: TimeFormat;
  rsvp_deadline_hours?: number;
  created_at: string;
  updated_at: string;
  // Settlement defaults. Present on the admin view of the club; the public
  // endpoint does not expose rates.
  base_hours?: number;
  base_rate_cents?: number;
  extra_rate_cents?: number;
  shuttles_per_hour?: number;
  low_balance_threshold_cents?: number;
}

export interface Session {
  starts_at?: string;
  ends_at?: string;
  id: string;
  title: string;
  description: string;
  session_date: string;
  start_time: string;
  end_time: string;
  courts: number;
  max_players: number;
  rsvp_deadline: string;
  is_recurring: boolean;
  recurring_day_of_week: number | null;
  recurring_parent_id: string | null;
  status: SessionStatus;
  cancellation_reason?: string;
  created_by: string;
  created_at: string;
  updated_at: string;
  rsvps?: RSVP[];
  guest_rsvps?: GuestRSVP[];
  creator?: PublicMember;
}

export interface RSVP {
  id: string;
  session_id: string;
  user_id: string;
  status: RSVPStatus;
  rsvp_timestamp: string;
  is_late_rsvp: boolean;
  added_by_admin: boolean;
  /** 1-based queue position; only present on waitlisted RSVPs. */
  waitlist_position?: number;
  created_at: string;
  updated_at: string;
  user?: PublicMember;
  session?: Session;
}

export interface RSVPSummary {
  total_in: number;
  total_out: number;
  total_maybe: number;
  total_waitlisted: number;
  max_players: number;
  spots_left: number;
}

export interface SessionWithSummary {
  session: Session;
  rsvp_summary: RSVPSummary;
}

export interface AuthCallbackResponse {
  user: User;
  is_new: boolean;
}

export interface CreateSessionInput {
  title: string;
  description?: string;
  session_date: string;
  start_time: string;
  end_time: string;
  courts: number;
  is_recurring?: boolean;
  recurring_day_of_week?: number;
  occurrences?: number;
  rsvp_deadline?: string; // RFC3339 datetime
}

export interface UpdateSessionInput {
  title?: string;
  description?: string;
  session_date?: string;
  start_time?: string;
  end_time?: string;
  courts?: number;
  status?: SessionStatus;
  rsvp_deadline?: string; // RFC3339 datetime
}

// --- Ledger ---------------------------------------------------------------
//
// All monetary values cross the wire as integer cents in `*_cents` fields and
// are only divided by 100 at the point of display. Nothing in the frontend
// does arithmetic on dollars.

export type BalanceState = 'ok' | 'low' | 'negative';

export type TransactionKind =
  | 'balance_correction'
  | 'player_topup'
  | 'withdrawal'
  | 'court_credit_purchase'
  | 'shuttle_purchase'
  | 'session_settlement'
  | 'opening_balance'
  | 'shared_expense'
	| 'splitwise_import'
	| 'import_assets'
  | 'reversal';

export interface BalanceCorrection {
  request_id: string;
  transaction_id: string;
  account_kind: 'bank' | 'court_credit';
  before_cents: number;
  after_cents: number;
  adjustment_cents: number;
  reason: string;
  created_by: string;
  actor_name: string;
  created_at: string;
}

export interface PlayerBalance {
  user_id: string;
  name: string;
  profile_picture?: string;
  balance_cents: number;
}

export interface MyBalance {
  balance_cents: number;
  state: BalanceState;
}

export interface BalanceNudgeResult {
  request_id?: string;
  delivery_state?: 'pending' | 'claimed' | 'completed' | 'partial' | 'uncertain' | 'failed' | 'expired' | 'suppressed';
  suppression_reason?: string;
  notification_id: string;
  balance_cents: number;
  push_sent: boolean;
  next_allowed_at: string;
}

export interface PersonalSpend {
  year: number;
  as_of: string;
  recorded_from: string | null;
  ytd_cents: number;
  all_time_cents: number;
  months: Array<{ month: number; amount_cents: number; session_count: number }>;
}

export interface Transaction {
  id: string;
  kind: TransactionKind;
  session_id?: string;
  reverses_transaction_id?: string;
  corrects_transaction_id?: string;
  correction_reason?: string;
  description: string;
  occurred_at: string;
  created_by: string;
  created_at: string;
}

export interface AssetPurchase extends Transaction {
  actor_name: string;
  amount_cents: number;
  units: number;
  reversed: boolean;
}

export interface LedgerEntryView {
  id: string;
  transaction_id: string; // shared by every member's row of one transaction
  occurred_at: string;
  kind: TransactionKind;
  description: string;
  category: 'topup' | 'session' | 'food' | 'coffee' | 'entertainment' | 'shuttles' | 'court_credit' | 'transfer' | 'withdrawal' | 'reversal' | 'opening_balance' | 'other';
  source?: 'splitwise';
  member_name: string;
  user_id?: string;
  inactive: boolean;
  amount_cents: number;
  balance_after_cents: number;
  session_id?: string;
  reversed: boolean;
}

export type LedgerTypeFilter = 'all' | 'session' | 'topup' | 'shared_expense';

export interface TopupFields {
  user_id: string;
  amount_cents: number;
  occurred_on: string;
  description: string;
}

export interface LedgerActivityView {
  id: string;
  occurred_at: string;
  entry?: LedgerEntryView;
  game?: LedgerGameView;
  expense?: LedgerExpenseView;
  topup_history?: CorrectionHistoryItem[];
}

// --- Amend and reverse (spec 018) -------------------------------------------

/** One member's amount before and after an amend or reversal. A missing member counts as $0. */
export interface CorrectionChange {
  user_id: string;
  member_name: string;
  old_cents: number;
  new_cents: number;
  /** What the member paid for a shared expense (the payer); 0 for everyone else and for settlements. */
  old_paid_cents?: number;
  new_paid_cents?: number;
}

interface TopupHistoryVersion {
  transaction_id: string;
  occurred_at: string;
  description: string;
}

/** One step in a chain's history, listed newest first. */
export interface CorrectionHistoryItem {
  action: 'amended' | 'reversed';
  recorded_at: string;
  actor_name: string;
  reason: string;
  old_total_cents: number;
  new_total_cents?: number;
  changes: CorrectionChange[];
  topup_before?: TopupHistoryVersion;
  topup_after?: TopupHistoryVersion;
}

/** A shared expense chain as one ledger row. */
export interface LedgerExpenseView {
  transaction_id: string;
  description: string;
  occurred_on: string; // YYYY-MM-DD, Sydney
  /** Not in the 018 contract; when present it picks the row icon, as on single entries. */
  category?: LedgerEntryView['category'];
  total_cents: number;
  payer: { user_id?: string; name: string; bank: boolean };
  split_method: SplitMethod;
  reversed: boolean;
  amended: boolean;
  reason?: string;
  shares_available: boolean;
  shares: Array<{
    id: string;
    /** null for a share the server cannot tie to a member. */
    user_id?: string | null;
    member_name: string;
    inactive: boolean;
    share_cents: number;
    paid_cents: number;
    amount_cents: number;
    balance_after_cents: number;
  }>;
  history?: CorrectionHistoryItem[];
}

export interface AmendSeed {
  kind: TransactionKind;
  transaction_id: string;
  /** False when the transaction is not the current version of its chain. */
  actionable: boolean;
  settlement?: {
    session_id: string;
    session_title: string;
    settlement_id: string;
    /** The settlement request shape. `name` on a line is optional extra the form uses if sent. */
    input: Omit<SettlementInput, 'lines'> & { lines?: Array<Omit<ChargeLine, 'amount_cents'>> };
  };
  expense?: { input: SharedExpenseInput; from_ledger: boolean };
  topup?: { input: TopupFields; member_name: string };
}

export interface AssetSnapshot {
  bank_cents: number;
  court_credit_cents: number;
  shuttle_units: number;
  shuttle_value_cents: number;
}

export interface AmendRequest {
  settlement?: SettlementInput;
  expense?: SharedExpenseInput;
  topup?: TopupFields;
  topup_reversal?: boolean;
}

export interface AmendPreview {
  kind: TransactionKind;
  transaction_id: string;
  fingerprint: string;
  title: string;
  old_total_cents: number;
  new_total_cents: number;
  changes: CorrectionChange[];
  assets: { before: AssetSnapshot; after: AssetSnapshot };
  settlement_preview?: SettlementPreview;
  expense_preview?: SharedExpensePreview;
  topup_balances?: Array<{ user_id: string; member_name: string; before_cents: number; after_cents: number }>;
}

export interface AmendResult {
  replacement: Transaction;
  reversal: Transaction;
}

/** Sent with every amend and reverse: the reason is shown in the ledger. */
export interface CorrectionRequest {
  expected_fingerprint?: string;
  reason: string;
  request_id: string;
}

export interface LedgerGameView {
  session_id: string;
  title: string;
  played_date: string;
  date_basis: 'title' | 'recorded';
  source?: 'splitwise';
  total_charged_cents: number;
  reversed: boolean;
  source_count: number;
  /** The chain's current version, which is what Amend and Reverse act on. */
  transaction_id?: string;
  settlement_id?: string;
  amended?: boolean;
  reason?: string;
  history?: CorrectionHistoryItem[];
  shares: Array<{
    id: string;
    user_id?: string;
    member_name: string;
    inactive: boolean;
    charge_cents: number;
    paid_cents: number;
    amount_cents: number;
    balance_after_cents: number;
    guest_names?: string[];
    /** Only on an earlier version: an amend removed this member, so the share is $0. */
    former?: boolean;
  }>;
}

export interface ClubPosition {
	 assets_pending?: boolean;
  assets: {
    bank_cents: number;
    court_credit_cents: number;
    shuttle_stock_cents: number;
    shuttle_stock_units: number;
    total_cents: number;
    bank_as_of?: string | null;
    court_credit_as_of?: string | null;
    shuttle_stock_as_of?: string | null;
    shuttle_audited_on?: string | null;
  };
  liabilities: { player_balances_cents: number };
  surplus_cents: number;
  balanced: boolean;
  warnings: PositionWarning[];
}

export interface PositionWarning {
  code: string;
  message: string;
  next_session_id?: string;
}

// --- Settlement -----------------------------------------------------------

export interface SettlementBand {
  hours: number;
  court_cents: number;
  shuttle_units: number;
  shuttle_cents: number;
  total_cents: number;
  heads: number;
}

export interface ChargeLine {
  hours_played?: number[];
  user_id: string;
  name?: string;
  guest_name?: string;
  in_base: boolean;
  in_extra: boolean;
  comped: boolean;
  amount_cents: number;
}

export interface SettlementRates {
  actual_shuttles?: number;
  base_hours: number;
  base_rate_cents: number;
  extra_hours: number;
  extra_rate_cents: number;
  shuttles_per_hour: number;
}

export interface SettlementInput extends Partial<SettlementRates> {
  per_hour?: boolean;
  expected_preview?: string;
  lines?: Array<Omit<ChargeLine, 'amount_cents' | 'name'>>;
}

export interface SettlementPreview {
  hour_bands?: SettlementBand[];
  fingerprint?: string;
  bands: { base: SettlementBand; extra: SettlementBand | null };
  totals: {
    court_cents: number;
    shuttle_cents: number;
    shuttle_units: number;
    charged_cents: number;
    surplus_cents: number;
  };
  lines: ChargeLine[];
  stock_after: { units: number; amount_cents: number };
  roster_needs_review?: boolean;
}

export interface ImportedSession {
  played_date: string;
  date_basis: 'title' | 'recorded';
  total_cents: number;
  lines: Array<{
    name: string;
    user_id?: string;
    inactive: boolean;
    charge_cents: number;
    paid_cents: number;
    net_cents: number;
  }>;
  sources: Array<{ description: string; recorded_date: string; cost_cents: number }>;
}

export interface SettlementView extends SettlementPreview {
  settlement_id?: string;
	 imported?: ImportedSession;
  session: { id: string; title: string; starts_at: string; ends_at: string };
  rates: SettlementRates;
  settled_at: string;
  reversed_at: string | null;
  /** Spec 018: the live settlement's transaction, and its chain. */
  transaction_id?: string;
  amended?: boolean;
  reason?: string;
  history?: CorrectionHistoryItem[];
}

export interface PastSession {
  /** Stored native session state; absent for imported history. */
  status?: SessionStatus;
  imported_date?: string;
  date_basis?: 'title' | 'recorded';
  session_id: string;
  title: string;
  starts_at?: string;
  ends_at?: string;
  settled: boolean;
  total_cents: number;
  player_count: number;
}

export interface ApiError {
  code: string;
  message: string;
  details?: Record<string, unknown>;
}

export interface ExpenseInput {
  total_hours: number;
  shuttles_used: number;
  participant_ids?: string[];
  extra_participant_ids?: string[];
  expected_preview?: string;
}
export interface ExpensePreview {
  session: { id: string; title: string; starts_at: string; ends_at: string };
  input: ExpenseInput;
  settlement: SettlementPreview;
  fingerprint: string;
  court_credit_after_cents: number;
  next_court_cost_cents: number;
  court_topup_needed: boolean;
}
export interface AssistantMessage { role: 'user' | 'assistant'; content: string }
export interface AssistantReply { message: string; expense?: ExpensePreview; game?: GamePreview }


export interface GamePlayer { id: string; name: string; full_name?: string }
export interface GameDraft {
  team_a: GamePlayer[];
  team_b: GamePlayer[];
  score_a: number;
  score_b: number;
}
export interface GameInput {
  team_a: string[];
  team_b: string[];
  score_a: number;
  score_b: number;
  request_id?: string;
  version?: number;
}
export interface GamePreview extends GameDraft {
  session: { id: string; title: string; starts_at: string; ends_at: string };
}
export interface GameResult extends GameDraft {
  id: string;
  session_id: string;
  session_title: string;
  session_date: string;
  version: number;
  created_by: string;
  updated_by: string;
  recorder_name: string;
  editor_name: string;
  created_at: string;
  updated_at: string;
  voided_at: string | null;
}
export interface GameList { items: GameResult[]; total: number }
export interface GameComparison extends GameList {
  wins_a: number;
  wins_b: number;
  points_a: number;
  points_b: number;
}

export interface GuestRSVP {
  id: string;
  session_id: string;
  guest_name: string;
  charged_to_user_id: string;
  charged_to_user?: PublicMember;
  status: 'in' | 'out';
  rsvp_timestamp: string;
  created_at: string;
  updated_at: string;
}

export type GuestRSVPInput = Pick<GuestRSVP, 'guest_name' | 'charged_to_user_id' | 'status'>;
export type PlayerResponse = RSVP | GuestRSVP;

export interface RSVPReminderPreview {
  audience_count: number;
  next_allowed_at: string | null;
}
export interface RSVPReminderBatch extends RSVPReminderPreview {
  id: string;
  request_id: string;
  session_id: string;
  queued_count: number;
  suppressed_count: number;
  created_at: string;
}

export type SplitMethod = 'equal' | 'exact' | 'shares';

export interface SharedExpenseParticipant {
  user_id: string;
  amount_cents?: number; // exact only
  weight?: number; // shares only
}

/** A non-session bill, such as a meal or a coffee, split between members. */
export interface SharedExpenseInput {
  request_id?: string; // required to confirm: one per reviewed bill, reused on retry
  description: string;
  occurred_on: string; // YYYY-MM-DD, Sydney
  total_cents: number;
  payer_user_id: string | null; // null: the club bank paid
  split_method: SplitMethod;
  participants: SharedExpenseParticipant[];
  expected_preview?: string;
}

export interface SharedExpenseLine {
  user_id: string;
  name: string;
  share_cents: number; // what they owe
  net_cents: number; // the movement on their account
}

export interface SharedExpensePreview {
  input: SharedExpenseInput;
  payer_name: string;
  lines: SharedExpenseLine[];
  fingerprint: string;
}
