package services

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/weekday-masters/backend/internal/utils"
)

func sydneyDay(t *testing.T, date string) *time.Time {
	t.Helper()
	day, err := utils.ParseDateInSydney(date)
	if err != nil {
		t.Fatal(err)
	}
	return &day
}

// Sessions that end at the same instant have no natural order. Paging must
// still return each one exactly once, so the order needs a unique tie-breaker.
func TestPastSessionPagesNeitherRepeatNorSkipRowsThatEndTogether(t *testing.T) {
	requireDB(t)
	admin := newUser(t, "history-paging-admin")
	want := map[uuid.UUID]bool{}
	for i := 0; i < 7; i++ {
		want[historicalSchedule(t, admin.ID, "2024-11-12", "20:00").ID] = true
	}
	want[historicalSchedule(t, admin.ID, "2024-11-14", "20:00").ID] = true
	service := NewSettlementService(NewLedgerService())

	for round := 0; round < 3; round++ {
		seen := map[uuid.UUID]bool{}
		var order []uuid.UUID
		for offset := 0; offset < len(want); offset += 3 {
			page, total, err := service.ListPastSessions(3, offset, PlayDateRange{})
			if err != nil || total != int64(len(want)) {
				t.Fatalf("offset %d: total %d, error %v", offset, total, err)
			}
			for _, row := range page {
				if seen[row.SessionID] {
					t.Fatalf("session %s is on two pages", row.SessionID)
				}
				seen[row.SessionID] = true
				order = append(order, row.SessionID)
			}
		}
		if len(seen) != len(want) {
			t.Fatalf("pages returned %d sessions, want %d", len(seen), len(want))
		}
		// Rows that end together are ordered by id, newest play date first.
		for i := 2; i < len(order); i++ {
			if order[i-1].String() < order[i].String() {
				t.Fatalf("round %d: tied rows are not in descending id order: %v", round, order)
			}
		}
	}
}

func TestPastSessionsFilterByInclusiveSydneyPlayDates(t *testing.T) {
	requireDB(t)
	admin := newUser(t, "history-filter-admin")
	before := historicalSchedule(t, admin.ID, "2024-11-10", "20:00")
	// 00:30 in Sydney is still 11 November in UTC. The Sydney day must win.
	early := historicalSchedule(t, admin.ID, "2024-11-12", "00:30")
	evening := historicalSchedule(t, admin.ID, "2024-11-12", "20:00")
	after := historicalSchedule(t, admin.ID, "2024-11-14", "20:00")
	service := NewSettlementService(NewLedgerService())

	cases := []struct {
		name     string
		between  PlayDateRange
		expected []uuid.UUID
	}{
		{"no filter", PlayDateRange{}, []uuid.UUID{after.ID, evening.ID, early.ID, before.ID}},
		{"one day", PlayDateRange{From: sydneyDay(t, "2024-11-12"), To: sydneyDay(t, "2024-11-12")}, []uuid.UUID{evening.ID, early.ID}},
		{"day before has neither", PlayDateRange{From: sydneyDay(t, "2024-11-11"), To: sydneyDay(t, "2024-11-11")}, nil},
		{"from only", PlayDateRange{From: sydneyDay(t, "2024-11-12")}, []uuid.UUID{after.ID, evening.ID, early.ID}},
		{"to only", PlayDateRange{To: sydneyDay(t, "2024-11-12")}, []uuid.UUID{evening.ID, early.ID, before.ID}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			page, total, err := service.ListPastSessions(50, 0, tc.between)
			if err != nil {
				t.Fatal(err)
			}
			// The two games on 12 November end together, so compare without order.
			got := map[uuid.UUID]bool{}
			for _, row := range page {
				got[row.SessionID] = true
			}
			if total != int64(len(tc.expected)) || len(page) != len(tc.expected) || len(got) != len(tc.expected) {
				t.Fatalf("total %d, got %v, want %v", total, got, tc.expected)
			}
			for _, id := range tc.expected {
				if !got[id] {
					t.Fatalf("session %s is missing from %v", id, got)
				}
			}
		})
	}

	// The total follows the filter, so paging inside a filter ends correctly.
	oneDay := PlayDateRange{From: sydneyDay(t, "2024-11-12"), To: sydneyDay(t, "2024-11-12")}
	seen := map[uuid.UUID]bool{}
	for offset := 0; offset < 2; offset++ {
		page, total, err := service.ListPastSessions(1, offset, oneDay)
		if err != nil || total != 2 || len(page) != 1 {
			t.Fatalf("page %d of a filter: %+v, total %d, error %v", offset, page, total, err)
		}
		seen[page[0].SessionID] = true
	}
	if !seen[early.ID] || !seen[evening.ID] {
		t.Fatalf("filtered pages returned %v", seen)
	}
	if page, _, err := service.ListPastSessions(1, 2, oneDay); err != nil || len(page) != 0 {
		t.Fatalf("page past the end of a filter: %+v, error %v", page, err)
	}
}

func TestImportedPastSessionsFilterByPlayDate(t *testing.T) {
	service, _ := importedHistoryFixture(t)
	all, total, err := service.ListPastSessions(50, 0, PlayDateRange{})
	if err != nil || total == 0 {
		t.Fatalf("fixture has no imported history: total %d, error %v", total, err)
	}
	page, total, err := service.ListPastSessions(50, 0, PlayDateRange{From: sydneyDay(t, "2024-04-02"), To: sydneyDay(t, "2024-04-02")})
	if err != nil || total != 1 || len(page) != 1 || page[0].ImportedDate != "2024-04-02" {
		t.Fatalf("imported play date filter: %+v, total %d of %d, error %v", page, total, len(all), err)
	}
}
