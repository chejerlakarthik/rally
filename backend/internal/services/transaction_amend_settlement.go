package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/weekday-masters/backend/internal/models"
	"github.com/weekday-masters/backend/internal/services/money"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// orderChargeLines keeps a settlement's lines in the order they were entered,
// which is the order the split was seeded with.
func orderChargeLines(db *gorm.DB) *gorm.DB { return db.Order("created_at, id") }

// settlementSeedInput rebuilds the advanced settlement form from what a
// settlement recorded, never from current club defaults. A settlement recorded
// without a shuttle count opens with its recorded unit total as the count, so
// the amend becomes an actual-count settlement.
func settlementSeedInput(s *models.Settlement) SettlementAmendInput {
	units := s.BaseShuttleUnits + s.ExtraShuttleUnits
	if s.ActualShuttles != nil {
		units = *s.ActualShuttles
	}
	perHour := len(s.HourBands) > 0
	lines := make([]LineInput, 0, len(s.Lines))
	for _, l := range s.Lines {
		line := LineInput{UserID: l.UserID, GuestName: l.GuestName, InBase: l.InBase, InExtra: l.InExtra, Comped: l.Comped}
		if perHour && l.HoursPlayed != nil {
			line.HoursPlayed = slices.Clone(l.HoursPlayed)
			slices.Sort(line.HoursPlayed)
		}
		lines = append(lines, line)
	}
	base, baseRate, extra, extraRate, perHourShuttles := s.BaseHours, s.BaseRateCents, s.ExtraHours, s.ExtraRateCents, s.ShuttlesPerHour
	return SettlementAmendInput{
		PerHour: perHour, ActualShuttles: &units,
		BaseHours: &base, BaseRateCents: &baseRate, ExtraHours: &extra, ExtraRateCents: &extraRate,
		ShuttlesPerHour: &perHourShuttles, Lines: lines,
	}
}

// rejectFixedSettlementFields refuses a request that changes base hours or
// shuttles per hour. Both come from the recorded settlement: the form shows them
// but does not edit them, and an API caller may send them only unchanged.
func rejectFixedSettlementFields(in, seed SettlementAmendInput) error {
	differs := func(sent, recorded *float64) bool {
		return sent != nil && recorded != nil && models.HourHundredths(*sent) != models.HourHundredths(*recorded)
	}
	if differs(in.BaseHours, seed.BaseHours) {
		return errFixedFieldChanged("Base hours")
	}
	if differs(in.ShuttlesPerHour, seed.ShuttlesPerHour) {
		return errFixedFieldChanged("Shuttles per hour")
	}
	return nil
}

// fillSettlementInput takes anything the request left out from the version
// being amended.
func fillSettlementInput(in, seed SettlementAmendInput) SettlementAmendInput {
	if in.ActualShuttles == nil {
		in.ActualShuttles = seed.ActualShuttles
	}
	if in.BaseHours == nil {
		in.BaseHours = seed.BaseHours
	}
	if in.BaseRateCents == nil {
		in.BaseRateCents = seed.BaseRateCents
	}
	if in.ExtraHours == nil {
		in.ExtraHours = seed.ExtraHours
	}
	if in.ExtraRateCents == nil {
		in.ExtraRateCents = seed.ExtraRateCents
	}
	if in.ShuttlesPerHour == nil {
		in.ShuttlesPerHour = seed.ShuttlesPerHour
	}
	if in.Lines == nil {
		in.Lines = seed.Lines
	}
	in.ExpectedPreview = ""
	return in
}

// normalizedSettlementInput is the comparable form of a settlement request.
// Every line is reduced to the slots it played, so a band line (in_base,
// in_extra) and the per-hour line the amend form sends for the same attendance
// compare equal. PerHour is the costing mode the request will actually use.
type normalizedSettlementInput struct {
	PerHour         bool
	ActualShuttles  *int
	BaseHours       float64
	BaseRateCents   int64
	ExtraHours      float64
	ExtraRateCents  int64
	ShuttlesPerHour float64
	Lines           []normalizedLine
}

type normalizedLine struct {
	UserID    uuid.UUID
	GuestName string
	Slots     []int
	Comped    bool
}

// slotCounts is how many hour slots the base and extra bands have: each band
// starts a new slot and a fractional final slot still counts, as in costHours.
func slotCounts(base, extra *float64) (int, int) {
	count := func(v *float64) int {
		if v == nil || *v <= 0 {
			return 0
		}
		return (models.HourHundredths(*v) + 99) / 100
	}
	return count(base), count(extra)
}

// lineSlots is the sorted list of slots a line played.
func lineSlots(line LineInput, baseSlots, extraSlots int) []int {
	if line.HoursPlayed != nil {
		slots := slices.Clone(line.HoursPlayed)
		slices.Sort(slots)
		return slots
	}
	slots := []int{}
	if line.InBase {
		for h := 1; h <= baseSlots; h++ {
			slots = append(slots, h)
		}
	}
	if line.InExtra {
		for h := baseSlots + 1; h <= baseSlots+extraSlots; h++ {
			slots = append(slots, h)
		}
	}
	return slots
}

// usesPerHour reports whether a request is costed hour by hour.
func usesPerHour(in SettlementAmendInput) bool {
	if in.PerHour {
		return true
	}
	for _, line := range in.Lines {
		if line.HoursPlayed != nil {
			return true
		}
	}
	return false
}

// keepBandRules lets an amend of a band settlement keep the band rules when the
// form sends per-hour lines. The amend form always sends hours_played, so an
// untouched band settlement arrives as per-hour lines; costing those by the
// hour could move a spare cent and send a notice nobody intended. When every
// line played exactly the base slots, exactly the extra slots, or both, the
// attendance is a band layout with the same band headcounts, so it is costed
// by the original band rules. Any other layout needs the per-hour rules.
func keepBandRules(in SettlementAmendInput, originalPerHour bool) SettlementAmendInput {
	if originalPerHour || !usesPerHour(in) {
		return in
	}
	baseSlots, extraSlots := slotCounts(in.BaseHours, in.ExtraHours)
	lines := make([]LineInput, len(in.Lines))
	for i, line := range in.Lines {
		slots := lineSlots(line, baseSlots, extraSlots)
		inBase := len(slots) > 0 && slots[0] == 1
		inExtra := len(slots) > 0 && slots[len(slots)-1] == baseSlots+extraSlots && slots[len(slots)-1] > baseSlots
		band := LineInput{UserID: line.UserID, GuestName: line.GuestName, InBase: inBase, InExtra: inExtra, Comped: line.Comped}
		if (!inBase && !inExtra) || !slices.Equal(slots, lineSlots(band, baseSlots, extraSlots)) {
			return in
		}
		lines[i] = band
	}
	in.PerHour, in.Lines = false, lines
	return in
}

func normalizeSettlementInput(in SettlementAmendInput) normalizedSettlementInput {
	out := normalizedSettlementInput{PerHour: usesPerHour(in), ActualShuttles: in.ActualShuttles, Lines: []normalizedLine{}}
	deref := func(v *float64) float64 {
		if v == nil {
			return 0
		}
		return float64(models.HourHundredths(*v)) / 100
	}
	out.BaseHours, out.ExtraHours, out.ShuttlesPerHour = deref(in.BaseHours), deref(in.ExtraHours), deref(in.ShuttlesPerHour)
	if in.BaseRateCents != nil {
		out.BaseRateCents = *in.BaseRateCents
	}
	if in.ExtraRateCents != nil {
		out.ExtraRateCents = *in.ExtraRateCents
	}
	baseSlots, extraSlots := slotCounts(in.BaseHours, in.ExtraHours)
	for _, line := range in.Lines {
		out.Lines = append(out.Lines, normalizedLine{UserID: line.UserID, GuestName: line.GuestName, Comped: line.Comped, Slots: lineSlots(line, baseSlots, extraSlots)})
	}
	// The amounts do not depend on line order, so neither does "no change".
	slices.SortFunc(out.Lines, func(a, b normalizedLine) int {
		if c := strings.Compare(a.UserID.String(), b.UserID.String()); c != 0 {
			return c
		}
		if c := strings.Compare(a.GuestName, b.GuestName); c != 0 {
			return c
		}
		if c := strings.Compare(fmt.Sprint(a.Slots), fmt.Sprint(b.Slots)); c != 0 {
			return c
		}
		switch {
		case a.Comped == b.Comped:
			return 0
		case a.Comped:
			return 1
		default:
			return -1
		}
	})
	return out
}

func sameJSON(a, b any) bool {
	left, errA := json.Marshal(a)
	right, errB := json.Marshal(b)
	return errA == nil && errB == nil && string(left) == string(right)
}

// amendShuttleValuer values an amended settlement's shuttles without recosting
// unchanged usage at today's average (spec 018). The original consumed (U0, V0);
// after its reversal the bag holds `after`, which includes them again.
//
//   - U1 = U0: V0.
//   - U1 < U0: V0 × U1 / U0, rounded half up; the rest returns to stock.
//   - U1 > U0: V0 plus U1 − U0 shuttles valued from `after` by the existing
//     nearest-cent stock rule.
//
// Two guards keep the bag valid: emptying it takes all its value, and no amend
// takes more value than the bag holds.
func amendShuttleValuer(after money.Stock, u0 int, v0 int64) shuttleValuer {
	return func(u1 int) (int64, money.Stock, error) {
		if u1 < 0 {
			return 0, after, money.ErrNegativeUnits
		}
		if u1 > after.Units {
			return 0, after, &money.InsufficientStockError{RequiredUnits: u1, AvailableUnits: after.Units}
		}
		var value int64
		switch {
		case u1 == u0:
			value = v0
		case u1 < u0:
			value = roundHalfUp(v0*int64(u1), int64(u0))
		default:
			extra, _, err := after.Consume(u1 - u0)
			if err != nil {
				return 0, after, err
			}
			value = v0 + extra
		}
		if u1 == after.Units || value > after.ValueCents {
			value = after.ValueCents
		}
		if value < 0 {
			value = 0
		}
		return value, money.Stock{ValueCents: after.ValueCents - value, Units: after.Units - u1}, nil
	}
}

// roundHalfUp divides two non-negative integers, rounding halves up.
func roundHalfUp(num, den int64) int64 {
	if den <= 0 {
		return 0
	}
	return (2*num + den) / (2 * den)
}

// validateAmendMembers lets a member who is no longer approved stay on an
// amended settlement only when they were on the original.
func validateAmendMembers(tx *gorm.DB, lines []LineInput, original map[uuid.UUID]bool) error {
	ids := make([]uuid.UUID, 0, len(lines))
	seen := map[uuid.UUID]bool{}
	for _, line := range lines {
		if !seen[line.UserID] {
			seen[line.UserID] = true
			ids = append(ids, line.UserID)
		}
	}
	var users []models.User
	if err := tx.Where("id IN ?", ids).Find(&users).Error; err != nil {
		return err
	}
	if len(users) != len(ids) {
		return ErrNotSettleable("Every line must belong to a club member.")
	}
	for _, u := range users {
		if u.MembershipStatus != models.MembershipApproved && !original[u.ID] {
			return ErrNotSettleable(u.DisplayName() + " is not an approved member, so they cannot be added. A removed member can stay only if they were on the original.")
		}
	}
	return nil
}

// amendSettlementWithin reverses a session's live settlement and posts its
// replacement in the caller's transaction. Locks follow the settlement order:
// session, settlement, original transaction, then accounts in id order.
func (c *TransactionCorrector) amendSettlementWithin(tx *gorm.DB, transactionID uuid.UUID, in SettlementAmendInput, run amendRun) (*amendOutcome, error) {
	var reference models.Settlement
	if err := tx.Where("transaction_id = ?", transactionID).First(&reference).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, errTransactionNotFound()
		}
		return nil, err
	}
	var session models.Session
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&session, "id = ?", reference.SessionID).Error; err != nil {
		return nil, err
	}
	var settlement models.Settlement
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Preload("Lines", orderChargeLines).First(&settlement, "id = ?", reference.ID).Error; err != nil {
		return nil, err
	}
	var original models.Transaction
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Preload("Entries.Account").First(&original, "id = ?", transactionID).Error; err != nil {
		return nil, err
	}
	reversed, err := isReversed(tx, original.ID)
	if err != nil {
		return nil, err
	}
	if !settlement.IsLive() || reversed {
		return nil, errNotCurrent()
	}
	if err := rejectImportedSettlement(tx, session.ID); err != nil {
		return nil, err
	}
	if session.Status == models.SessionStatusCancelled {
		return nil, ErrNotSettleable("This session was cancelled, so its settlement cannot be amended.")
	}

	seed := settlementSeedInput(&settlement)
	if err := rejectFixedSettlementFields(in, seed); err != nil {
		return nil, err
	}
	filled := keepBandRules(fillSettlementInput(in, seed), seed.PerHour)
	normalized := normalizeSettlementInput(filled)
	if sameJSON(normalized, normalizeSettlementInput(seed)) {
		return nil, errNoChange()
	}

	oldAmounts := map[uuid.UUID]int64{}
	originalMembers := map[uuid.UUID]bool{}
	var oldTotal int64
	users := make([]uuid.UUID, 0, len(settlement.Lines)+len(filled.Lines))
	for _, line := range settlement.Lines {
		oldAmounts[line.UserID] += line.AmountCents
		oldTotal += line.AmountCents
		originalMembers[line.UserID] = true
		users = append(users, line.UserID)
	}
	for _, line := range filled.Lines {
		users = append(users, line.UserID)
	}
	if err := lockAmendAccounts(tx, users); err != nil {
		return nil, err
	}
	before, err := assetsWithin(tx, c.ledger)
	if err != nil {
		return nil, err
	}

	// What the version being replaced took out of the bag.
	var u0 int
	var v0 int64
	for _, entry := range original.Entries {
		if entry.Account != nil && entry.Account.Kind == models.AccountKindShuttleStock {
			v0 -= entry.AmountCents
			if entry.Units != nil {
				u0 -= *entry.Units
			}
		}
	}

	opts := reversalOptions{Description: "Amendment of " + original.Description, Reason: run.reason, MoneyOperationID: run.operationID, Amend: true}
	var replacementStep *int16
	if run.operationID != nil {
		zero, one := int16(0), int16(1)
		opts.OperationStep, replacementStep = &zero, &one
	}
	settlements := c.settlements()
	reversal, err := settlements.reverseSettlementWithin(tx, session.ID, settlement.ID, run.actor.ID, opts)
	if err != nil {
		return nil, err
	}

	// The stock check runs against the bag after the reversal.
	stock, err := c.ledger.StockPosition(tx)
	if err != nil {
		return nil, err
	}
	record, costed, replacement, err := settlements.settleWithin(tx, session, SettleInput{
		PerHour: filled.PerHour, SessionID: session.ID, ActualShuttles: filled.ActualShuttles,
		BaseHours: filled.BaseHours, BaseRateCents: filled.BaseRateCents,
		ExtraHours: filled.ExtraHours, ExtraRateCents: filled.ExtraRateCents,
		ShuttlesPerHour: filled.ShuttlesPerHour, Lines: filled.Lines, SettledBy: run.actor.ID,
	}, settleOptions{
		valuer: amendShuttleValuer(stock, u0, v0), correctsTransactionID: &original.ID, reason: run.reason,
		operationID: run.operationID, step: replacementStep, occurredAt: original.OccurredAt,
		quiet: true, originalMembers: originalMembers,
	})
	if err != nil {
		return nil, err
	}

	newAmounts := map[uuid.UUID]int64{}
	for _, line := range costed.Lines {
		newAmounts[line.UserID] += line.AmountCents
	}
	after, err := assetsWithin(tx, c.ledger)
	if err != nil {
		return nil, err
	}
	changes, err := buildAmendChanges(tx, oldAmounts, newAmounts, nil, nil)
	if err != nil {
		return nil, err
	}
	if err := rejectRemovedMemberChanges(tx, changes); err != nil {
		return nil, err
	}
	preview := AmendPreview{
		Kind: models.TxnSessionSettlement, TransactionID: original.ID, Title: session.Title,
		OldTotalCents: oldTotal, NewTotalCents: costed.Totals.ChargedCents, Changes: changes,
		Assets: AmendAssetChange{Before: before, After: after}, SettlementPreview: costed,
	}
	preview.Fingerprint = amendFingerprint(original.ID, original.Kind, normalized, costed.Fingerprint, &preview)

	if !run.preview {
		data := map[string]string{
			"transaction_id": original.ID.String(), "replacement_transaction_id": replacement.ID.String(),
			"session_id": session.ID.String(), "settlement_id": record.ID.String(),
			"destination_path": "/sessions/" + session.ID.String() + "/settlement?settlement_id=" + record.ID.String(),
		}
		if err := queueAmendedWithin(tx, c.ledger.notifier, session.Title, run.reason, "charge:"+record.ID.String()+":", changes, data); err != nil {
			return nil, err
		}
	}
	return &amendOutcome{preview: preview, replacement: replacement, reversal: reversal}, nil
}
