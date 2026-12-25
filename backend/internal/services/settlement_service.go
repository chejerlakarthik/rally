package services

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/weekday-masters/backend/internal/database"
	"github.com/weekday-masters/backend/internal/models"
	"github.com/weekday-masters/backend/internal/services/money"
	"github.com/weekday-masters/backend/internal/utils"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// SettlementService turns a played session into charges.
//
// It composes on top of LedgerService rather than writing entries itself: it
// works out who owes what, and hands the resulting movements over to the one
// thing allowed to touch the ledger.
type SettlementService struct {
	ledger   *LedgerService
	notifier BalanceNotifier
}

func NewSettlementService(ledger *LedgerService) *SettlementService {
	return &SettlementService{ledger: ledger, notifier: ledger.notifier}
}

// LineInput is one participant as the admin has them on the settlement form.
type LineInput struct {
	HoursPlayed []int     `json:"hours_played,omitempty"`
	UserID      uuid.UUID `json:"user_id"`
	GuestName   string    `json:"guest_name,omitempty"`
	InBase      bool      `json:"in_base"`
	InExtra     bool      `json:"in_extra"`
	Comped      bool      `json:"comped"`
}

// SettleInput describes a settlement. Rates left at zero fall back to club
// settings, so the common case is submitting the participant list and nothing
// else.
type SettleInput struct {
	PerHour         bool
	SessionID       uuid.UUID
	ActualShuttles  *int
	ExpectedPreview string
	BaseHours       *float64
	BaseRateCents   *int64
	ExtraHours      *float64
	ExtraRateCents  *int64
	ShuttlesPerHour *float64
	Lines           []LineInput
	SettledBy       uuid.UUID

	// The simple form requires a finished session without guests.
	expenseForm bool
	// If the caller omitted participant IDs, the mapped lines must still match
	// the confirmed roster when the session lock is acquired.
	defaultExpenseRoster bool
}

// BandView is what one band of the night cost and how it was shared.
type BandView = models.SettlementHour

// ChargeLineView is a costed participant line.
type ChargeLineView struct {
	HoursPlayed []int     `json:"hours_played,omitempty"`
	UserID      uuid.UUID `json:"user_id"`
	Name        string    `json:"name,omitempty"`
	GuestName   string    `json:"guest_name,omitempty"`
	InBase      bool      `json:"in_base"`
	InExtra     bool      `json:"in_extra"`
	Comped      bool      `json:"comped"`
	AmountCents int64     `json:"amount_cents"`
}

// SettlementTotals is the whole night in one row.
type SettlementTotals struct {
	CourtCents   int64 `json:"court_cents"`
	ShuttleCents int64 `json:"shuttle_cents"`
	ShuttleUnits int   `json:"shuttle_units"`
	ChargedCents int64 `json:"charged_cents"`
	SurplusCents int64 `json:"surplus_cents"`
}

// StockView is the shuttle bag after this settlement.
type StockView struct {
	Units       int   `json:"units"`
	AmountCents int64 `json:"amount_cents"`
}

// SettlementPreview is what the form shows, and exactly what settling will post.
type SettlementPreview struct {
	HourBands         []BandView           `json:"hour_bands,omitempty"`
	RosterNeedsReview bool                 `json:"roster_needs_review,omitempty"`
	Fingerprint       string               `json:"fingerprint,omitempty"`
	Bands             map[string]*BandView `json:"bands"`
	Totals            SettlementTotals     `json:"totals"`
	Lines             []ChargeLineView     `json:"lines"`
	StockAfter        StockView            `json:"stock_after"`
}

// rates carries the values actually used, after club defaults are applied.
type rates struct {
	perHour         bool
	actualShuttles  *int
	baseHours       float64
	baseRateCents   int64
	extraHours      float64
	extraRateCents  int64
	shuttlesPerHour float64
}

func (r rates) baseCourtCents() int64 {
	if r.actualShuttles != nil {
		return models.CountedCourtCents(r.baseHours, r.baseRateCents)
	}
	return int64(r.baseHours * float64(r.baseRateCents))
}
func (r rates) extraCourtCents() int64 {
	if r.actualShuttles != nil {
		return models.CountedCourtCents(r.extraHours, r.extraRateCents)
	}
	return int64(r.extraHours * float64(r.extraRateCents))
}
func (r rates) baseShuttles() int  { return int(r.baseHours * r.shuttlesPerHour) }
func (r rates) extraShuttles() int { return int(r.extraHours * r.shuttlesPerHour) }
func (r rates) hasExtra() bool     { return r.extraHours > 0 }

// resolveRates fills anything the caller left unset from club settings.
func (s *SettlementService) resolveRates(in SettleInput) (rates, error) {
	var club models.Club
	if err := database.DB.First(&club).Error; err != nil {
		return rates{}, fmt.Errorf("settlement: club settings unavailable: %w", err)
	}

	r := rates{
		perHour:         in.PerHour,
		baseHours:       club.BaseHours,
		baseRateCents:   club.BaseRateCents,
		extraRateCents:  club.ExtraRateCents,
		shuttlesPerHour: club.ShuttlesPerHour,
		actualShuttles:  in.ActualShuttles,
	}
	if in.BaseHours != nil {
		r.baseHours = *in.BaseHours
	}
	if in.BaseRateCents != nil {
		r.baseRateCents = *in.BaseRateCents
	}
	if in.ExtraHours != nil {
		r.extraHours = *in.ExtraHours
	}
	if in.ExtraRateCents != nil {
		r.extraRateCents = *in.ExtraRateCents
	}
	if in.ShuttlesPerHour != nil {
		r.shuttlesPerHour = *in.ShuttlesPerHour
	}

	for _, line := range in.Lines {
		if line.HoursPlayed != nil {
			r.perHour = true
			break
		}
	}
	if r.baseHours <= 0 {
		return rates{}, ErrNotSettleable("A session must have at least some standard hours.")
	}
	if r.extraHours < 0 || r.baseRateCents < 0 || r.extraRateCents < 0 || r.shuttlesPerHour < 0 {
		return rates{}, ErrNotSettleable("Rates and hours cannot be negative.")
	}
	if r.actualShuttles != nil || r.perHour {
		for _, hours := range []float64{r.baseHours, r.extraHours} {
			if hours > 99.99 || float64(models.HourHundredths(hours))/100 != hours {
				return rates{}, ErrNotSettleable("Enter hours to at most two decimal places, up to 99.99.")
			}
		}
	}
	return r, nil
}

// defaultLines builds the form's starting state: everyone who said they were
// coming, in every band of the session.
//
// No-shows are included deliberately. The court was booked for them, so the
// default is that they pay; the admin removes anyone they decide not to charge.
func defaultSettlementLines(db *gorm.DB, sessionID uuid.UUID, hasExtra bool) ([]LineInput, error) {
	var rsvps []models.RSVP
	if err := db.
		Where("session_id = ? AND status = ?", sessionID, models.RSVPStatusIn).
		Order("rsvp_timestamp ASC").
		Find(&rsvps).Error; err != nil {
		return nil, err
	}

	lines := make([]LineInput, 0, len(rsvps))
	for _, rsvp := range rsvps {
		lines = append(lines, LineInput{UserID: rsvp.UserID, InBase: true, InExtra: hasExtra})
	}
	var guests []models.GuestRSVP
	if err := db.Where("session_id = ? AND status = ?", sessionID, models.RSVPStatusIn).
		Order("rsvp_timestamp ASC, id ASC").Find(&guests).Error; err != nil {
		return nil, err
	}
	for _, guest := range guests {
		lines = append(lines, LineInput{UserID: guest.ChargedToUserID, GuestName: guest.GuestName, InBase: true, InExtra: hasExtra})
	}
	return lines, nil
}

// Preview costs a settlement without writing anything.
//
// The form re-previews on every change, so what the admin is looking at is
// always what pressing settle will post.
func (s *SettlementService) Preview(in SettleInput) (*SettlementPreview, error) {
	if err := rejectImportedSettlement(database.DB, in.SessionID); err != nil {
		return nil, err
	}
	r, err := s.resolveRates(in)
	if err != nil {
		return nil, err
	}

	lines := in.Lines
	if lines == nil {
		lines, err = defaultSettlementLines(database.DB, in.SessionID, r.hasExtra())
		if err != nil {
			return nil, err
		}
	}

	rosterNeedsReview := false
	if len(lines) > 0 {
		if err := validateSettlementMembers(database.DB, lines); err != nil {
			domainErr, ok := AsLedgerError(err)
			if in.Lines != nil || !ok || domainErr.Code != CodeNotSettleable {
				return nil, err
			}
			// Keep historical RSVPs and guest lines in the seed so the admin
			// can choose which lines to remove or assign to an approved payer.
			rosterNeedsReview = true
		}
	}

	stock, err := s.ledger.StockPosition(nil)
	if err != nil {
		return nil, err
	}

	preview, _, err := s.cost(in.SessionID, r, lines, stock, nil)
	if err != nil {
		return nil, err
	}
	if rosterNeedsReview {
		preview.RosterNeedsReview = true
		preview.Fingerprint = ""
	}
	return preview, nil
}

// shuttleValuer values a number of shuttles taken for a session and reports the
// stock left behind. Settling uses money.Stock.Consume; an amend substitutes the
// spec 018 rule that keeps the value already recorded for unchanged usage.
type shuttleValuer func(units int) (int64, money.Stock, error)

// bandCharge is one participant's share of one band, before comping.
type bandCharge struct {
	lineIndex int
	amount    int64
}

// cost works out the whole settlement: band totals, shuttle consumption, and
// each line's share. It writes nothing.
//
// Returns the preview plus the per-line amounts, so Settle can post exactly what
// Preview displayed.
func (s *SettlementService) cost(
	sessionID uuid.UUID,
	r rates,
	lines []LineInput,
	stock money.Stock,
	valuer shuttleValuer,
) (*SettlementPreview, []int64, error) {
	if valuer == nil {
		valuer = stock.Consume
	}
	if r.perHour {
		return s.costHours(sessionID, r, lines, stock, valuer)
	}
	if err := validateLines(lines, r.hasExtra()); err != nil {
		return nil, nil, err
	}

	// Shuttles come out of the bag before anything is charged, because the cost
	// of a shuttle depends on what is in the bag at that moment.
	baseUnits := r.baseShuttles()
	extraUnits := r.extraShuttles()
	if r.actualShuttles != nil {
		if *r.actualShuttles < 0 || *r.actualShuttles > 200 {
			return nil, nil, ErrNotSettleable("Enter a shuttle count from 0 to 200.")
		}
		baseUnits, extraUnits = *r.actualShuttles, 0
		if len(lines) > 0 && countHeads(lines, func(l LineInput) bool { return l.InBase }) == 0 {
			return nil, nil, ErrNotSettleable("Select at least one standard-hours player.")
		}
		if r.hasExtra() && countHeads(lines, func(l LineInput) bool { return l.InExtra }) == 0 {
			return nil, nil, ErrNotSettleable("Select at least one extra-hour player, or choose two hours.")
		}
	}

	baseShuttleCents, afterBase, err := valuer(baseUnits)
	if err != nil {
		return nil, nil, wrapStockShortfall(err, baseUnits+extraUnits, stock.Units)
	}
	extraShuttleCents, afterExtra, err := afterBase.Consume(extraUnits)
	if err != nil {
		return nil, nil, wrapStockShortfall(err, baseUnits+extraUnits, stock.Units)
	}
	if r.actualShuttles != nil && r.hasExtra() {
		// The physical count is for the whole session. Only its value is split.
		shares, err := money.SplitByWeights(baseShuttleCents,
			[]uuid.UUID{uuid.NewSHA1(sessionID, []byte("base")), uuid.NewSHA1(sessionID, []byte("extra"))},
			[]int{models.HourHundredths(r.baseHours), models.HourHundredths(r.extraHours)}, sessionID)
		if err != nil {
			return nil, nil, err
		}
		baseShuttleCents, extraShuttleCents = shares[0].AmountCents, shares[1].AmountCents
	}

	baseTotal := r.baseCourtCents() + baseShuttleCents
	extraTotal := r.extraCourtCents() + extraShuttleCents

	amounts := make([]int64, len(lines))

	// Each band is split among only its own participants. A player who went home
	// after the standard hours contributes nothing to the extension — flat
	// pro-rata across the whole night would make them subsidise it.
	baseCharges, err := splitBand(sessionID, baseTotal, lines, func(l LineInput) bool { return l.InBase })
	if err != nil {
		return nil, nil, err
	}
	extraCharges, err := splitBand(sessionID, extraTotal, lines, func(l LineInput) bool { return l.InExtra })
	if err != nil {
		return nil, nil, err
	}

	for _, charge := range append(baseCharges, extraCharges...) {
		amounts[charge.lineIndex] += charge.amount
	}

	// When everyone stays, split once so shares differ by at most one cent.
	if r.actualShuttles != nil && r.hasExtra() && countHeads(lines, func(l LineInput) bool { return l.InBase && l.InExtra }) == len(lines) {
		shares, err := splitBand(sessionID, baseTotal+extraTotal, lines, func(l LineInput) bool { return l.InBase })
		if err != nil {
			return nil, nil, err
		}
		for _, share := range shares {
			amounts[share.lineIndex] = share.amount
		}
	}
	bands := map[string]*BandView{
		"base": {
			Hours:        r.baseHours,
			CourtCents:   r.baseCourtCents(),
			ShuttleUnits: baseUnits,
			ShuttleCents: baseShuttleCents,
			TotalCents:   baseTotal,
			Heads:        countHeads(lines, func(l LineInput) bool { return l.InBase }),
		},
	}
	if r.hasExtra() {
		bands["extra"] = &BandView{
			Hours:        r.extraHours,
			CourtCents:   r.extraCourtCents(),
			ShuttleUnits: extraUnits,
			ShuttleCents: extraShuttleCents,
			TotalCents:   extraTotal,
			Heads:        countHeads(lines, func(l LineInput) bool { return l.InExtra }),
		}
	}

	preview := &SettlementPreview{
		Bands: bands,
		Totals: SettlementTotals{
			CourtCents:   r.baseCourtCents() + r.extraCourtCents(),
			ShuttleCents: baseShuttleCents + extraShuttleCents,
			ShuttleUnits: baseUnits + extraUnits,
		},

		StockAfter: StockView{Units: afterExtra.Units, AmountCents: afterExtra.ValueCents},
	}
	return s.finishCost(sessionID, r, preview, lines, amounts)
}

func (s *SettlementService) finishCost(sessionID uuid.UUID, r rates, preview *SettlementPreview, lines []LineInput, amounts []int64) (*SettlementPreview, []int64, error) {
	var comped int64
	// A comped player still counted as a head above, so nobody else's share
	// moved. Their waived amount is absorbed by the club rather than quietly
	// redistributed to the others.
	for i, line := range lines {
		if line.Comped {
			comped += amounts[i]
			amounts[i] = 0
		}
	}

	var charged int64
	for _, amount := range amounts {
		charged += amount
	}

	views, err := s.lineViews(lines, amounts)
	if err != nil {
		return nil, nil, err
	}

	preview.Lines = views
	preview.Totals.ChargedCents = charged
	preview.Totals.SurplusCents = -comped
	preview.Fingerprint = settlementFingerprint(sessionID, r, preview)
	return preview, amounts, nil
}

// splitBand divides a band's cost equally among its participants.
func splitBand(seed uuid.UUID, total int64, lines []LineInput, in func(LineInput) bool) ([]bandCharge, error) {
	indexByParticipant := map[uuid.UUID]int{}
	participants := make([]uuid.UUID, 0, len(lines))

	for i, line := range lines {
		if !in(line) {
			continue
		}
		// A member and each of their guests are separate heads, so each line
		// needs its own identity in the split even when the account is shared.
		key := uuid.NewSHA1(seed, []byte(fmt.Sprintf("%s|%s|%d", line.UserID, line.GuestName, i)))
		indexByParticipant[key] = i
		participants = append(participants, key)
	}

	if len(participants) == 0 || total == 0 {
		return nil, nil
	}

	shares, err := money.SplitLargestRemainder(total, participants, seed)
	if err != nil {
		return nil, err
	}

	charges := make([]bandCharge, 0, len(shares))
	for _, share := range shares {
		charges = append(charges, bandCharge{
			lineIndex: indexByParticipant[share.ParticipantID],
			amount:    share.AmountCents,
		})
	}
	return charges, nil
}

func countHeads(lines []LineInput, in func(LineInput) bool) int {
	var n int
	for _, line := range lines {
		if in(line) {
			n++
		}
	}
	return n
}

func validateLines(lines []LineInput, hasExtra bool) error {
	members := make(map[uuid.UUID]bool, len(lines))
	for _, line := range lines {
		// A member's own line appears once; each guest is a separate line.
		if line.GuestName == "" {
			if members[line.UserID] {
				return ErrNotSettleable("Each member can appear only once. Add a guest instead.")
			}
			members[line.UserID] = true
		}
		if line.UserID == uuid.Nil {
			return ErrNotSettleable("Every line must belong to a member.")
		}
		if !line.InBase && !line.InExtra {
			return ErrNotSettleable("A line that took part in nothing is not a line — remove it instead.")
		}
		if line.InExtra && !hasExtra {
			return ErrNotSettleable("Someone is marked for the extra hour, but this session did not run one.")
		}
	}
	return nil
}

// wrapStockShortfall reports the shortfall for the whole night rather than the
// band that happened to run out, so the admin buys enough the first time.
func wrapStockShortfall(err error, required, available int) error {
	var short *money.InsufficientStockError
	if errors.As(err, &short) {
		return ErrShuttleStockShort(required, available)
	}
	return err
}

// lineViews decorates costed lines with member names for display.
func (s *SettlementService) lineViews(lines []LineInput, amounts []int64) ([]ChargeLineView, error) {
	ids := make([]uuid.UUID, 0, len(lines))
	for _, line := range lines {
		ids = append(ids, line.UserID)
	}

	names := map[uuid.UUID]string{}
	if len(ids) > 0 {
		var users []models.User
		if err := database.DB.Where("id IN ?", ids).Find(&users).Error; err != nil {
			return nil, err
		}
		for _, u := range users {
			names[u.ID] = u.DisplayName()
		}
	}

	views := make([]ChargeLineView, 0, len(lines))
	for i, line := range lines {
		views = append(views, ChargeLineView{
			UserID:      line.UserID,
			Name:        names[line.UserID],
			HoursPlayed: line.HoursPlayed,
			GuestName:   line.GuestName,
			InBase:      line.InBase,
			InExtra:     line.InExtra,
			Comped:      line.Comped,
			AmountCents: amounts[i],
		})
	}
	return views, nil
}

// Settle posts the settlement.
//
// Lock current membership before the session and accounts. Default attendance
// is read again under the session lock, and a newly discovered payer requires
// acquiring a fresh membership lock set in a new transaction.
func (s *SettlementService) Settle(in SettleInput) (*models.Settlement, *SettlementPreview, error) {
	var settlement *models.Settlement
	var preview *SettlementPreview
	for range 3 {
		lines := in.Lines
		if lines == nil {
			var err error
			lines, err = defaultSettlementLines(database.DB, in.SessionID, false)
			if err != nil {
				return nil, nil, err
			}
		}
		ids := make([]uuid.UUID, 0, len(lines)+1)
		ids = append(ids, in.SettledBy)
		for _, line := range lines {
			ids = append(ids, line.UserID)
		}
		err := database.DB.Transaction(func(tx *gorm.DB) error {
			if err := lockFinancialTransactions(tx); err != nil {
				return err
			}
			var members []models.User
			if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).
				Where("id IN ?", ids).Order("id").Find(&members).Error; err != nil {
				return err
			}
			approved := make(map[uuid.UUID]bool, len(members))
			for _, member := range members {
				approved[member.ID] = member.IsApproved()
			}
			if err := requireMoneyActor(tx, in.SettledBy); err != nil {
				return err
			}
			var session models.Session
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
				First(&session, "id = ?", in.SessionID).Error; err != nil {
				return err
			}
			var err error
			settlement, preview, _, err = s.settleWithin(tx, session, in, settleOptions{approvedMembers: approved})
			return err
		})
		if errors.Is(err, errSettlementRosterChanged) && in.Lines == nil {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		return settlement, preview, nil
	}
	return nil, nil, errSettlementAttendanceChanged()
}

func idsForSettlementLines(lines []LineInput) []uuid.UUID {
	ids := make([]uuid.UUID, 0, len(lines))
	for _, line := range lines {
		ids = append(ids, line.UserID)
	}
	return ids
}

var errSettlementRosterChanged = errors.New("settlement attendance contains an unlocked member")

func errSettlementAttendanceChanged() error {
	return newLedgerError("preview_changed", 409, "Attendance changed. Review a new preview before confirming.")
}

// settleOptions carries what an amend changes about posting a settlement.
type settleOptions struct {
	// valuer replaces consuming shuttles at the stock average.
	valuer shuttleValuer
	// correctsTransactionID, reason, operationID and step link a replacement
	// to the version it replaces and to the reviewed submission.
	correctsTransactionID *uuid.UUID
	reason                string
	operationID           *uuid.UUID
	step                  *int16
	// occurredAt overrides the session-end date.
	occurredAt time.Time
	// quiet skips the charge notices: an amend sends one amended notice instead.
	quiet bool
	// originalMembers lets a member who is no longer approved stay on an amended
	// settlement when they were on the original. nil applies no member rule.
	originalMembers map[uuid.UUID]bool
	// approvedMembers records current eligibility for members locked by initial settlement.
	approvedMembers map[uuid.UUID]bool
}

// settleWithin posts a settlement in the caller's transaction. The caller holds
// the financial table lock and the session row lock.
func (s *SettlementService) settleWithin(tx *gorm.DB, session models.Session, in SettleInput, opts settleOptions) (*models.Settlement, *SettlementPreview, *models.Transaction, error) {
	if err := rejectImportedSettlement(tx, in.SessionID); err != nil {
		return nil, nil, nil, err
	}
	if session.Status == models.SessionStatusCancelled {
		return nil, nil, nil, ErrNotSettleable("This session was cancelled, so there is nothing to settle.")
	}

	var live int64
	if err := tx.Model(&models.Settlement{}).
		Where("session_id = ? AND reversed_at IS NULL", in.SessionID).
		Count(&live).Error; err != nil {
		return nil, nil, nil, err
	}
	if live > 0 {
		return nil, nil, nil, ErrSessionAlreadySettled()
	}

	r, err := s.resolveRates(in)
	if err != nil {
		return nil, nil, nil, err
	}

	lines := in.Lines
	if lines == nil {
		lines, err = defaultSettlementLines(tx, in.SessionID, r.hasExtra())
		if err != nil {
			return nil, nil, nil, err
		}
	}
	if len(lines) == 0 {
		return nil, nil, nil, ErrNotSettleable("Nobody is on this settlement.")
	}

	if opts.approvedMembers != nil {
		for _, line := range lines {
			approved, locked := opts.approvedMembers[line.UserID]
			if !locked && in.Lines == nil {
				return nil, nil, nil, errSettlementRosterChanged
			}
			if !approved {
				return nil, nil, nil, ErrNotSettleable("Each participant must be an approved club member.")
			}
		}
	}
	if in.expenseForm {
		if session.EndsAt == nil || !session.EndsAt.Before(utils.NowInSydney()) {
			return nil, nil, nil, ErrNotSettleable("This session has not finished yet.")
		}
		if err := rejectExpenseGuests(tx, session.ID); err != nil {
			return nil, nil, nil, err
		}
	}

	if in.defaultExpenseRoster {
		var attendance struct{ Selected, Total int64 }
		if err := tx.Model(&models.RSVP{}).
			Select("COUNT(*) FILTER (WHERE user_id IN ?) AS selected, COUNT(*) AS total", idsForSettlementLines(lines)).
			Where("session_id = ? AND status = ?", session.ID, models.RSVPStatusIn).Scan(&attendance).Error; err != nil {
			return nil, nil, nil, err
		}
		if attendance.Selected != int64(len(lines)) || attendance.Total != attendance.Selected {
			return nil, nil, nil, errSettlementAttendanceChanged()
		}
	}

	// Acquire all affected account locks in the ledger's global order before
	// reading stock. Locking stock alone first can deadlock with a purchase.
	var accounts []models.Account
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("kind != ? OR user_id IN ?", models.AccountKindPlayer, idsForSettlementLines(lines)).Order("id").Find(&accounts).Error; err != nil {
		return nil, nil, nil, err
	}
	if opts.originalMembers != nil {
		if err := validateAmendMembers(tx, lines, opts.originalMembers); err != nil {
			return nil, nil, nil, err
		}
	}
	stock, err := s.ledger.StockPosition(tx)
	if err != nil {
		return nil, nil, nil, err
	}

	costed, amounts, err := s.cost(in.SessionID, r, lines, stock, opts.valuer)
	if err != nil {
		return nil, nil, nil, err
	}
	if in.ExpectedPreview != "" && in.ExpectedPreview != costed.Fingerprint {
		return nil, nil, nil, newLedgerError("preview_changed", 409, "The expense has changed. Review a new preview before confirming.")
	}

	movements, err := s.movements(tx, r, costed, lines, amounts)
	if err != nil {
		return nil, nil, nil, err
	}

	occurredAt := opts.occurredAt
	if occurredAt.IsZero() {
		occurredAt = settlementOccurredAt(session)
	}
	txn, err := s.ledger.PostWithin(tx, PostInput{
		Kind:                  models.TxnSessionSettlement,
		SessionID:             &in.SessionID,
		CorrectsTransactionID: opts.correctsTransactionID,
		CorrectionReason:      opts.reason,
		MoneyOperationID:      opts.operationID,
		OperationStep:         opts.step,
		Description:           settlementDescription(session, r),
		OccurredAt:            occurredAt,
		CreatedBy:             in.SettledBy,
		Movements:             movements,
	})
	if err != nil {
		return nil, nil, nil, err
	}

	record := models.Settlement{
		SessionID:        in.SessionID,
		HourBands:        costed.HourBands,
		ActualShuttles:   r.actualShuttles,
		TransactionID:    txn.ID,
		BaseHours:        r.baseHours,
		BaseRateCents:    r.baseRateCents,
		ExtraHours:       r.extraHours,
		ExtraRateCents:   r.extraRateCents,
		ShuttlesPerHour:  r.shuttlesPerHour,
		BaseShuttleCents: costed.Bands["base"].ShuttleCents,
		BaseShuttleUnits: costed.Bands["base"].ShuttleUnits,
		SettledAt:        utils.NowInSydney(),
		SettledBy:        in.SettledBy,
	}
	if extra, ok := costed.Bands["extra"]; ok {
		record.ExtraShuttleCents = extra.ShuttleCents
		record.ExtraShuttleUnits = extra.ShuttleUnits
	}
	if err := tx.Create(&record).Error; err != nil {
		return nil, nil, nil, err
	}

	for i, line := range lines {
		chargeLine := models.ChargeLine{
			HoursPlayed:  costed.Lines[i].HoursPlayed,
			SettlementID: record.ID,
			UserID:       line.UserID,
			GuestName:    line.GuestName,
			InBase:       costed.Lines[i].InBase,
			InExtra:      costed.Lines[i].InExtra,
			Comped:       line.Comped,
			AmountCents:  amounts[i],
		}
		if err := tx.Create(&chargeLine).Error; err != nil {
			return nil, nil, nil, err
		}
	}

	if !opts.quiet {
		if err := s.queueChargesWithin(tx, session, record, costed.Lines, nil, ""); err != nil {
			return nil, nil, nil, err
		}
	}
	return &record, costed, txn, nil
}

// movements turns a costed settlement into ledger movements.
//
// Notably absent: the bank. Settling moves nothing in or out of the club's cash
// — that happened earlier, when members topped up and when the admin bought
// court credit and shuttles. This only draws down what was already paid for.
func (s *SettlementService) movements(
	tx *gorm.DB,
	r rates,
	preview *SettlementPreview,
	lines []LineInput,
	amounts []int64,
) ([]Movement, error) {
	courtCredit, err := s.ledger.ClubAccountID(tx, models.AccountKindCourtCredit)
	if err != nil {
		return nil, err
	}
	shuttleStock, err := s.ledger.ClubAccountID(tx, models.AccountKindShuttleStock)
	if err != nil {
		return nil, err
	}

	units := -preview.Totals.ShuttleUnits
	movements := []Movement{
		{AccountID: courtCredit, AmountCents: -preview.Totals.CourtCents},
		{AccountID: shuttleStock, AmountCents: -preview.Totals.ShuttleCents, Units: &units},
	}

	// One movement per account, not per line — a member hosting a guest is
	// charged once for both.
	byAccount := map[uuid.UUID]int64{}
	order := make([]uuid.UUID, 0, len(lines))
	for i, line := range lines {
		if amounts[i] == 0 {
			continue
		}
		accountID, err := playerAccountID(tx, line.UserID)
		if err != nil {
			return nil, err
		}
		if _, seen := byAccount[accountID]; !seen {
			order = append(order, accountID)
		}
		byAccount[accountID] += amounts[i]
	}
	for _, accountID := range order {
		movements = append(movements, Movement{AccountID: accountID, AmountCents: -byAccount[accountID]})
	}

	if preview.Totals.SurplusCents != 0 {
		surplus, err := s.ledger.ClubAccountID(tx, models.AccountKindSurplus)
		if err != nil {
			return nil, err
		}
		movements = append(movements, Movement{AccountID: surplus, AmountCents: preview.Totals.SurplusCents})
	}

	return movements, nil
}

func settlementDescription(session models.Session, r rates) string {
	if r.hasExtra() {
		return fmt.Sprintf("%s — %gh + %gh extra", session.Title, r.baseHours, r.extraHours)
	}
	return fmt.Sprintf("%s — %gh", session.Title, r.baseHours)
}

// settlementOccurredAt dates the charge to the night played, not the night the
// admin got round to entering it.
func settlementOccurredAt(session models.Session) time.Time {
	if session.EndsAt != nil {
		return session.EndsAt.In(utils.SydneyLocation)
	}
	return utils.NowInSydney()
}

// ReverseSettlement undoes a settled session.
//
// It reverses the underlying ledger transaction — which unwinds the charges,
// the court credit and the shuttles, count included — and stamps the settlement,
// which frees the session to be settled again. Both the original and its
// reversal stay visible: the point of an append-only ledger is that a correction
// is a second fact, not the erasure of the first.
func (s *SettlementService) ReverseSettlement(settlementID uuid.UUID, reason string, reversedBy uuid.UUID) (*models.Transaction, error) {
	var reference models.Settlement
	if err := database.DB.First(&reference, "id = ?", settlementID).Error; err != nil {
		return nil, err
	}
	reason = strings.TrimSpace(reason)
	members, err := transactionMemberIDs(database.DB, reference.TransactionID)
	if err != nil {
		return nil, err
	}
	var reversal *models.Transaction
	err = database.DB.Transaction(func(tx *gorm.DB) error {
		if err := lockFinancialTransactions(tx); err != nil {
			return err
		}
		// Authorize legacy reversals under the same member locks as keyed requests.
		if !slices.Contains(members, reversedBy) {
			members = append(members, reversedBy)
		}
		if err := lockMoneyMembers(tx, members); err != nil {
			return err
		}
		if err := requireMoneyActor(tx, reversedBy); err != nil {
			return err
		}
		var err error
		reversal, err = s.reverseSettlementWithin(tx, reference.SessionID, settlementID, reversedBy, reversalOptions{Description: reason, Reason: reason})
		return err
	})
	if err != nil {
		return nil, err
	}
	return reversal, nil
}

// ReplayableSettlementReversal resolves the immutable settlement version and uses
// the same durable operation as a reversal submitted by transaction ID.
func (s *SettlementService) ReplayableSettlementReversal(settlementID uuid.UUID, reason string, requestID uuid.UUID, actor *models.User) (*models.Transaction, error) {
	var record models.Settlement
	if err := database.DB.Model(&models.Settlement{}).
		Joins("JOIN transactions t ON t.id = settlements.transaction_id AND t.session_id = settlements.session_id AND t.kind = ?", models.TxnSessionSettlement).
		Where("settlements.id = ?", settlementID).First(&record).Error; err != nil {
		return nil, err
	}
	return NewTransactionCorrector(s.ledger).Reverse(record.TransactionID, reason, requestID, actor)
}

// reverseSettlementWithin reverses a settlement in the caller's transaction,
// which already holds the financial table lock. It locks the session, then the
// settlement, then (through the ledger) the original transaction and accounts.
// With opts.Amend the charge reversal notices are not queued: the amend that
// called it sends one amended notice per changed member instead.
func (s *SettlementService) reverseSettlementWithin(tx *gorm.DB, sessionID, settlementID, reversedBy uuid.UUID, opts reversalOptions) (*models.Transaction, error) {
	var session models.Session
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&session, "id = ?", sessionID).Error; err != nil {
		return nil, err
	}
	var settlement models.Settlement
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Preload("Lines").First(&settlement, "id = ?", settlementID).Error; err != nil {
		return nil, err
	}
	if settlement.SessionID != session.ID {
		return nil, ErrNotSettleable("The settlement does not belong to this session.")
	}
	if !settlement.IsLive() {
		return nil, ErrTransactionAlreadyReversed()
	}
	if opts.Description == "" {
		opts.Description = "Settlement reversed"
	}
	var original models.Transaction
	if err := tx.First(&original, "id = ?", settlement.TransactionID).Error; err != nil {
		return nil, err
	}
	if original.Kind != models.TxnSessionSettlement || original.SessionID == nil || *original.SessionID != session.ID {
		return nil, ErrNotSettleable("The settlement does not reference its session's charge transaction.")
	}
	reversal, err := s.ledger.reverseTransactionWithin(tx, settlement.TransactionID, reversedBy, opts)
	if err != nil {
		return nil, err
	}
	now := utils.NowInSydney()
	if err := tx.Model(&settlement).Updates(map[string]any{"reversed_at": now, "reversed_by": reversedBy}).Error; err != nil {
		return nil, err
	}
	if err := suppressSettlementReceiptsWithin(tx, settlementID); err != nil {
		return nil, err
	}
	if opts.Amend {
		return reversal, nil
	}
	lines := make([]ChargeLineView, 0, len(settlement.Lines))
	for _, line := range settlement.Lines {
		lines = append(lines, ChargeLineView{UserID: line.UserID, AmountCents: line.AmountCents})
	}
	if err := s.queueChargesWithin(tx, session, settlement, lines, reversal, opts.Reason); err != nil {
		return nil, err
	}
	return reversal, nil
}

// LiveSettlementForSession returns the settlement currently standing for a
// session, if there is one.
func (s *SettlementService) LiveSettlementForSession(sessionID uuid.UUID) (*models.Settlement, error) {
	var settlement models.Settlement
	err := database.DB.Preload("Lines").
		Where("session_id = ? AND reversed_at IS NULL", sessionID).
		First(&settlement).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &settlement, nil
}

// PastSessionView is one row of the history list.
type PastSessionView struct {
	ImportedDate string               `json:"imported_date,omitempty"`
	DateBasis    string               `json:"date_basis,omitempty"`
	SessionID    uuid.UUID            `json:"session_id"`
	Title        string               `json:"title"`
	Status       models.SessionStatus `json:"status,omitempty"`
	StartsAt     *time.Time           `json:"starts_at,omitempty"`
	EndsAt       *time.Time           `json:"ends_at,omitempty"`
	Settled      bool                 `json:"settled"`
	TotalCents   int64                `json:"total_cents"`
	PlayerCount  int                  `json:"player_count"`
}

// ListPastSessions returns sessions that have finished, newest first.
//
// A finished session nobody has costed yet still appears, marked unsettled. It
// is exactly the thing the admin needs reminding about, so hiding it would be
// the wrong kindness.
// historyQuery combines scheduled sessions with imported date-only sessions.
// All source rows for a play date form one session, including extra-hour rows.
const historyQuery = importedSessionsQuery + `, history AS (
 SELECT s.id AS session_id, s.title, s.status, s.starts_at, s.ends_at,
        (st.id IS NOT NULL) AS settled,
        COALESCE(charges.total_cents,0) AS total_cents,
        COALESCE(charges.player_count,0) AS player_count,
        ''::text AS imported_date, ''::text AS date_basis, s.ends_at AS sort_at,
        (COALESCE(s.starts_at, s.ends_at) AT TIME ZONE 'Australia/Sydney')::date AS play_date
 FROM sessions s
 LEFT JOIN settlements st ON st.session_id=s.id AND st.reversed_at IS NULL
 LEFT JOIN (SELECT settlement_id,SUM(amount_cents) AS total_cents,COUNT(*) AS player_count
            FROM charge_lines GROUP BY settlement_id) charges ON charges.settlement_id=st.id
 WHERE s.ends_at IS NOT NULL AND s.ends_at < ?
   AND NOT EXISTS (SELECT 1 FROM imported_schedule matched WHERE matched.session_id = s.id)
 UNION ALL
 SELECT i.session_id,i.title,NULL::text,NULL::timestamptz,NULL::timestamptz,true,i.total_cents,
        (SELECT COUNT(DISTINCT c.participant_id) FROM splitwise_changes c
         JOIN splitwise_records r ON r.id=c.record_id
         WHERE r.import_id=i.import_id AND r.played_date=i.played_date
           AND r.is_session=true AND c.charge_cents>0),
        to_char(i.played_date,'YYYY-MM-DD'), i.date_basis,
        i.played_date::timestamp AT TIME ZONE 'Australia/Sydney',
        i.played_date::date
 FROM imported i
)`

// PlayDateRange limits history to sessions played on a span of Sydney calendar
// days. Both ends are inclusive, and a nil end is open.
type PlayDateRange struct {
	From *time.Time
	To   *time.Time
}

// where returns the filter over history.play_date. The day is compared as a
// date, never as an instant, so daylight saving cannot move a boundary: a game
// at 00:30 Sydney time belongs to that Sydney day although it is the previous
// day in UTC.
func (r PlayDateRange) where() (string, []any) {
	clause, args := "", []any{}
	add := func(day *time.Time, comparison string) {
		if day == nil {
			return
		}
		if clause == "" {
			clause = " WHERE "
		} else {
			clause += " AND "
		}
		clause += "play_date " + comparison + " ?::date"
		args = append(args, day.In(utils.SydneyLocation).Format("2006-01-02"))
	}
	add(r.From, ">=")
	add(r.To, "<=")
	return clause, args
}

// ListPastSessions pages through history, newest first. session_id breaks ties
// between sessions that ended together, so the order is total and consecutive
// pages neither repeat nor skip a row.
func (s *SettlementService) ListPastSessions(limit, offset int, between PlayDateRange) ([]PastSessionView, int64, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	now := utils.NowInSydney()
	where, filterArgs := between.where()
	args := append([]any{now}, filterArgs...)
	var total int64
	if err := database.DB.Raw(historyQuery+" SELECT COUNT(*) FROM history"+where, args...).Scan(&total).Error; err != nil {
		return nil, 0, err
	}
	var views []PastSessionView
	err := database.DB.Raw(historyQuery+" SELECT * FROM history"+where+" ORDER BY sort_at DESC, session_id DESC LIMIT ? OFFSET ?",
		append(args, limit, offset)...).Scan(&views).Error
	return views, total, err
}

// SettlementView is the full breakdown of a settled session.
type SettlementView struct {
	HourBands    []BandView           `json:"hour_bands,omitempty"`
	SettlementID *uuid.UUID           `json:"settlement_id,omitempty"`
	Imported     *ImportedSessionView `json:"imported,omitempty"`
	Session      SessionSummary       `json:"session"`
	Rates        SettlementRates      `json:"rates"`
	Bands        map[string]*BandView `json:"bands"`
	Totals       SettlementTotals     `json:"totals"`
	Lines        []ChargeLineView     `json:"lines"`
	SettledAt    time.Time            `json:"settled_at"`
	ReversedAt   *time.Time           `json:"reversed_at"`
	// TransactionID is the version's ledger transaction, which the amend and
	// reverse routes take. Amended, Reason and History describe its chain.
	TransactionID *uuid.UUID          `json:"transaction_id,omitempty"`
	Amended       bool                `json:"amended"`
	Reason        string              `json:"reason,omitempty"`
	History       []LedgerHistoryItem `json:"history,omitempty"`
}

type SessionSummary struct {
	ID       uuid.UUID  `json:"id"`
	Title    string     `json:"title"`
	StartsAt *time.Time `json:"starts_at,omitempty"`
	EndsAt   *time.Time `json:"ends_at,omitempty"`
}

// SettlementRates is the snapshot a settlement was costed at.
type SettlementRates struct {
	ActualShuttles  *int    `json:"actual_shuttles,omitempty"`
	BaseHours       float64 `json:"base_hours"`
	BaseRateCents   int64   `json:"base_rate_cents"`
	ExtraHours      float64 `json:"extra_hours"`
	ExtraRateCents  int64   `json:"extra_rate_cents"`
	ShuttlesPerHour float64 `json:"shuttles_per_hour"`
}

// SettlementForSession rebuilds a settled session's breakdown from what was
// stored, not from current club settings — a session viewed a year later still
// shows what it actually cost.
func (s *SettlementService) SettlementForSession(sessionID uuid.UUID) (*SettlementView, error) {
	return s.SettlementForSessionVersion(sessionID, uuid.Nil)
}

func (s *SettlementService) SettlementForSessionVersion(sessionID, settlementID uuid.UUID) (*SettlementView, error) {
	if settlementID != uuid.Nil {
		var record models.Settlement
		err := database.DB.Preload("Lines").Where("id = ? AND session_id = ?", settlementID, sessionID).First(&record).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		return s.settlementView(sessionID, &record)
	}
	if imported, err := importedSessionView(sessionID); err != nil || imported != nil {
		return imported, err
	}
	settlement, err := s.LiveSettlementForSession(sessionID)
	if err != nil {
		return nil, err
	}
	if settlement == nil {
		return nil, nil
	}

	return s.settlementView(sessionID, settlement)
}

func (s *SettlementService) settlementView(sessionID uuid.UUID, settlement *models.Settlement) (*SettlementView, error) {
	var session models.Session
	if err := database.DB.First(&session, "id = ?", sessionID).Error; err != nil {
		return nil, err
	}

	lines := make([]ChargeLineView, 0, len(settlement.Lines))
	userIDs := make([]uuid.UUID, 0, len(settlement.Lines))
	for _, line := range settlement.Lines {
		userIDs = append(userIDs, line.UserID)
	}

	names := map[uuid.UUID]string{}
	if len(userIDs) > 0 {
		var users []models.User
		if err := database.DB.Where("id IN ?", userIDs).Find(&users).Error; err != nil {
			return nil, err
		}
		for _, u := range users {
			names[u.ID] = u.DisplayName()
		}
	}

	var charged int64
	var baseHeads, extraHeads int
	for _, line := range settlement.Lines {
		charged += line.AmountCents
		if line.InBase {
			baseHeads++
		}
		if line.InExtra {
			extraHeads++
		}
		lines = append(lines, ChargeLineView{
			UserID:      line.UserID,
			Name:        names[line.UserID],
			HoursPlayed: line.HoursPlayed,
			GuestName:   line.GuestName,
			InBase:      line.InBase,
			InExtra:     line.InExtra,
			Comped:      line.Comped,
			AmountCents: line.AmountCents,
		})
	}

	baseCourt := int64(settlement.BaseHours * float64(settlement.BaseRateCents))
	extraCourt := int64(settlement.ExtraHours * float64(settlement.ExtraRateCents))
	if settlement.ActualShuttles != nil || len(settlement.HourBands) > 0 {
		baseCourt = models.CountedCourtCents(settlement.BaseHours, settlement.BaseRateCents)
		extraCourt = models.CountedCourtCents(settlement.ExtraHours, settlement.ExtraRateCents)
	}

	bands := map[string]*BandView{
		"base": {
			Hours:        settlement.BaseHours,
			CourtCents:   baseCourt,
			ShuttleUnits: settlement.BaseShuttleUnits,
			ShuttleCents: settlement.BaseShuttleCents,
			TotalCents:   baseCourt + settlement.BaseShuttleCents,
			Heads:        baseHeads,
		},
	}
	if settlement.ExtraHours > 0 {
		bands["extra"] = &BandView{
			Hours:        settlement.ExtraHours,
			CourtCents:   extraCourt,
			ShuttleUnits: settlement.ExtraShuttleUnits,
			ShuttleCents: settlement.ExtraShuttleCents,
			TotalCents:   extraCourt + settlement.ExtraShuttleCents,
			Heads:        extraHeads,
		}
	}

	consumed := settlement.CourtCents() + settlement.ShuttleCents()

	view := &SettlementView{
		HourBands:    settlement.HourBands,
		SettlementID: &settlement.ID,
		Session: SessionSummary{
			ID:       session.ID,
			Title:    session.Title,
			StartsAt: session.StartsAt,
			EndsAt:   session.EndsAt,
		},
		Rates: SettlementRates{
			ActualShuttles:  settlement.ActualShuttles,
			BaseHours:       settlement.BaseHours,
			BaseRateCents:   settlement.BaseRateCents,
			ExtraHours:      settlement.ExtraHours,
			ExtraRateCents:  settlement.ExtraRateCents,
			ShuttlesPerHour: settlement.ShuttlesPerHour,
		},
		Bands: bands,
		Totals: SettlementTotals{
			CourtCents:   settlement.CourtCents(),
			ShuttleCents: settlement.ShuttleCents(),
			ShuttleUnits: settlement.BaseShuttleUnits + settlement.ExtraShuttleUnits,
			ChargedCents: charged,
			SurplusCents: charged - consumed,
		},
		Lines:         lines,
		SettledAt:     settlement.SettledAt,
		ReversedAt:    settlement.ReversedAt,
		TransactionID: &settlement.TransactionID,
	}
	if err := settlementChainDetails(database.DB, view, settlement.TransactionID); err != nil {
		return nil, err
	}
	return view, nil
}

// TransactionalNotificationQueue captures intent under the money transaction.
type BalanceNotifier interface {
	QueueNotificationWithin(*gorm.DB, *models.Notification, string, time.Time, time.Time) (*models.NotificationOutbox, error)
}

func (s *SettlementService) WithNotifier(notifier BalanceNotifier) *SettlementService {
	s.notifier = notifier
	s.ledger.notifier = notifier
	return s
}

// settlementFingerprint binds the reviewed costs to their inputs and rates.
// It is a concurrency token, not an authorization token; routes enforce access.
func settlementFingerprint(id uuid.UUID, r rates, p *SettlementPreview) string {
	value := struct {
		ID      uuid.UUID
		Hours   [2]float64
		Rates   [2]int64
		Actual  *int
		Preview *SettlementPreview
	}{id, [2]float64{r.baseHours, r.extraHours}, [2]int64{r.baseRateCents, r.extraRateCents}, r.actualShuttles, p}
	data, _ := json.Marshal(value)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
