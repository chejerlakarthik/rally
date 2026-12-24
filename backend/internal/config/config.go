package config

import (
	"errors"
	"os"

	"github.com/joho/godotenv"
)

type Config struct {
	GroqAPIKey                      string
	GroqModel                       string
	GroqSpeechModel                 string
	Port                            string
	DatabaseURL                     string
	Auth0Domain                     string
	Auth0Audience                   string
	AdminEmail                      string
	Timezone                        string
	FrontendURL                     string
	GinMode                         string
	NotificationsDisabled           bool
	NotificationWorkerEnabled       bool
	NotificationsDisabledAllowEmail string
	InvitationTestEmailsEnabled     bool

	// Firebase FCM configuration
	FirebaseProjectID   string
	FirebaseCredentials string // JSON string of service account credentials

	// SendGrid email configuration
	SendGridAPIKey    string
	SendGridFromEmail string
	SendGridFromName  string
}

func Load() *Config {
	godotenv.Load()

	return &Config{
		GroqAPIKey:                      getEnv("GROQ_API_KEY", ""),
		GroqModel:                       getEnv("GROQ_MODEL", "openai/gpt-oss-120b"),
		GroqSpeechModel:                 getEnv("GROQ_SPEECH_MODEL", "whisper-large-v3-turbo"),
		Port:                            getEnv("PORT", "8080"),
		DatabaseURL:                     getEnv("DATABASE_URL", "postgres://badminton:badminton123@localhost:5432/badminton_club?sslmode=disable"),
		Auth0Domain:                     getEnv("AUTH0_DOMAIN", ""),
		Auth0Audience:                   getEnv("AUTH0_AUDIENCE", ""),
		AdminEmail:                      getEnv("ADMIN_EMAIL", ""),
		Timezone:                        getEnv("TIMEZONE", "Australia/Sydney"),
		FrontendURL:                     getEnv("FRONTEND_URL", "http://localhost:5173"),
		GinMode:                         getEnv("GIN_MODE", "debug"),
		NotificationWorkerEnabled:       getEnv("NOTIFICATION_WORKER_ENABLED", "false") == "true",
		NotificationsDisabled:           getEnv("NOTIFICATIONS_DISABLED", "false") != "false",
		NotificationsDisabledAllowEmail: getEnv("NOTIFICATIONS_DISABLED_ALLOW_EMAIL", ""),
		InvitationTestEmailsEnabled:     getEnv("INVITATION_TEST_EMAILS_ENABLED", "false") == "true",

		// Firebase FCM
		FirebaseProjectID:   getEnv("FIREBASE_PROJECT_ID", ""),
		FirebaseCredentials: getEnv("FIREBASE_CREDENTIALS", ""),

		// SendGrid
		SendGridAPIKey:    getEnv("SENDGRID_API_KEY", ""),
		SendGridFromEmail: getEnv("SENDGRID_FROM_EMAIL", "noreply@rally.club"),
		SendGridFromName:  getEnv("SENDGRID_FROM_NAME", "Rally"),
	}
}

func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

// ValidateNotificationDeliveryReadiness prevents a production queue cutover
// without the private drain worker. Stopped staging may deploy before provisioning.
func (c *Config) ValidateNotificationDeliveryReadiness() error {
	if c.GinMode == "release" && !c.NotificationsDisabled && !c.NotificationWorkerEnabled {
		return errors.New("enabled notification delivery requires NOTIFICATION_WORKER_ENABLED=true and a provisioned private worker")
	}
	return nil
}
