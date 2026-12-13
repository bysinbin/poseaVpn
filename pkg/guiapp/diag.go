package guiapp

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// PingResult summarizes a reachability probe against a tunnel endpoint or internal target.
type PingResult struct {
	Host      string `json:"host"`
	Reachable bool   `json:"reachable"`
	AvgMs     string `json:"avgMs,omitempty"`
	Summary   string `json:"summary"`
}

var validHostRe = regexp.MustCompile(`^[A-Za-z0-9._:-]+$`)

func extractPingHost(target string) (string, error) {
	t := strings.TrimSpace(target)
	if t == "" {
		return "", fmt.Errorf("hedef adres boş")
	}
	// If URL (e.g. https://hs.example.com:443)
	if idx := strings.Index(t, "://"); idx >= 0 {
		t = t[idx+3:]
		if slash := strings.IndexByte(t, '/'); slash >= 0 {
			t = t[:slash]
		}
	}
	// If CIDR (e.g. 10.0.0.2/24)
	if p, err := netip.ParsePrefix(t); err == nil {
		t = p.Addr().String()
	} else if h, _, err := net.SplitHostPort(t); err == nil {
		t = h
	}
	t = strings.Trim(t, "[] ")
	if t == "" || !validHostRe.MatchString(t) {
		return "", fmt.Errorf("geçersiz ping hedefi: %q", target)
	}
	return t, nil
}

// PingTarget runs a short 3-packet ICMP ping test and returns reachability and average latency.
func (a *App) PingTarget(target string) (PingResult, error) {
	host, err := extractPingHost(target)
	if err != nil {
		return PingResult{}, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "ping", "-n", "3", "-w", "1000", host)
		hideConsoleWindow(cmd)
	} else {
		cmd = exec.CommandContext(ctx, "ping", "-c", "3", "-W", "1", host)
	}

	outBytes, runErr := cmd.CombinedOutput()
	out := strings.TrimSpace(string(outBytes))
	reachable := runErr == nil && (strings.Contains(strings.ToLower(out), "ttl=") || strings.Contains(out, "0% loss") || strings.Contains(out, "0% packet loss") || strings.Contains(out, "kayıp = 0"))

	avg := extractAvgLatency(out)
	summary := fmt.Sprintf("%s ulaşılamıyor", host)
	if reachable {
		if avg != "" {
			summary = fmt.Sprintf("%s erişilebilir (%s)", host, avg)
		} else {
			summary = fmt.Sprintf("%s erişilebilir", host)
		}
	} else if avg != "" {
		reachable = true
		summary = fmt.Sprintf("%s kısmen erişilebilir (%s)", host, avg)
	}

	return PingResult{
		Host:      host,
		Reachable: reachable,
		AvgMs:     avg,
		Summary:   summary,
	}, nil
}

var (
	winAvgRe  = regexp.MustCompile(`(?:Average|Ortalama)\s*=\s*([0-9]+ms)`)
	unixAvgRe = regexp.MustCompile(`=\s*[0-9.]+/([0-9.]+)/`)
)

func extractAvgLatency(out string) string {
	if m := winAvgRe.FindStringSubmatch(out); len(m) == 2 {
		return m[1]
	}
	if m := unixAvgRe.FindStringSubmatch(out); len(m) == 2 {
		return m[1] + " ms"
	}
	return ""
}
