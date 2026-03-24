package config

import (
	"fmt"
	"os"
	"strings"
)

// Config holds test environment configuration.
type Config struct {
	GatewayURL      string
	KafkaBrokers    string
	BaseEmail       string // base email used to derive tagged addresses
	Password        string
	BootstrapSecret string
}

// Load reads configuration from environment variables with defaults.
func Load() *Config {
	return &Config{
		GatewayURL:      getEnv("TEST_GATEWAY_URL", "http://localhost:8080"),
		KafkaBrokers:    getEnv("TEST_KAFKA_BROKERS", "localhost:9094"),
		BaseEmail:       getEnv("TEST_BASE_EMAIL", "REMOVED_STUDENT_EMAIL@raf.rs"),
		Password:        "REMOVED_ADMIN_PASSWORD",
		BootstrapSecret: getEnv("BOOTSTRAP_SECRET", "REMOVED_OLD_BOOTSTRAP_SECRET"),
	}
}

// AdminEmail returns the base email with the +admin tag.
// e.g. REMOVED_STUDENT_EMAIL@raf.rs → REMOVED_STUDENT_EMAIL+admin@raf.rs
// This is the address used by the seeded admin employee account.
func (c *Config) AdminEmail() string {
	return buildTaggedEmail(c.BaseEmail, "admin")
}

// ClientEmail returns the base email with a numbered +clientN tag.
// e.g. REMOVED_STUDENT_EMAIL@raf.rs + n=1 → REMOVED_STUDENT_EMAIL+client1@raf.rs
// Use sequential numbers across tests to avoid email collisions.
func (c *Config) ClientEmail(n int) string {
	return buildTaggedEmail(c.BaseEmail, fmt.Sprintf("client%d", n))
}

// buildTaggedEmail inserts +tag before the @ in an email address.
func buildTaggedEmail(base, tag string) string {
	at := strings.Index(base, "@")
	if at < 0 {
		return base
	}
	return base[:at] + "+" + tag + base[at:]
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}
