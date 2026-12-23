package firewall

import (
	"net/netip"
	"testing"
)

func TestRenderBans(t *testing.T) {
	got := renderBans([]netip.Addr{netip.MustParseAddr("203.0.113.5"), netip.MustParseAddr("2001:db8::1")}, 3600)
	want := `add element inet vpanel_ban ban4 { 203.0.113.5 }
delete element inet vpanel_ban ban4 { 203.0.113.5 }
add element inet vpanel_ban ban4 { 203.0.113.5 timeout 3600s }
add element inet vpanel_ban ban6 { 2001:db8::1 }
delete element inet vpanel_ban ban6 { 2001:db8::1 }
add element inet vpanel_ban ban6 { 2001:db8::1 timeout 3600s }
`
	if got != want {
		t.Errorf("got:\n%s", got)
	}
}
