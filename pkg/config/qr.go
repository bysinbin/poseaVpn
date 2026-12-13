package config

import (
	"encoding/base64"
	"fmt"
	"strings"

	qrcode "github.com/skip2/go-qrcode"
)

// GenerateQRDataURL encodes configuration text into a PNG QR code data URL ("data:image/png;base64,...").
func GenerateQRDataURL(text string) (string, error) {
	text = strings.TrimSpace(strings.TrimPrefix(text, "\ufeff"))
	if text == "" {
		return "", fmt.Errorf("yapılandırma metni boş")
	}
	png, err := qrcode.Encode(text, qrcode.Medium, 280)
	if err != nil {
		return "", fmt.Errorf("QR kod üretilemedi: %w", err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(png), nil
}
