package rasvpn

import (
	"bufio"
	"fmt"
	"io"
	"net/netip"
	"os"
	"strings"
)

// Config represents an L2TP/IPsec or IKEv2 VPN profile.
type Config struct {
	Proto          string         `json:"proto"` // "l2tp", "ikev2", or "ipsec"
	Server         string         `json:"server"`
	PreSharedKey   string         `json:"preshared_key,omitempty"`
	Auth           string         `json:"auth,omitempty"` // mschapv2 | pap | chap | eap | machinecertificate
	Username       string         `json:"username,omitempty"`
	Password       string         `json:"password,omitempty"`
	SplitTunneling bool           `json:"split_tunneling"`
	Routes         []netip.Prefix `json:"routes,omitempty"`
	DNS            []string       `json:"dns,omitempty"`
	NeedsAuth      bool           `json:"needs_auth"`
}

// IsRASConfig reports whether text appears to be an L2TP/IKEv2/IPsec profile.
func IsRASConfig(text string) bool {
	for _, line := range strings.Split(strings.TrimPrefix(text, "\ufeff"), "\n") {
		s := strings.TrimSpace(line)
		if s == "" || strings.HasPrefix(s, "#") || strings.HasPrefix(s, ";") {
			continue
		}
		lower := strings.ToLower(s)
		if lower == "[l2tp]" || lower == "[ikev2]" || lower == "[ipsec]" {
			return true
		}
	}
	return false
}

// ParseFile parses an L2TP/IKEv2/IPsec configuration file.
func ParseFile(path string) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("failed to open config file: %w", err)
	}
	defer f.Close()
	return Parse(f)
}

// Parse parses an L2TP/IKEv2/IPsec configuration from an io.Reader.
func Parse(r io.Reader) (*Config, error) {
	cfg := &Config{}
	var section string
	splitSet := false

	scanner := bufio.NewScanner(r)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(strings.TrimPrefix(scanner.Text(), "\ufeff"))
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			sec := strings.ToLower(strings.TrimSpace(line[1 : len(line)-1]))
			switch sec {
			case "l2tp", "ikev2", "ipsec":
				section = sec
				if cfg.Proto == "" {
					cfg.Proto = sec
				}
			default:
				return nil, fmt.Errorf("line %d: unknown section [%s]", lineNo, sec)
			}
			continue
		}
		if section == "" {
			return nil, fmt.Errorf("line %d: key/value outside [L2TP], [IKEv2] or [IPsec] section", lineNo)
		}

		eq := strings.IndexByte(line, '=')
		if eq < 0 {
			return nil, fmt.Errorf("line %d: expected Key = Value", lineNo)
		}
		key := strings.ToLower(strings.TrimSpace(line[:eq]))
		val := strings.TrimSpace(line[eq+1:])

		switch key {
		case "type":
			t := strings.ToLower(val)
			if t != "l2tp" && t != "ikev2" && t != "ipsec" {
				return nil, fmt.Errorf("line %d: unsupported type %q (use l2tp, ikev2 or ipsec)", lineNo, val)
			}
			cfg.Proto = t
		case "server", "endpoint", "remote":
			cfg.Server = val
		case "presharedkey", "psk":
			cfg.PreSharedKey = val
		case "auth", "authentication":
			cfg.Auth = strings.ToLower(val)
		case "username", "user":
			cfg.Username = val
		case "password", "pass":
			cfg.Password = val
		case "splittunneling", "split_tunneling":
			splitSet = true
			cfg.SplitTunneling = parseBool(val)
		case "routes", "allowedips":
			for _, item := range strings.Split(val, ",") {
				item = strings.TrimSpace(item)
				if item == "" {
					continue
				}
				p, err := netip.ParsePrefix(item)
				if err != nil {
					return nil, fmt.Errorf("line %d: invalid route CIDR %q: %w", lineNo, item, err)
				}
				cfg.Routes = append(cfg.Routes, p)
			}
		case "dns":
			for _, item := range strings.Split(val, ",") {
				item = strings.TrimSpace(item)
				if item != "" {
					cfg.DNS = append(cfg.DNS, item)
				}
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}

	if cfg.Proto == "" {
		return nil, fmt.Errorf("missing [L2TP], [IKEv2] or [IPsec] section")
	}
	if strings.TrimSpace(cfg.Server) == "" {
		return nil, fmt.Errorf("Server adresi zorunludur")
	}
	if cfg.Proto == "l2tp" && strings.TrimSpace(cfg.PreSharedKey) == "" {
		return nil, fmt.Errorf("L2TP için PreSharedKey zorunludur")
	}
	if cfg.Auth == "" {
		if cfg.Proto == "l2tp" {
			cfg.Auth = "mschapv2"
		} else {
			cfg.Auth = "eap"
		}
	}
	if !splitSet && len(cfg.Routes) > 0 {
		cfg.SplitTunneling = true
	}
	cfg.NeedsAuth = cfg.Auth != "machinecertificate" && (strings.TrimSpace(cfg.Username) == "" || strings.TrimSpace(cfg.Password) == "")

	return cfg, nil
}

func parseBool(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	return s == "true" || s == "1" || s == "yes" || s == "on"
}
