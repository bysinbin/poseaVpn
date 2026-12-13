package tailscale

import (
	"strings"
	"testing"
)

func TestParseTailscale(t *testing.T) {
	txt := `[Tailscale]
LoginServer = https://hs.posea.io
AuthKey = tskey-auth-12345
AcceptRoutes = true
AcceptDNS = false
ExitNode = 100.64.0.1
`
	if !IsTailscaleConfig(txt) {
		t.Fatal("expected IsTailscaleConfig=true")
	}
	cfg, err := Parse(strings.NewReader(txt))
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if cfg.LoginServer != "https://hs.posea.io" || cfg.AuthKey != "tskey-auth-12345" || !cfg.AcceptRoutes || cfg.AcceptDNS {
		t.Fatalf("unexpected config: %+v", cfg)
	}

	if _, err := Parse(strings.NewReader("[Tailscale]\nhs.invalid = 1\nLoginServer = hs.invalid\n")); err == nil {
		t.Error("expected error for invalid LoginServer without scheme")
	}
}
