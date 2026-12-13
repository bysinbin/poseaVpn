//go:build windows

package tunnel

import (
	"encoding/json"
	"fmt"
	"log"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"poseavpn/pkg/rasvpn"
)

// RASTunnel manages an active Windows native L2TP/IPsec or IKEv2 VPN connection.
type RASTunnel struct {
	name      string
	connName  string
	cfg       *rasvpn.Config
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

func psQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

func runHiddenPowerShell(script string) (string, error) {
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000, // CREATE_NO_WINDOW
	}
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func runHiddenCmd(bin string, args ...string) (string, error) {
	cmd := exec.Command(bin, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: 0x08000000,
	}
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func appendTunnelLog(logPath, format string, args ...interface{}) {
	msg := fmt.Sprintf("[%s] %s\n", time.Now().Format("15:04:05"), fmt.Sprintf(format, args...))
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err == nil {
		_, _ = f.WriteString(msg)
		_ = f.Close()
	}
}

// StartRAS configures and dials a Windows L2TP/IPsec or IKEv2 VPN tunnel.
func StartRAS(name, configData, username, password string) (*RASTunnel, error) {
	cfg, err := rasvpn.Parse(strings.NewReader(configData))
	if err != nil {
		return nil, fmt.Errorf("RAS yapılandırması geçersiz: %w", err)
	}

	user := strings.TrimSpace(username)
	pass := password
	if user == "" {
		user = cfg.Username
	}
	if pass == "" {
		pass = cfg.Password
	}
	if cfg.Auth != "machinecertificate" && (user == "" || pass == "") {
		return nil, fmt.Errorf("AUTH_REQUIRED: '%s' profili kullanıcı adı ve parola gerektiriyor", name)
	}

	logPath := OpenVPNLogPath(name)
	_ = os.WriteFile(logPath, []byte(""), 0o644)

	connName := "PoseaVPN-" + cleanAdapterName(name)
	tunnelType := "Ikev2"
	if cfg.Proto == "l2tp" {
		tunnelType = "L2tp"
	}

	authMethod := "Eap"
	switch cfg.Auth {
	case "mschapv2":
		authMethod = "MSChapv2"
	case "pap":
		authMethod = "Pap"
	case "chap":
		authMethod = "Chap"
	case "machinecertificate":
		authMethod = "MachineCertificate"
	case "eap":
		authMethod = "Eap"
	}

	appendTunnelLog(logPath, "Starting %s tunnel (%s -> %s)", strings.ToUpper(cfg.Proto), connName, cfg.Server)

	// Recreate AllUserConnection cleanly under SYSTEM
	var ps strings.Builder
	fmt.Fprintf(&ps, "Remove-VpnConnection -Name %s -AllUserConnection -Force -ErrorAction SilentlyContinue; ", psQuote(connName))
	fmt.Fprintf(&ps, "Add-VpnConnection -Name %s -ServerAddress %s -TunnelType %s -AllUserConnection -Force -RememberCredential:$false",
		psQuote(connName), psQuote(cfg.Server), tunnelType)
	if cfg.Proto == "l2tp" && cfg.PreSharedKey != "" {
		fmt.Fprintf(&ps, " -L2tpPsk %s", psQuote(cfg.PreSharedKey))
	}
	fmt.Fprintf(&ps, " -AuthenticationMethod %s", authMethod)
	if cfg.SplitTunneling {
		ps.WriteString(" -SplitTunneling:$true")
	}
	if len(cfg.DNS) > 0 {
		fmt.Fprintf(&ps, "; Set-DnsClientServerAddress -InterfaceAlias %s -ServerAddresses (%s) -ErrorAction SilentlyContinue",
			psQuote(connName), joinPSQuotes(cfg.DNS))
	}
	for _, r := range cfg.Routes {
		fmt.Fprintf(&ps, "; Add-VpnConnectionRoute -ConnectionName %s -DestinationPrefix %s -AllUserConnection -ErrorAction SilentlyContinue",
			psQuote(connName), psQuote(r.String()))
	}

	if out, err := runHiddenPowerShell(ps.String()); err != nil {
		appendTunnelLog(logPath, "Add-VpnConnection failed: %v (%s)", err, out)
		return nil, fmt.Errorf("Windows VPN bağlantısı oluşturulamadı: %s", out)
	}

	// Dial via rasdial.exe
	dialArgs := []string{connName}
	if cfg.Auth != "machinecertificate" {
		dialArgs = append(dialArgs, user, pass)
	}
	out, err := runHiddenCmd("rasdial.exe", dialArgs...)
	appendTunnelLog(logPath, "rasdial output: %s", out)
	if err != nil {
		_, _ = runHiddenPowerShell(fmt.Sprintf("Remove-VpnConnection -Name %s -AllUserConnection -Force -ErrorAction SilentlyContinue", psQuote(connName)))
		return nil, fmt.Errorf("VPN bağlantısı başarısız: %s", out)
	}

	t := &RASTunnel{
		name:      name,
		connName:  connName,
		cfg:       cfg,
		startedAt: time.Now(),
		logPath:   logPath,
		running:   true,
		stopCh:    make(chan struct{}),
	}
	t.pollStats()
	go t.monitor()
	return t, nil
}

func joinPSQuotes(items []string) string {
	quoted := make([]string, len(items))
	for i, s := range items {
		quoted[i] = psQuote(s)
	}
	return strings.Join(quoted, ",")
}

func (t *RASTunnel) TunnelName() string     { return t.name }
func (t *RASTunnel) Proto() string          { return t.cfg.Proto }
func (t *RASTunnel) StartedTime() time.Time { return t.startedAt }

func (t *RASTunnel) IsRunning() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.running
}

func (t *RASTunnel) Reach() []netip.Prefix {
	return t.cfg.Routes
}

func (t *RASTunnel) Stop() error {
	t.stopOnce.Do(func() {
		close(t.stopCh)
		_, _ = runHiddenCmd("rasdial.exe", t.connName, "/DISCONNECT")
		_, _ = runHiddenPowerShell(fmt.Sprintf("Remove-VpnConnection -Name %s -AllUserConnection -Force -ErrorAction SilentlyContinue", psQuote(t.connName)))
		appendTunnelLog(t.logPath, "Disconnected and cleaned up %s", t.connName)
		t.mu.Lock()
		t.running = false
		t.mu.Unlock()
	})
	return nil
}

func (t *RASTunnel) Status() StatusInfo {
	t.mu.Lock()
	defer t.mu.Unlock()
	routes := make([]string, 0, len(t.cfg.Routes))
	for _, r := range t.cfg.Routes {
		routes = append(routes, r.String())
	}
	if len(routes) == 0 && !t.cfg.SplitTunneling {
		routes = []string{"0.0.0.0/0"}
	}
	return StatusInfo{
		Active:      t.running,
		TunnelName:  t.name,
		Addresses:   append([]string(nil), t.addresses...),
		Endpoints:   []string{t.cfg.Server},
		AllowedIPs:  routes,
		Transport:   strings.ToUpper(t.cfg.Proto),
		ConnectedAt: t.startedAt.Unix(),
		RxBytes:     t.rxBytes,
		TxBytes:     t.txBytes,
		Proto:       t.cfg.Proto,
	}
}

func (t *RASTunnel) pollStats() {
	script := fmt.Sprintf(`
$v = Get-VpnConnection -Name %s -AllUserConnection -ErrorAction SilentlyContinue;
if (-not $v -or $v.ConnectionStatus -ne 'Connected') { '{"connected":false}'; exit 0 }
$ips = @(Get-NetIPAddress -InterfaceAlias %s -AddressFamily IPv4 -ErrorAction SilentlyContinue | ForEach-Object { $_.IPAddress });
$st = Get-NetAdapterStatistics -Name %s -ErrorAction SilentlyContinue;
@{
  connected = $true;
  ips = $ips;
  rx = if ($st) { [uint64]$st.ReceivedBytes } else { 0 };
  tx = if ($st) { [uint64]$st.SentBytes } else { 0 };
} | ConvertTo-Json -Compress
`, psQuote(t.connName), psQuote(t.connName), psQuote(t.connName))

	out, err := runHiddenPowerShell(script)
	if err != nil || out == "" {
		return
	}
	var res struct {
		Connected bool     `json:"connected"`
		IPs       []string `json:"ips"`
		Rx        uint64   `json:"rx"`
		Tx        uint64   `json:"tx"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		log.Printf("[RAS %s] stat json parse warning: %v", t.name, err)
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !res.Connected {
		t.running = false
		return
	}
	if len(res.IPs) > 0 {
		t.addresses = res.IPs
	}
	t.rxBytes = res.Rx
	t.txBytes = res.Tx
}

func (t *RASTunnel) monitor() {
	ticker := time.NewTicker(4 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-t.stopCh:
			return
		case <-ticker.C:
			t.pollStats()
			if !t.IsRunning() {
				appendTunnelLog(t.logPath, "RAS connection %s dropped", t.connName)
				return
			}
		}
	}
}
