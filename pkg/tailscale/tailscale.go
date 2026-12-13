package tailscale

import (
	"bufio"
	"fmt"
	"io"
	"net/netip"
	"os"
	"strings"
)

// Config represents a Tailscale / Headscale profile configuration.
type Config struct {
	LoginServer  string         `json:"login_server,omitempty"`
	AuthKey      string         `json:"auth_key,omitempty"`
	ExitNode     string         `json:"exit_node,omitempty"`
	Hostname     string         `json:"hostname,omitempty"`
	AcceptRoutes bool           `json:"accept_routes"`
	AcceptDNS    bool           `json:"accept_dns"`
	Routes       []netip.Prefix `json:"routes,omitempty"`
}

// IsTailscaleConfig reports whether text is a [Tailscale] configuration.
func IsTailscaleConfig(text string) bool {
	for _, line := range strings.Split(strings.TrimPrefix(text, "\ufeff"), "\n") {
		s := strings.TrimSpace(line)
		if s == "" || strings.HasPrefix(s, "#") || strings.HasPrefix(s, ";") {
			continue
		}
		if strings.EqualFold(s, "[tailscale]") {
			return true
		}
	}
	return false
}

// ParseFile parses a [Tailscale] configuration file.
func ParseFile(path string) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("failed to open config file: %w", err)
	}
	defer f.Close()
	return Parse(f)
}

// Parse parses a [Tailscale] profile from an io.Reader.
func Parse(r io.Reader) (*Config, error) {
	cfg := &Config{
		AcceptRoutes: true,
		AcceptDNS:    true,
	}
	hasSection := false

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
			if sec != "tailscale" {
				return nil, fmt.Errorf("line %d: unknown section [%s]", lineNo, sec)
			}
			hasSection = true
			continue
		}
		if !hasSection {
			return nil, fmt.Errorf("line %d: key/value outside [Tailscale] section", lineNo)
		}
		eq := strings.IndexByte(line, '=')
		if eq < 0 {
			return nil, fmt.Errorf("line %d: expected Key = Value", lineNo)
		}
		key := strings.ToLower(strings.TrimSpace(line[:eq]))
		val := strings.TrimSpace(line[eq+1:])

		switch key {
		case "loginserver", "login_server", "controlurl", "server":
			if val != "" && !strings.HasPrefix(val, "http://") && !strings.HasPrefix(val, "https://") {
				return nil, fmt.Errorf("line %d: LoginServer must start with http:// or https://", lineNo)
			}
			cfg.LoginServer = val
		case "authkey", "auth_key":
			cfg.AuthKey = val
		case "exitnode", "exit_node":
			cfg.ExitNode = val
		case "hostname":
			cfg.Hostname = val
		case "acceptroutes", "accept_routes":
			cfg.AcceptRoutes = parseBool(val)
		case "acceptdns", "accept_dns":
			cfg.AcceptDNS = parseBool(val)
		case "routes":
			for _, item := range strings.Split(val, ",") {
				item = strings.TrimSpace(item)
				if item == "" {
					continue
				}
				p, err := netip.ParsePrefix(item)
				if err != nil {
					return nil, fmt.Errorf("line %d: invalid route %q: %w", lineNo, item, err)
				}
				cfg.Routes = append(cfg.Routes, p)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if !hasSection {
		return nil, fmt.Errorf("missing [Tailscale] section")
	}
	return cfg, nil
}

func parseBool(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	return s == "true" || s == "1" || s == "yes" || s == "on"
}
