package services

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/weekday-masters/backend/internal/database"
	"github.com/weekday-masters/backend/internal/models"
	"gorm.io/gorm"
)

// F002 / KAR-12: every write that can take an approved admin away goes through
// one guard, serialized by the admin roster advisory lock.

const f002LastAdminMessage = "only admin"

func f002Admin(t *testing.T, us *UserService, label string) *models.User {
	t.Helper()
	user := invite(t, us, "admin-"+uuid.NewString()+"@example.com", label)
	f002ForceAdmin(t, user.ID)
	return user
}

// f002ForceAdmin puts a fixture straight into the approved-admin state without
// going through the service under test.
func f002ForceAdmin(t *testing.T, ids ...uuid.UUID) {
	t.Helper()
	if err := database.DB.Model(&models.User{}).Where("id IN ?", ids).Updates(map[string]interface{}{
		"role": models.RoleAdmin, "membership_status": models.MembershipApproved,
	}).Error; err != nil {
		t.Fatal(err)
	}
}

func f002Reload(t *testing.T, id uuid.UUID) models.User {
	t.Helper()
	var user models.User
	if err := database.DB.First(&user, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	return user
}

func f002ApprovedAdmins(t *testing.T) int64 {
	t.Helper()
	var count int64
	if err := database.DB.Model(&models.User{}).
		Where("role = ? AND membership_status = ?", models.RoleAdmin, models.MembershipApproved).
		Count(&count).Error; err != nil {
		t.Fatal(err)
	}
	return count
}

func TestFoundationF002RoleRouteRefusesLastAdminDemotion(t *testing.T) {
	requireDB(t)
	us := NewUserService("")
	admin := f002Admin(t, us, "Only Admin")
	// An admin whose membership is not approved cannot open the admin tools, so
	// they do not count as someone who could promote a replacement.
	removedAdmin := newUser(t, "removed-admin")
	if err := database.DB.Model(&models.User{}).Where("id = ?", removedAdmin.ID).Updates(map[string]interface{}{
		"role": models.RoleAdmin, "membership_status": models.MembershipRemoved,
	}).Error; err != nil {
		t.Fatal(err)
	}

	for _, role := range []models.UserRole{models.RolePlayer, models.RolePending} {
		_, err := us.UpdateUserRole(admin.ID, role)
		if err == nil || !strings.Contains(err.Error(), f002LastAdminMessage) {
			t.Fatalf("demoting the only approved admin to %s: err=%v, want last-admin refusal", role, err)
		}
		if got := f002Reload(t, admin.ID); got.Role != models.RoleAdmin || !got.IsApproved() {
			t.Fatalf("after refused demotion role=%s status=%s", got.Role, got.MembershipStatus)
		}
	}

	// Re-stating the current role is not a demotion.
	if _, err := us.UpdateUserRole(admin.ID, models.RoleAdmin); err != nil {
		t.Fatalf("keeping the admin role was refused: %v", err)
	}

	second := f002Admin(t, us, "Second Admin")
	updated, err := us.UpdateUserRole(admin.ID, models.RolePlayer)
	if err != nil {
		t.Fatalf("demotion with another approved admin present: %v", err)
	}
	if updated.Role != models.RolePlayer {
		t.Fatalf("returned role=%s, want player", updated.Role)
	}
	if _, err := us.UpdateUserRole(second.ID, models.RolePlayer); err == nil {
		t.Fatal("the remaining admin was demoted")
	}
}

func TestFoundationF002MemberEditRefusesLastAdminDemotion(t *testing.T) {
	requireDB(t)
	us := NewUserService("")
	admin := f002Admin(t, us, "Only Admin")

	nickname := "Changed"
	_, err := us.UpdateMemberDetails(admin.ID, UpdateMemberInput{Nickname: &nickname, Role: rolePtr(models.RolePlayer)})
	if err == nil || !strings.Contains(err.Error(), f002LastAdminMessage) {
		t.Fatalf("err=%v, want last-admin refusal", err)
	}
	got := f002Reload(t, admin.ID)
	if got.Role != models.RoleAdmin || got.Nickname != "" {
		t.Fatalf("refused edit left role=%s nickname=%q", got.Role, got.Nickname)
	}
}

func TestFoundationF002RemovalRefusesLastAdmin(t *testing.T) {
	requireDB(t)
	us := NewUserService("")
	admin := f002Admin(t, us, "Only Admin")
	actor := invite(t, us, "actor@example.com", "Actor")

	_, err := us.RemoveMember(admin.ID, actor.ID)
	if err == nil || !strings.Contains(err.Error(), f002LastAdminMessage) {
		t.Fatalf("err=%v, want last-admin refusal", err)
	}
	if got := f002Reload(t, admin.ID); got.Role != models.RoleAdmin || !got.IsApproved() {
		t.Fatalf("refused removal left role=%s status=%s", got.Role, got.MembershipStatus)
	}
}

func TestFoundationF002BothRoutesRefusePromotingUnapprovedMember(t *testing.T) {
	requireDB(t)
	us := NewUserService("")
	f002Admin(t, us, "Admin")

	for _, status := range []models.MembershipStatus{models.MembershipPending, models.MembershipRejected, models.MembershipRemoved} {
		member := newUser(t, "unapproved")
		if err := database.DB.Model(&models.User{}).Where("id = ?", member.ID).Updates(map[string]interface{}{
			"role": models.RolePending, "membership_status": status,
		}).Error; err != nil {
			t.Fatal(err)
		}
		const want = "only an approved member can be made an admin"
		if _, err := us.UpdateUserRole(member.ID, models.RoleAdmin); err == nil || err.Error() != want {
			t.Errorf("%s via role route: err=%v", status, err)
		}
		if _, err := us.UpdateMemberDetails(member.ID, UpdateMemberInput{Role: rolePtr(models.RoleAdmin)}); err == nil || err.Error() != want {
			t.Errorf("%s via member edit: err=%v", status, err)
		}
		if got := f002Reload(t, member.ID); got.Role != models.RolePending || got.MembershipStatus != status {
			t.Errorf("%s member became role=%s status=%s", status, got.Role, got.MembershipStatus)
		}
	}
}

func TestFoundationF002RoleRouteReportsUnknownMember(t *testing.T) {
	requireDB(t)
	if _, err := NewUserService("").UpdateUserRole(uuid.New(), models.RolePlayer); !errors.Is(err, ErrMemberNotFound) {
		t.Fatalf("err=%v, want ErrMemberNotFound", err)
	}
}

// The role route used to read the whole row and Save it back. A nickname saved
// between that read and that write was silently reverted.
func TestFoundationF002RoleChangeKeepsConcurrentNickname(t *testing.T) {
	requireDB(t)
	us := NewUserService("")
	f002Admin(t, us, "Admin")
	member := invite(t, us, "nick@example.com", "Nick Name")

	// A second writer changes the nickname and holds its row lock open.
	gate := database.DB.Begin()
	if gate.Error != nil {
		t.Fatal(gate.Error)
	}
	defer gate.Rollback()
	var pid int
	if err := gate.Raw("SELECT pg_backend_pid()").Scan(&pid).Error; err != nil {
		t.Fatal(err)
	}
	if err := gate.Model(&models.User{}).Where("id = ?", member.ID).Update("nickname", "Nicky").Error; err != nil {
		t.Fatal(err)
	}

	done := make(chan foundationProfileResult, 1)
	finished := foundationTrackWriter(t, func() { gate.Rollback() })
	go func() {
		defer finished()
		u, err := us.UpdateUserRole(member.ID, models.RoleAdmin)
		done <- foundationProfileResult{u, err}
	}()
	foundationWaitForBlocker(t, pid)
	if err := gate.Commit().Error; err != nil {
		t.Fatal(err)
	}
	result := foundationProfileDone(t, done)
	if result.err != nil {
		t.Fatal(result.err)
	}
	got := f002Reload(t, member.ID)
	if got.Nickname != "Nicky" || got.Role != models.RoleAdmin {
		t.Fatalf("nickname=%q role=%s, want Nicky/admin", got.Nickname, got.Role)
	}
	if result.user.Nickname != "Nicky" {
		t.Errorf("returned nickname=%q, want Nicky", result.user.Nickname)
	}
}

// f002Mutation is one way to take an approved admin away.
type f002Mutation struct {
	name string
	run  func(us *UserService, target, other uuid.UUID) error
}

var (
	f002RoleRoute = f002Mutation{"role_route", func(us *UserService, target, _ uuid.UUID) error {
		_, err := us.UpdateUserRole(target, models.RolePlayer)
		return err
	}}
	f002MemberEdit = f002Mutation{"member_edit", func(us *UserService, target, _ uuid.UUID) error {
		_, err := us.UpdateMemberDetails(target, UpdateMemberInput{Role: rolePtr(models.RolePlayer)})
		return err
	}}
	f002Removal = f002Mutation{"removal", func(us *UserService, target, other uuid.UUID) error {
		_, err := us.RemoveMember(target, other)
		return err
	}}
)

// Exactly two approved admins; two writers each take one away at the same time.
// Whatever the interleaving, one writer must be refused and one admin must stay.
func TestFoundationF002ConcurrentAdminLossKeepsOneAdmin(t *testing.T) {
	pairs := [][2]f002Mutation{
		{f002RoleRoute, f002RoleRoute},
		{f002RoleRoute, f002MemberEdit},
		{f002MemberEdit, f002MemberEdit},
		{f002RoleRoute, f002Removal},
		{f002MemberEdit, f002Removal},
		{f002Removal, f002Removal},
	}
	const iterations = 15

	for _, pair := range pairs {
		for _, mode := range []string{"queued_on_guard", "free_running"} {
			t.Run(pair[0].name+"_vs_"+pair[1].name+"/"+mode, func(t *testing.T) {
				requireDB(t)
				us := NewUserService("")
				a := f002Admin(t, us, "Admin A")
				b := f002Admin(t, us, "Admin B")

				for i := 0; i < iterations; i++ {
					f002ForceAdmin(t, a.ID, b.ID)
					refused := f002Race(t, mode == "queued_on_guard",
						func() error { return pair[0].run(us, a.ID, b.ID) },
						func() error { return pair[1].run(us, b.ID, a.ID) })
					if admins := f002ApprovedAdmins(t); admins != 1 {
						t.Fatalf("iteration %d: %d approved admins remain, want exactly 1", i, admins)
					}
					if refused != 1 {
						t.Fatalf("iteration %d: %d writers refused, want exactly 1", i, refused)
					}
				}
			})
		}
	}
}

// f002Race starts both writers together and returns how many were refused by
// the last-admin guard. With queued, both are first parked on the roster guard,
// so neither has counted admins when the other begins: the losing interleaving
// for an unserialized count.
//
// Every exit path opens the gate and joins the writers, so a failed iteration
// cannot leave a writer running into the next test's truncate.
func f002Race(t *testing.T, queued bool, writers ...func() error) int {
	t.Helper()
	errs := make(chan error, len(writers))
	finished := make(chan struct{})
	start := make(chan struct{})
	var running sync.WaitGroup
	for _, writer := range writers {
		running.Add(1)
		go func() {
			defer running.Done()
			<-start
			errs <- writer()
		}()
	}
	go func() { running.Wait(); close(finished) }()

	release := func() {}
	defer func() {
		release()
		select {
		case <-finished:
		case <-time.After(20 * time.Second):
			t.Error("writers did not finish (deadlock?)")
		}
	}()

	if queued {
		gate := database.DB.Begin()
		if gate.Error != nil {
			close(start)
			t.Fatal(gate.Error)
		}
		release = func() { gate.Rollback() }
		var pid int
		err := gate.Exec("SELECT pg_advisory_xact_lock(?)", adminRosterLockKey).Error
		if err == nil {
			err = gate.Raw("SELECT pg_backend_pid()").Scan(&pid).Error
		}
		close(start)
		if err != nil {
			t.Fatal(err)
		}
		f002WaitForBlocked(t, pid, len(writers), errs)
		release()
	} else {
		close(start)
	}

	refused := 0
	for range writers {
		select {
		case err := <-errs:
			if err != nil {
				if !errors.Is(err, ErrLastAdmin) {
					t.Fatalf("unexpected error: %v", err)
				}
				refused++
			}
		case <-time.After(20 * time.Second):
			t.Fatal("writers did not finish (deadlock?)")
		}
	}
	return refused
}

// Role and removal writes must wait for a running import at the transactions
// table intent, before they hold the roster guard or any row an import needs.
func TestFoundationF002AdminLossWaitsForImportBeforeGuardAndRows(t *testing.T) {
	for _, mutation := range []f002Mutation{f002RoleRoute, f002MemberEdit, f002Removal} {
		t.Run(mutation.name, func(t *testing.T) {
			requireDB(t)
			us := NewUserService("")
			a := f002Admin(t, us, "Admin A")
			b := f002Admin(t, us, "Admin B")

			gate := database.DB.Begin()
			if gate.Error != nil {
				t.Fatal(gate.Error)
			}
			defer gate.Rollback()
			if err := gate.Exec("LOCK TABLE transactions IN SHARE ROW EXCLUSIVE MODE").Error; err != nil {
				t.Fatal(err)
			}
			var pid int
			if err := gate.Raw("SELECT pg_backend_pid()").Scan(&pid).Error; err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			finished := foundationTrackWriter(t, func() { gate.Rollback() })
			go func() {
				defer finished()
				done <- mutation.run(us, a.ID, b.ID)
			}()
			foundationWaitForBlocker(t, pid)
			probe := database.DB.Transaction(func(tx *gorm.DB) error {
				var free bool
				if err := tx.Raw("SELECT pg_try_advisory_xact_lock(?)", adminRosterLockKey).Scan(&free).Error; err != nil {
					return err
				}
				if !free {
					return errors.New("roster guard already held")
				}
				if err := tx.Exec("SELECT id FROM users WHERE id = ? FOR UPDATE NOWAIT", a.ID).Error; err != nil {
					return err
				}
				return tx.Exec("SELECT id FROM accounts WHERE user_id = ? FOR UPDATE NOWAIT", a.ID).Error
			})
			if err := gate.Rollback().Error; err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("writer did not finish after the import gate opened")
			}
			if probe != nil {
				t.Fatalf("writer held a lock before the import gate: %v", probe)
			}
		})
	}
}

// A money operation locks its members FOR SHARE and then their accounts. A role
// change that queues behind it must simply wait, and both must finish.
func TestFoundationF002RoleChangeWaitsBehindMoneyUserLock(t *testing.T) {
	for _, mutation := range []f002Mutation{f002RoleRoute, f002MemberEdit} {
		t.Run(mutation.name, func(t *testing.T) {
			requireDB(t)
			us := NewUserService("")
			a := f002Admin(t, us, "Admin A")
			b := f002Admin(t, us, "Admin B")

			money := database.DB.Begin()
			if money.Error != nil {
				t.Fatal(money.Error)
			}
			defer money.Rollback()
			var pid int
			if err := money.Raw("SELECT pg_backend_pid()").Scan(&pid).Error; err != nil {
				t.Fatal(err)
			}
			if err := lockFinancialTransactions(money); err != nil {
				t.Fatal(err)
			}
			if err := money.Exec("SELECT id FROM users WHERE id = ? FOR SHARE", a.ID).Error; err != nil {
				t.Fatal(err)
			}

			done := make(chan error, 1)
			finished := foundationTrackWriter(t, func() { money.Rollback() })
			go func() {
				defer finished()
				done <- mutation.run(us, a.ID, b.ID)
			}()
			foundationWaitForBlocker(t, pid)
			// The waiting role change must not hold the account the money path
			// takes next.
			if err := money.Exec("SELECT id FROM accounts WHERE user_id = ? FOR UPDATE NOWAIT", a.ID).Error; err != nil {
				t.Fatalf("money path could not lock the account: %v", err)
			}
			if err := money.Commit().Error; err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("role change did not finish after the money operation committed")
			}
			if got := f002Reload(t, a.ID); got.Role != models.RolePlayer {
				t.Fatalf("role=%s, want player", got.Role)
			}
		})
	}
}

// f002WaitForBlocked waits until `want` backends are blocked behind pid. A
// writer that finishes without queueing means it never took the guard.
func f002WaitForBlocked(t *testing.T, pid, want int, errs <-chan error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		var waiting int
		err := database.DB.WithContext(ctx).Raw(`SELECT count(*) FROM pg_stat_activity WHERE ? = ANY(pg_blocking_pids(pid))`, pid).Scan(&waiting).Error
		if err != nil {
			t.Fatalf("observe guard waiters: %v", err)
		}
		if waiting >= want {
			return
		}
		select {
		case err := <-errs:
			t.Fatalf("a writer finished without waiting for the admin roster guard (err=%v)", err)
		case <-ctx.Done():
			t.Fatalf("only %d of %d writers queued on the admin roster guard", waiting, want)
		case <-ticker.C:
		}
	}
}

// f002Gate opens a transaction and reports its backend PID. The caller holds
// locks in it to park a writer between its read and its write.
func f002Gate(t *testing.T) (*gorm.DB, int) {
	t.Helper()
	gate := database.DB.Begin()
	if gate.Error != nil {
		t.Fatal(gate.Error)
	}
	var pid int
	if err := gate.Raw("SELECT pg_backend_pid()").Scan(&pid).Error; err != nil {
		gate.Rollback()
		t.Fatal(err)
	}
	return gate, pid
}

// The review interleaving: an invited player signs in for the first time and
// the claim reads role=player. Before the claim writes, an admin promotes that
// player and then steps down. A claim that saves the whole row writes
// role=player back and the club has no approved admin.
func TestFoundationF002StaleInviteClaimCannotDemoteNewAdmin(t *testing.T) {
	requireDB(t)
	us := NewUserService("")
	a := f002Admin(t, us, "Admin A")
	b := invite(t, us, "invited-b@example.com", "Invited B")

	// FOR KEY SHARE lets role and nickname writes through but stops the claim's
	// auth0_id write, so the claim parks after its read.
	gate, pid := f002Gate(t)
	defer gate.Rollback()
	if err := gate.Exec("SELECT id FROM users WHERE id = ? FOR KEY SHARE", b.ID).Error; err != nil {
		t.Fatal(err)
	}
	done := make(chan foundationProfileResult, 1)
	finished := foundationTrackWriter(t, func() { gate.Rollback() })
	go func() {
		defer finished()
		u, _, err := us.RegisterUser(&Auth0Profile{
			Sub: "auth0|claimed-b", Email: b.Email, EmailVerified: true, Name: "Google B", Picture: "https://example.com/b.png",
		})
		done <- foundationProfileResult{u, err}
	}()
	foundationWaitForBlocker(t, pid)

	nickname := "Bee"
	if _, err := us.UpdateMemberDetails(b.ID, UpdateMemberInput{Nickname: &nickname, Role: rolePtr(models.RoleAdmin)}); err != nil {
		t.Fatalf("promote B while the claim waits: %v", err)
	}
	if _, err := us.UpdateUserRole(a.ID, models.RolePlayer); err != nil {
		t.Fatalf("demote A after B became admin: %v", err)
	}
	if err := gate.Rollback().Error; err != nil {
		t.Fatal(err)
	}
	result := foundationProfileDone(t, done)
	if result.err != nil {
		t.Fatal(result.err)
	}

	got := f002Reload(t, b.ID)
	if got.Role != models.RoleAdmin || !got.IsApproved() || got.Nickname != "Bee" {
		t.Errorf("after claim role=%s status=%s nickname=%q, want admin/approved/Bee", got.Role, got.MembershipStatus, got.Nickname)
	}
	if got.Auth0ID != "auth0|claimed-b" || got.Name != "Invited B" || got.ProfilePicture != "https://example.com/b.png" {
		t.Errorf("claim wrote auth0_id=%q name=%q picture=%q", got.Auth0ID, got.Name, got.ProfilePicture)
	}
	if result.user.Role != models.RoleAdmin || result.user.Nickname != "Bee" {
		t.Errorf("claim returned role=%s nickname=%q, want the current row", result.user.Role, result.user.Nickname)
	}
	if admins := f002ApprovedAdmins(t); admins != 1 {
		t.Fatalf("%d approved admins remain, want 1", admins)
	}
}

// A join decision or reinstatement made from a stale read must not replace a
// newer state. Here the newer state is "approved admin, and the old admin has
// stepped down", so a stale whole-row write would leave no approved admin.
func TestFoundationF002StaleStatusDecisionCannotReplaceNewerState(t *testing.T) {
	cases := []struct {
		name   string
		status models.MembershipStatus
		run    func(us *UserService, id uuid.UUID) (*models.User, error)
	}{
		{"approve", models.MembershipPending, func(us *UserService, id uuid.UUID) (*models.User, error) { return us.ApproveJoinRequest(id) }},
		{"reject", models.MembershipPending, func(us *UserService, id uuid.UUID) (*models.User, error) { return us.RejectJoinRequest(id) }},
		{"reinstate", models.MembershipRemoved, func(us *UserService, id uuid.UUID) (*models.User, error) { return us.ReinstateMember(id) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			requireDB(t)
			us := NewUserService("")
			a := f002Admin(t, us, "Admin A")
			member := invite(t, us, "member@example.com", "Member")
			if err := database.DB.Model(&models.User{}).Where("id = ?", member.ID).Updates(map[string]interface{}{
				"role": models.RolePending, "membership_status": tc.status,
			}).Error; err != nil {
				t.Fatal(err)
			}

			// The newer state is written but not yet committed, so the decision
			// reads the old row and then waits behind this row lock.
			gate, pid := f002Gate(t)
			defer gate.Rollback()
			if err := gate.Model(&models.User{}).Where("id = ?", member.ID).Updates(map[string]interface{}{
				"role": models.RoleAdmin, "membership_status": models.MembershipApproved, "nickname": "Newer",
			}).Error; err != nil {
				t.Fatal(err)
			}
			if err := gate.Model(&models.User{}).Where("id = ?", a.ID).Update("role", models.RolePlayer).Error; err != nil {
				t.Fatal(err)
			}
			done := make(chan foundationProfileResult, 1)
			finished := foundationTrackWriter(t, func() { gate.Rollback() })
			go func() {
				defer finished()
				u, err := tc.run(us, member.ID)
				done <- foundationProfileResult{u, err}
			}()
			foundationWaitForBlocker(t, pid)
			if err := gate.Commit().Error; err != nil {
				t.Fatal(err)
			}
			if result := foundationProfileDone(t, done); result.err == nil {
				t.Error("stale decision was accepted")
			}
			got := f002Reload(t, member.ID)
			if got.Role != models.RoleAdmin || !got.IsApproved() || got.Nickname != "Newer" {
				t.Errorf("row is role=%s status=%s nickname=%q, want admin/approved/Newer", got.Role, got.MembershipStatus, got.Nickname)
			}
			if admins := f002ApprovedAdmins(t); admins != 1 {
				t.Fatalf("%d approved admins remain, want 1", admins)
			}
		})
	}
}

// A decision that is still valid writes only its own columns: a nickname saved
// between its read and its write is kept.
func TestFoundationF002StatusDecisionKeepsConcurrentNickname(t *testing.T) {
	cases := []struct {
		name       string
		from, want models.MembershipStatus
		wantRole   models.UserRole
		run        func(us *UserService, id uuid.UUID) (*models.User, error)
	}{
		{"approve", models.MembershipPending, models.MembershipApproved, models.RolePlayer,
			func(us *UserService, id uuid.UUID) (*models.User, error) { return us.ApproveJoinRequest(id) }},
		{"reject", models.MembershipPending, models.MembershipRejected, models.RolePending,
			func(us *UserService, id uuid.UUID) (*models.User, error) { return us.RejectJoinRequest(id) }},
		{"reinstate", models.MembershipRemoved, models.MembershipApproved, models.RolePlayer,
			func(us *UserService, id uuid.UUID) (*models.User, error) { return us.ReinstateMember(id) }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			requireDB(t)
			us := NewUserService("")
			member := newUser(t, "joiner")
			if err := database.DB.Model(&models.User{}).Where("id = ?", member.ID).Updates(map[string]interface{}{
				"role": models.RolePending, "membership_status": tc.from,
			}).Error; err != nil {
				t.Fatal(err)
			}

			gate, pid := f002Gate(t)
			defer gate.Rollback()
			if err := gate.Model(&models.User{}).Where("id = ?", member.ID).Update("nickname", "Nicky").Error; err != nil {
				t.Fatal(err)
			}
			done := make(chan foundationProfileResult, 1)
			finished := foundationTrackWriter(t, func() { gate.Rollback() })
			go func() {
				defer finished()
				u, err := tc.run(us, member.ID)
				done <- foundationProfileResult{u, err}
			}()
			foundationWaitForBlocker(t, pid)
			if err := gate.Commit().Error; err != nil {
				t.Fatal(err)
			}
			result := foundationProfileDone(t, done)
			if result.err != nil {
				t.Fatal(result.err)
			}
			got := f002Reload(t, member.ID)
			if got.Nickname != "Nicky" || got.MembershipStatus != tc.want || got.Role != tc.wantRole {
				t.Errorf("row is nickname=%q status=%s role=%s, want Nicky/%s/%s", got.Nickname, got.MembershipStatus, got.Role, tc.want, tc.wantRole)
			}
			if result.user.Nickname != "Nicky" || result.user.MembershipStatus != tc.want {
				t.Errorf("returned nickname=%q status=%s", result.user.Nickname, result.user.MembershipStatus)
			}
			if tc.want == models.MembershipApproved {
				foundationAccountName(t, member.ID, "Nicky")
			}
		})
	}
}

// Two sign-ins claiming one invite: the second must not take over the row.
func TestFoundationF002SecondInviteClaimIsRefused(t *testing.T) {
	requireDB(t)
	us := NewUserService("")
	member := invite(t, us, "twice@example.com", "Twice")
	stale := *member

	if _, _, err := us.RegisterUser(&Auth0Profile{Sub: "auth0|first", Email: member.Email, EmailVerified: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := us.adoptInvite(&stale, &Auth0Profile{Sub: "auth0|second", Email: member.Email, EmailVerified: true}); !errors.Is(err, ErrEmailAlreadyLinked) {
		t.Fatalf("err=%v, want ErrEmailAlreadyLinked", err)
	}
	if got := f002Reload(t, member.ID); got.Auth0ID != "auth0|first" {
		t.Fatalf("auth0_id=%q, want the first claim", got.Auth0ID)
	}
}

// The same person signing in twice at once (two tabs, or a repeated callback)
// is not a second claim: the request that loses the race finds its own subject
// on the row and gets the member back, as it did before the claim was atomic.
func TestFoundationF002RepeatedInviteClaimBySameSubjectSucceeds(t *testing.T) {
	requireDB(t)
	us := NewUserService("")
	member := invite(t, us, "sametwice@example.com", "Same Twice")
	stale := *member
	profile := &Auth0Profile{Sub: "auth0|same", Email: member.Email, EmailVerified: true}

	if _, _, err := us.RegisterUser(profile); err != nil {
		t.Fatal(err)
	}
	got, err := us.adoptInvite(&stale, profile)
	if err != nil {
		t.Fatalf("repeated claim by the same subject: %v", err)
	}
	if got.ID != member.ID || got.Auth0ID != "auth0|same" {
		t.Fatalf("got id=%s auth0_id=%q, want the claimed member", got.ID, got.Auth0ID)
	}
}
