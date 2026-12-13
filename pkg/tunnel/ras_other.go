//go:build !windows

package tunnel

import (
	"fmt"
	"net/netip"
	"time"
)

// RASTunnel is not supported outside Windows.
type RASTunnel struct{}

func StartRAS(name, configData, username, password string) (*RASTunnel, error) {
	return nil, fmt.Errorf("L2TP/IKEv2 profilleri şu an yalnızca Windows üzerinde desteklenmektedir")
}

func (t *RASTunnel) TunnelName() string     { return "" }
func (t *RASTunnel) Proto() string          { return "ipsec" }
func (t *RASTunnel) IsRunning() bool        { return false }
func (t *RASTunnel) Stop() error            { return nil }
func (t *RASTunnel) Status() StatusInfo     { return StatusInfo{} }
func (t *RASTunnel) Reach() []netip.Prefix  { return nil }
func (t *RASTunnel) StartedTime() time.Time { return time.Time{} }
