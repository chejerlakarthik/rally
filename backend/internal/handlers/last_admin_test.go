package handlers

import (
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/weekday-masters/backend/internal/database"
	"github.com/weekday-masters/backend/internal/models"
)

// KAR-12: a club must not be able to take its own last approved admin away,
// whichever route the request arrives on.

func reloadUser(t *testing.T, id uuid.UUID) models.User {
	t.Helper()
	var user models.User
	if err := database.DB.First(&user, "id = ?", id).Error; err != nil {
		t.Fatal(err)
	}
	return user
}

func TestRoleRoute_RefusesDemotingTheOnlyApprovedAdmin(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	// An admin role on a membership that is not approved opens no admin tools,
	// so it must not count as a second admin.
	makeUser(t, models.RoleAdmin, models.MembershipRemoved)

	for _, role := range []string{"player", "pending"} {
		res := h.as(admin).put("/api/admin/users/"+admin.ID.String()+"/role",
			map[string]string{"role": role}).expect(http.StatusBadRequest)
		if msg := res.errorMessage(); !strings.Contains(msg, "only admin") {
			t.Fatalf("role=%s: error %q does not explain the last-admin rule", role, msg)
		}
		if got := reloadUser(t, admin.ID); got.Role != models.RoleAdmin || !got.IsApproved() {
			t.Fatalf("role=%s: refused request left role=%s status=%s", role, got.Role, got.MembershipStatus)
		}
	}

	// The admin tools still open afterwards.
	h.as(admin).get("/api/admin/users").expect(http.StatusOK)
}

func TestRoleRoute_AllowsDemotionWhileAnotherApprovedAdminRemains(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	second := makeAdmin(t)

	// The role is on the admin detail shape only; models.User does not decode it.
	var demoted struct {
		Role models.UserRole `json:"role"`
	}
	h.as(admin).put("/api/admin/users/"+second.ID.String()+"/role",
		map[string]string{"role": "player"}).expect(http.StatusOK).decode(&demoted)
	if demoted.Role != models.RolePlayer {
		t.Fatalf("expected the player role, got %s", demoted.Role)
	}

	// Now the caller is the last one and cannot step down.
	h.as(admin).put("/api/admin/users/"+admin.ID.String()+"/role",
		map[string]string{"role": "player"}).expect(http.StatusBadRequest)
}

func TestMemberEditRoute_RefusesDemotingTheOnlyApprovedAdmin(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)

	res := h.as(admin).put("/api/admin/users/"+admin.ID.String(),
		map[string]any{"role": "player", "nickname": "Changed"}).expect(http.StatusBadRequest)
	if msg := res.errorMessage(); !strings.Contains(msg, "only admin") {
		t.Fatalf("error %q does not explain the last-admin rule", msg)
	}
	if got := reloadUser(t, admin.ID); got.Role != models.RoleAdmin || got.Nickname != "" {
		t.Fatalf("refused edit left role=%s nickname=%q", got.Role, got.Nickname)
	}
}

func TestRemoveRoute_RefusesRemovingTheOnlyApprovedAdmin(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)
	// The caller must be an approved admin to reach the route, so the only way
	// to aim at the last admin is at yourself. Both refusals keep the admin.
	h.as(admin).del("/api/admin/users/" + admin.ID.String()).expect(http.StatusBadRequest)
	if got := reloadUser(t, admin.ID); got.Role != models.RoleAdmin || !got.IsApproved() {
		t.Fatalf("refused removal left role=%s status=%s", got.Role, got.MembershipStatus)
	}
}

func TestBothRoleRoutes_RefusePromotingAnUnapprovedMember(t *testing.T) {
	h := newHarness(t)
	admin := makeAdmin(t)

	for _, status := range []models.MembershipStatus{
		models.MembershipPending, models.MembershipRejected, models.MembershipRemoved,
	} {
		member := makeUser(t, models.RolePending, status)
		path := "/api/admin/users/" + member.ID.String()

		for name, res := range map[string]*response{
			"role route":  h.as(admin).put(path+"/role", map[string]string{"role": "admin"}),
			"member edit": h.as(admin).put(path, map[string]any{"role": "admin"}),
		} {
			res.expect(http.StatusBadRequest)
			if msg := res.errorMessage(); !strings.Contains(msg, "approved member") {
				t.Errorf("%s, %s: error %q does not explain the approval rule", status, name, msg)
			}
		}
		if got := reloadUser(t, member.ID); got.Role != models.RolePending || got.MembershipStatus != status {
			t.Errorf("%s member became role=%s status=%s", status, got.Role, got.MembershipStatus)
		}
	}
}
