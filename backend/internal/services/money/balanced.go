package money

import (
	"errors"
	"sort"

	"github.com/google/uuid"
)

// ErrRunningMismatch is returned when the running totals do not line up with
// the participants.
var ErrRunningMismatch = errors.New("money: running totals must match participants")

// SplitBalanced divides total across participants like SplitLargestRemainder,
// but hands the leftover cents to whoever has the lowest running total.
//
// A night costed hour by hour splits each hour separately. With a fresh seed
// per hour, the extra cent lands on different people each hour and can stack:
// seven players over two $30 hours ended 2 cents apart. Giving the leftover to
// the lowest running total keeps everyone who played the same hours within one
// cent, while each hour still sums exactly. Ties fall back to the seeded order,
// so who pays the odd cent still varies from session to session.
//
// running[i] is what participants[i] owes so far. Shares come back in the order
// of participants.
func SplitBalanced(total int64, participants []uuid.UUID, running []int64, seed uuid.UUID) ([]Share, error) {
	n := int64(len(participants))
	if n == 0 {
		return nil, ErrNoParticipants
	}
	if total < 0 {
		return nil, ErrNegativeTotal
	}
	if len(running) != len(participants) {
		return nil, ErrRunningMismatch
	}

	rank := make(map[uuid.UUID]int, len(participants))
	for i, id := range allocationOrder(participants, seed) {
		rank[id] = i
	}
	order := make([]int, len(participants))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool {
		ia, ib := order[a], order[b]
		if running[ia] != running[ib] {
			return running[ia] < running[ib]
		}
		return rank[participants[ia]] < rank[participants[ib]]
	})

	base := total / n
	remainder := total - base*n
	shares := make([]Share, len(participants))
	for i, id := range participants {
		shares[i] = Share{ParticipantID: id, AmountCents: base}
	}
	for _, i := range order[:remainder] {
		shares[i].AmountCents++
	}
	return shares, nil
}
