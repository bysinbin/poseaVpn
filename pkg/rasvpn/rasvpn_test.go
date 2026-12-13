package rasvpn

import (
	"strings"
	"testing"
)

func TestParseL2TPAndIKEv2(t *testing.T) {
	l2tp := `[L2TP]
Server = vpn.example.com
PreSharedKey = SuperSecretPSK
Routes = 192.168.10.0/24, 10.20.0.0/16
DNS = 192.168.10.1
`
	if !IsRASConfig(l2tp) {
		t.Fatal("expected IsRASConfig=true for L2TP")
	}
	cfg, err := Parse(strings.NewReader(l2tp))
	if err != nil {
		t.Fatalf("Parse L2TP failed: %v", err)
	}
	if cfg.Proto != "l2tp" || cfg.Server != "vpn.example.com" || cfg.PreSharedKey != "SuperSecretPSK" {
		t.Fatalf("unexpected parsed L2TP config: %+v", cfg)
	}
	if !cfg.NeedsAuth || !cfg.SplitTunneling || len(cfg.Routes) != 2 {
		t.Fatalf("unexpected flags/routes: %+v", cfg)
	}

	ike := `[IKEv2]
Server = ike.example.com
Auth = eap
Username = ali
Password = veli
`
	cfg2, err := Parse(strings.NewReader(ike))
	if err != nil {
		t.Fatalf("Parse IKEv2 failed: %v", err)
	}
	if cfg2.Proto != "ikev2" || cfg2.NeedsAuth {
		t.Fatalf("unexpected IKEv2 config: %+v", cfg2)
	}

	// Missing PSK for L2TP must fail
	if _, err := Parse(strings.NewReader("[L2TP]\nServer = vpn.test\n")); err == nil {
		t.Error("expected error when L2TP lacks PreSharedKey")
	}
}
