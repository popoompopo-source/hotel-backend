package utils

import (
	"fmt"
	"log"
	"strings"
)

// SendAdminResetEmail sends a password reset email for admins.
func SendAdminResetEmail(recipientEmail, resetLink, name string) error {
	safe := func(s string) string {
		return strings.TrimSpace(s)
	}

	recipientEmail = safe(recipientEmail)
	resetLink = safe(resetLink)
	name = safe(name)

	if recipientEmail == "" || resetLink == "" {
		return fmt.Errorf("missing recipient email or reset link")
	}

	if !(strings.HasPrefix(resetLink, "http://") || strings.HasPrefix(resetLink, "https://")) {
		resetLink = "https://" + strings.TrimLeft(resetLink, "/")
	}

	subject := "Reset your password"
	textBody := fmt.Sprintf(
		"Hello %s,\n\n"+
			"You requested to reset your password.\n"+
			"Please click the link below to set a new password:\n\n%s\n\n"+
			"If you did not request this, please ignore this email.",
		nameOrFallback(name, "there"),
		resetLink,
	)

	htmlBody := fmt.Sprintf(`
<div style="font-family:Arial, sans-serif; line-height:1.6; color:#333;">
  <h2>Password Reset</h2>
  <p>Hello %s,</p>
  <p>You requested to reset your password. Click the button below to set a new password.</p>
  <p style="margin:20px 0;">
    <a href="%s" style="background:#2563eb; color:#fff; padding:10px 18px; text-decoration:none; border-radius:6px; display:inline-block;">
      Reset Password
    </a>
  </p>
  <p>If you did not request this, please ignore this email.</p>
</div>
`, nameOrFallback(name, "there"), resetLink)

	if err := sendResendEmail([]string{recipientEmail}, subject, htmlBody, textBody, "", ""); err != nil {
		log.Printf("Failed to send reset email to %s: %v", recipientEmail, err)
		return err
	}
	return nil
}

func nameOrFallback(name, fallback string) string {
	if strings.TrimSpace(name) == "" {
		return fallback
	}
	return name
}
