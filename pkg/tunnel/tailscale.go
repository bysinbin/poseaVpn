package tunnel

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"poseavpn/pkg/tailscale"
)

// TailscaleTunnel manages a Tailscale/Headscale connection via tailscale CLI.
type TailscaleTunnel struct {
	name      string
	binPath   string
	cfg       *tailscale.Config
	startedAt time.Time
	logPath   string

	mu        sync.Mutex
	running   bool
	addresses []string
	rxBytes   uint64
	txBytes   uint64
	stopOnce  sync.Once
	stopCh    chan struct{}
}

// FindTailscaleBinary locates tailscale.exe / tailscale on the host.
func FindTailscaleBinary() (string, error) {
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		candidates := []string{
			filepath.Join(dir, "tailscale", "tailscale.exe"),
			filepath.Join(dir, "bin", "tailscale", "tailscale.exe"),
			filepath.Join(dir, "..", "bin", "tailscale", "tailscale.exe"),
			filepath.Join(dir, "tailscale"),
		}
		for _, c := range candidates {
			if _, serr := os.Stat(c); serr == nil {
				return filepath.Abs(c)
			}
		}
	}
	if runtime.GOOS == "windows" {
		for _, c := range []string{
			filepath.Join(os.Getenv("ProgramFiles"), "Tailscale", "tailscale.exe"),
			`C:\Program Files\Tailscale\tailscale.exe`,
			`C:\Program Files (x86)\Tailscale\tailscale.exe`,
		} {
			if c != "" {
				if _, err := os.Stat(c); err == nil {
					return c, nil
				}
			}
		}
	}
	if p, err := exec.LookPath("tailscale"); err == nil {
		return p, nil
	}
	return "", fmt.Errorf("Tailscale istemcisi bulunamadı. Lütfen Tailscale uygulamasını kurun (https://tailscale.com/download) veya bin\\tailscale\\tailscale.exe yoluna ekleyin")
}

// StartTailscale brings up a Tailscale / Headscale tunnel using the parsed profile.
func StartTailscale(name, configData string) (*TailscaleTunnel, error) {
	binPath, err := FindTailscaleBinary()
	if err != nil {
		return nil, err
	}

	cfg, err := tailscale.Parse(strings.NewReader(configData))
	if err != nil {
		return nil, fmt.Errorf("Tailscale yapılandırması geçersiz: %w", err)
	}

	logPath := OpenVPNLogPath(name)
	_ = os.WriteFile(logPath, []byte(""), 0o644)
	appendTailscaleLog(logPath, "Starting Tailscale profile %s (bin: %s)", name, binPath)

	args := []string{"up", "--reset"}
	if cfg.LoginServer != "" {
		args = append(args, "--login-server="+cfg.LoginServer)
	}
	if cfg.AuthKey != "" {
		args = append(args, "--auth-key="+cfg.AuthKey)
	}
	if cfg.ExitNode != "" {
		args = append(args, "--exit-node="+cfg.ExitNode)
	}
	if cfg.Hostname != "" {
		args = append(args, "--hostname="+cfg.Hostname)
	}
	if cfg.AcceptRoutes {
		args = append(args, "--accept-routes=true")
	} else {
		args = append(args, "--accept-routes=false")
	}
	if cfg.AcceptDNS {
		args = append(args, "--accept-dns=true")
	} else {
		args = append(args, "--accept-dns=false")
	}
	args = append(args, "--timeout=20s")

	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binPath, args...)
	hideCmdWindow(cmd)
	out, upErr := cmd.CombinedOutput()
	outStr := strings.TrimSpace(string(out))
	if outStr != "" {
		appendTailscaleLog(logPath, "%s", outStr)
	}
	if upErr != nil {
		return nil, fmt.Errorf("Tailscale başlatılamadı: %s (%v)", outStr, upErr)
	}

	t := &TailscaleTunnel{
		name:      name,
		binPath:   binPath,
		cfg:       cfg,
		startedAt: time.Now(),
		logPath:   logPath,
		running:   true,
		stopCh:    make(chan struct{}),
	}
	t.pollStatus()
	go t.monitor()
	return t, nil
}

func appendTailscaleLog(logPath, format string, args ...interface{}) {
	msg := fmt.Sprintf("[%s] %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(format, args...))
	if f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644); err == nil {
		_, _ = f.WriteString(msg)
		_ = f.Close()
	}
}

func (t *TailscaleTunnel) TunnelName() string     { return t.name }
func (t *TailscaleTunnel) Proto() string          { return "tailscale" }
func (t *TailscaleTunnel) StartedTime() time.Time { return t.startedAt }

func (t *TailscaleTunnel) IsRunning() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.running
}

func (t *TailscaleTunnel) Reach() []netip.Prefix {
	return t.cfg.Routes
}

func (t *TailscaleTunnel) Stop() error {
	t.stopOnce.Do(func() {
		close(t.stopCh)
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, t.binPath, "down")
		hideCmdWindow(cmd)
		if out, err := cmd.CombinedOutput(); err != nil {
			appendTailscaleLog(t.logPath, "tailscale down warning: %v (%s)", err, strings.TrimSpace(string(out)))
		} else {
			appendTailscaleLog(t.logPath, "tailscale down completed")
		}
		t.mu.Lock()
		t.running = false
		t.mu.Unlock()
	})
	return nil
}

func (t *TailscaleTunnel) Status() StatusInfo {
	t.mu.Lock()
	defer t.mu.Unlock()
	ep := "controlplane.tailscale.com"
	if t.cfg.LoginServer != "" {
		ep = t.cfg.LoginServer
	}
	routes := make([]string, 0, len(t.cfg.Routes))
	for _, r := range t.cfg.Routes {
		routes = append(routes, r.String())
	}
	if len(routes) == 0 {
		routes = []string{"100.64.0.0/10"}
	}
	return StatusInfo{
		Active:      t.running,
		TunnelName:  t.name,
		Addresses:   append([]string(nil), t.addresses...),
		Endpoints:   []string{ep},
		AllowedIPs:  routes,
		Transport:   "Tailscale",
		ConnectedAt: t.startedAt.Unix(),
		RxBytes:     t.rxBytes,
		TxBytes:     t.txBytes,
		Proto:       "tailscale",
	}
}

func (t *TailscaleTunnel) pollStatus() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, t.binPath, "status", "--json")
	hideCmdWindow(cmd)
	out, err := cmd.Output()
	if err != nil {
		return
	}
	var st struct {
		BackendState string   `json:"BackendState"`
		TailscaleIPs []string `json:"TailscaleIPs"`
		AuthURL      string   `json:"AuthURL"`
		Peer         map[string]struct {
			RxBytes uint64 `json:"RxBytes"`
			TxBytes uint64 `json:"TxBytes"`
		} `json:"Peer"`
	}
	if err := json.Unmarshal(out, &st); err != nil {
		return
	}
	if st.AuthURL != "" {
		appendTailscaleLog(t.logPath, "Interactive login URL: %s", st.AuthURL)
	}
	var rx, tx uint64
	for _, p := range st.Peer {
		rx += p.RxBytes
		tx += p.TxBytes
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	if st.BackendState == "Stopped" || st.BackendState == "NoState" {
		t.running = false
		return
	}
	t.addresses = st.TailscaleIPs
	t.rxBytes = rx
	t.txBytes = tx
}

func (t *TailscaleTunnel) monitor() {
	ticker := time.NewTicker(4 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-t.stopCh:
			return
		case <-ticker.C:
			t.pollStatus()
			if !t.IsRunning() {
				appendTailscaleLog(t.logPath, "Tailscale disconnected")
				return
			}
		}
	}
}
