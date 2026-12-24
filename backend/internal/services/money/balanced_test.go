package money

import (
	"fmt"
	"testing"

	"github.com/google/uuid"
)

// Splitting a night hour by hour must not let the extra cents pile up on the
// same people: players who played the same hours end within one cent.
func TestSplitBalancedKeepsEqualAttendanceWithinOneCent(t *testing.T) {
	for heads := 1; heads <= 12; heads++ {
		for hours := 1; hours <= 4; hours++ {
			ids := make([]uuid.UUID, heads)
			for i := range ids {
				ids[i] = uuid.NewSHA1(uuid.Nil, []byte(fmt.Sprint(heads, hours, i)))
			}
			running := make([]int64, heads)
			for h := 0; h < hours; h++ {
				total := int64(3000 + 7*h)
				shares, err := SplitBalanced(total, ids, running, uuid.NewSHA1(uuid.Nil, []byte(fmt.Sprint("hour", h))))
				if err != nil {
					t.Fatal(err)
				}
				if SumShares(shares) != total {
					t.Fatalf("hour %d: shares sum to %d, want %d", h, SumShares(shares), total)
				}
				byID := map[uuid.UUID]int64{}
				for _, s := range shares {
					byID[s.ParticipantID] = s.AmountCents
				}
				for i, id := range ids {
					running[i] += byID[id]
				}
			}
			lo, hi := running[0], running[0]
			for _, r := range running {
				lo, hi = min(lo, r), max(hi, r)
			}
			if hi-lo > 1 {
				t.Fatalf("%d heads over %d hours: spread %d cents %v", heads, hours, hi-lo, running)
			}
		}
	}
}

// The leftover cents go to whoever has paid least so far.
func TestSplitBalancedFavoursTheLowestRunningTotal(t *testing.T) {
	a, b, c := uuid.New(), uuid.New(), uuid.New()
	shares, err := SplitBalanced(301, []uuid.UUID{a, b, c}, []int64{50, 10, 50}, uuid.New())
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range shares {
		want := int64(100)
		if s.ParticipantID == b {
			want = 101
		}
		if s.AmountCents != want {
			t.Fatalf("%v got %d, want %d", s.ParticipantID, s.AmountCents, want)
		}
	}
}

func TestSplitBalancedRejectsBadInput(t *testing.T) {
	if _, err := SplitBalanced(10, nil, nil, uuid.New()); err != ErrNoParticipants {
		t.Fatal(err)
	}
	if _, err := SplitBalanced(-1, []uuid.UUID{uuid.New()}, []int64{0}, uuid.New()); err != ErrNegativeTotal {
		t.Fatal(err)
	}
	if _, err := SplitBalanced(10, []uuid.UUID{uuid.New()}, nil, uuid.New()); err == nil {
		t.Fatal("expected a length mismatch to be refused")
	}
}
