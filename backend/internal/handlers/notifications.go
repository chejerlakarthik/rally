package handlers

import (
	"errors"
	"gorm.io/gorm"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/weekday-masters/backend/internal/middleware"
	"github.com/weekday-masters/backend/internal/services"
)

type NotificationHandler struct {
	notificationService *services.NotificationService
}

func NewNotificationHandler(notificationService *services.NotificationService) *NotificationHandler {
	return &NotificationHandler{notificationService: notificationService}
}

// RegisterAdminRoutes binds both membership and role checks before the route is
// registered. Gin captures middleware at registration time, so this helper is
// also used by the handler test harness.
func (h *NotificationHandler) RegisterAdminRoutes(protected *gin.RouterGroup) {
	admin := protected.Group("/admin", middleware.RequireApproved(), middleware.RequireAdmin())
	admin.POST("/notifications/test-push", h.SendTestPush)
	admin.GET("/sessions/:id/rsvp-reminder", h.PreviewRSVPReminder)
	admin.POST("/sessions/:id/rsvp-reminder", h.SendRSVPReminder)
	admin.POST("/users/:id/balance-nudge", h.SendBalanceNudge)
	admin.GET("/notifications/:id/delivery", h.GetDeliveryStatus)
}

func (h *NotificationHandler) GetDeliveryStatus(c *gin.Context) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid notification ID"})
		return
	}
	status, err := h.notificationService.GetDeliveryStatus(c.Request.Context(), id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Delivery status not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Could not load delivery status"})
		return
	}
	c.JSON(http.StatusOK, status)
}

// RegisterHistoryRoutes binds approval consistently in production and tests.
func (h *NotificationHandler) RegisterHistoryRoutes(protected *gin.RouterGroup) {
	approved := protected.Group("", middleware.RequireApproved())
	approved.GET("/users/me/notifications/history", h.GetNotificationHistory)
	approved.GET("/notifications/:id", h.GetNotification)
	approved.POST("/notifications/:id/read", h.MarkNotificationRead)
}

func (h *NotificationHandler) GetNotification(c *gin.Context) {
	user, err := middleware.GetUserFromContext(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
		return
	}
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid notification ID"})
		return
	}
	notification, err := h.notificationService.GetUserNotification(id, user.ID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		c.JSON(http.StatusNotFound, gin.H{"error": "Notification not found"})
		return
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get notification"})
		return
	}
	c.JSON(http.StatusOK, services.WithNotificationNavigation(*notification))
}

// SendTestPush verifies push delivery for the signed-in admin without enabling
// preview notifications for the club or targeting another member.
func (h *NotificationHandler) SendTestPush(c *gin.Context) {
	actor, err := middleware.GetUserFromContext(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		return
	}

	result, err := h.notificationService.SendTestPush(c.Request.Context(), actor.ID)
	if err == nil {
		c.JSON(http.StatusOK, result)
		return
	}

	switch {
	case errors.Is(err, services.ErrPushDisabledForUser):
		c.JSON(http.StatusConflict, gin.H{"code": "push_disabled", "message": err.Error()})
	case errors.Is(err, services.ErrNoPushDevices):
		c.JSON(http.StatusConflict, gin.H{"code": "no_push_devices", "message": err.Error()})
	case errors.Is(err, services.ErrPushUnavailable):
		c.JSON(http.StatusServiceUnavailable, gin.H{"code": "push_unavailable", "message": err.Error()})
	default:
		c.JSON(http.StatusBadGateway, gin.H{"code": "push_delivery_failed", "message": "The push provider did not accept the test notification."})
	}
}

// GetPreferences returns the current user's notification preferences
func (h *NotificationHandler) GetPreferences(c *gin.Context) {
	user, err := middleware.GetUserFromContext(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		return
	}

	prefs, err := h.notificationService.GetUserPreferences(user.ID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get notification preferences"})
		return
	}

	c.JSON(http.StatusOK, prefs)
}

// GetNotificationHistory returns the user's notification history
func (h *NotificationHandler) GetNotificationHistory(c *gin.Context) {
	user, err := middleware.GetUserFromContext(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		return
	}

	// Parse query parameters
	limit := 20
	offset := 0
	if l := c.Query("limit"); l != "" {
		if parsed, err := strconv.Atoi(l); err == nil && parsed > 0 && parsed <= 100 {
			limit = parsed
		}
	}
	if o := c.Query("offset"); o != "" {
		if parsed, err := strconv.Atoi(o); err == nil && parsed >= 0 {
			offset = parsed
		}
	}

	notifications, err := h.notificationService.GetUserNotifications(user.ID, limit, offset)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to get notifications"})
		return
	}

	items := make([]services.NotificationNavigation, 0, len(notifications))
	for _, notification := range notifications {
		items = append(items, services.WithNotificationNavigation(notification))
	}
	c.JSON(http.StatusOK, items)
}

// MarkNotificationRead marks a notification as read
func (h *NotificationHandler) MarkNotificationRead(c *gin.Context) {
	user, err := middleware.GetUserFromContext(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		return
	}

	notificationID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid notification ID"})
		return
	}

	if err := h.notificationService.MarkNotificationRead(notificationID, user.ID); err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"error": "Notification not found"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to mark notification as read"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Notification marked as read"})
}

// SendBalanceNudge asks one low-balance member to top up. It always creates an
// in-app history item. request_id makes retries safe; delivery_state describes
// queued or terminal outcomes without claiming receipt by the member.
func (h *NotificationHandler) SendBalanceNudge(c *gin.Context) {
	actor, err := middleware.GetUserFromContext(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
		return
	}
	userID, err := uuid.Parse(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_member_id", "message": "Invalid member ID."})
		return
	}

	var request struct {
		RequestID string `json:"request_id" binding:"required"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "request_id_required", "message": services.ErrNudgeRequestRequired.Error()})
		return
	}
	requestID, parseErr := uuid.Parse(request.RequestID)
	if parseErr != nil || requestID == uuid.Nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "request_id_required", "message": services.ErrNudgeRequestRequired.Error()})
		return
	}
	result, err := h.notificationService.SendBalanceNudge(c.Request.Context(), userID, actor.ID, requestID)
	if err == nil {
		c.JSON(http.StatusCreated, result)
		return
	}

	var cooldown *services.BalanceNudgeCooldownError
	switch {
	case errors.Is(err, services.ErrNudgeRequestConflict):
		c.JSON(http.StatusConflict, gin.H{"code": "request_id_conflict", "message": err.Error()})
	case errors.Is(err, services.ErrMemberNotFound):
		c.JSON(http.StatusNotFound, gin.H{"code": "member_not_found", "message": "Member not found."})
	case errors.As(err, &cooldown):
		c.JSON(http.StatusTooManyRequests, gin.H{
			"code": "balance_nudge_cooldown", "message": "This member was already nudged in the last 24 hours.",
			"details": gin.H{"next_allowed_at": cooldown.NextAllowedAt},
		})
	case errors.Is(err, services.ErrBalanceNudgeSelf):
		c.JSON(http.StatusConflict, gin.H{"code": "cannot_nudge_self", "message": "You cannot nudge yourself."})
	case errors.Is(err, services.ErrBalanceNudgeNotNeeded):
		c.JSON(http.StatusConflict, gin.H{"code": "balance_nudge_not_needed", "message": "This member is not below the low-balance threshold."})
	case errors.Is(err, services.ErrBalanceNudgeNotAllowed):
		c.JSON(http.StatusConflict, gin.H{"code": "member_not_approved", "message": "Only approved members can receive a balance nudge."})
	case errors.Is(err, services.ErrNotificationsPaused), errors.Is(err, services.ErrNotificationsDisabled):
		c.JSON(http.StatusServiceUnavailable, gin.H{"code": "notifications_unavailable", "message": err.Error()})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"code": "internal", "message": "Could not send the balance nudge."})
	}
}

// RegisterAnnouncementRoutes shares approved-admin authorization with tests.
func (h *NotificationHandler) RegisterAnnouncementRoutes(protected *gin.RouterGroup) {
	admin := protected.Group("/admin", middleware.RequireApproved(), middleware.RequireAdmin())
	admin.POST("/announcements", h.SendAnnouncement)
}

type SendAnnouncementRequest struct {
	RequestID uuid.UUID `json:"request_id" binding:"required"`
	Title     string    `json:"title" binding:"required"`
	Body      string    `json:"body" binding:"required"`
}

func (h *NotificationHandler) SendAnnouncement(c *gin.Context) {
	actor, err := middleware.GetUserFromContext(c)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "Authentication required"})
		return
	}
	var req SendAnnouncementRequest
	if c.ShouldBindJSON(&req) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_announcement", "message": "A request ID, title and message are required."})
		return
	}
	publication, err := services.NewAnnouncementService(h.notificationService).Publish(actor.ID, req.RequestID, req.Title, req.Body)
	if err == nil {
		c.JSON(http.StatusCreated, publication)
		return
	}
	switch {
	case errors.Is(err, services.ErrAnnouncementRequestConflict):
		c.JSON(http.StatusConflict, gin.H{"code": "announcement_request_conflict", "message": err.Error()})
	case errors.Is(err, services.ErrAnnouncementInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"code": "invalid_announcement", "message": err.Error()})
	case errors.Is(err, services.ErrAnnouncementNotAllowed):
		c.JSON(http.StatusForbidden, gin.H{"code": "announcement_not_allowed", "message": err.Error()})
	default:
		c.JSON(http.StatusInternalServerError, gin.H{"code": "announcement_unavailable", "message": "Could not confirm publication. Retry the same message."})
	}
}
