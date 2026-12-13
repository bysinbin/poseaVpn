package config

import (
	"strings"
	"testing"
)

func TestGenerateQRDataURL(t *testing.T) {
	sample := `[Interface]
PrivateKey = aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa=
Address = 10.0.0.2/24

[Peer]
PublicKey = bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb=
Endpoint = 203.0.113.1:51820
AllowedIPs = 0.0.0.0/0
`
	uri, err := GenerateQRDataURL(sample)
	if err != nil {
		t.Fatalf("GenerateQRDataURL failed: %v", err)
	}
	if !strings.HasPrefix(uri, "data:image/png;base64,") {
		t.Fatalf("unexpected QR data URL prefix: %.40s", uri)
	}
	if len(uri) < 200 {
		t.Fatalf("QR data URL suspiciously short: %d", len(uri))
	}
	if _, err := GenerateQRDataURL(""); err == nil {
		t.Error("expected error for empty input")
	}
}
