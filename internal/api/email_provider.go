package api

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/senumi-systems/undakit-engine/internal/auth"
	"github.com/senumi-systems/undakit-engine/internal/email"
)

type emailProviderStatus struct {
	Configured bool `json:"configured"`
}

// HandleEmailProviderStatus reveals only whether the tenant's server-managed
// SMTP sender is available. It never returns host credentials or secret data.
func (h *Handler) HandleEmailProviderStatus(c *gin.Context) {
	sender := h.runtimeService(c, c.GetString("site_name")).Mailer
	c.JSON(http.StatusOK, gin.H{"data": emailProviderStatus{Configured: sender != nil && sender.Configured()}})
}

// HandleEmailProviderTest sends a short test message to the verified signed-in
// administrator. SMTP connection settings remain server-managed.
func (h *Handler) HandleEmailProviderTest(c *gin.Context) {
	sender := h.runtimeService(c, c.GetString("site_name")).Mailer
	if sender == nil || !sender.Configured() {
		writeError(c, http.StatusConflict, "email.not_configured", "Outbound email is not configured for this tenant", nil)
		return
	}
	to := ""
	if value, exists := c.Get("user_obj"); exists {
		if user, ok := value.(*auth.User); ok && user != nil {
			to = strings.TrimSpace(user.Email)
		}
	}
	if to == "" || !strings.Contains(to, "@") {
		writeError(c, http.StatusUnprocessableEntity, "email.recipient_missing", "Your account must have an email address before a test message can be sent", nil)
		return
	}
	if err := sender.SendContext(c.Request.Context(), &email.Message{
		To: []string{to}, Subject: "Your workspace email setup is working",
		TextBody: "This test message confirms that your workspace can send email through its configured provider.",
	}); err != nil {
		writeError(c, http.StatusBadGateway, "email.delivery_failed", "The email provider could not deliver the test message", nil)
		return
	}
	c.JSON(http.StatusOK, gin.H{"data": gin.H{"sent": true}})
}
