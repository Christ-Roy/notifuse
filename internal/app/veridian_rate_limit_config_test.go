package app

import (
	"testing"

	"github.com/Notifuse/notifuse/config"
)

// Sans ces deux secrets, l'exemption HMAC et le seau par identité retombent à rien : le rate-limit croirait de nouveau
// un en-tête ou un jeton non vérifiés, ou n'exempterait plus le Hub.
func TestVeridianRateLimitConfig_PorteLesSecrets(t *testing.T) {
	cfg := &config.Config{HubAPISecret: "hub"}
	cfg.Security.JWTSecret = []byte("jwt")
	c := veridianRateLimitConfig(cfg)
	if c.HubSecret != "hub" || string(c.JWTSecret) != "jwt" {
		t.Fatalf("secrets non transmis : hub=%q jwt=%q", c.HubSecret, c.JWTSecret)
	}
	if c := veridianRateLimitConfig(nil); c.HubSecret != "" || c.JWTSecret != nil {
		t.Fatal("config absente : aucun secret")
	}
}

// Sans la vérification du compte de service branchée, l'e2e et le rapprochement du Hub au jeton prennent 429 (14/12).
func TestVeridianRateLimitConfig_BrancheLeCompteDeService(t *testing.T) {
	if veridianRateLimitConfig(&config.Config{}).PlatformService == nil || veridianRateLimitConfig(nil).PlatformService == nil {
		t.Fatal("PlatformService non branché")
	}
}
