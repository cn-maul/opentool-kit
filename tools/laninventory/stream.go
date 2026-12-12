package laninventory

import (
	"fmt"
	"net/netip"
	"sync"
	"time"

	"github.com/cn-maul/OpenTools/sdk/tool"
)

// hostTracker keeps the scan state that the streamed sections are built
// from. Discovered hosts are added as they are found so the address grid can
// light up while the scan is still running.
type hostTracker struct {
	mu        sync.Mutex
	addresses []netip.Addr
	local     string
	hosts     map[string]hostResult
	revision  int
	published int
}

func newHostTracker(addresses []netip.Addr, local string) *hostTracker {
	return &hostTracker{addresses: addresses, local: local, hosts: map[string]hostResult{}}
}

// add records one discovered host and marks the streamed view dirty.
func (t *hostTracker) add(host hostResult) {
	t.mu.Lock()
	t.hosts[host.Address] = host
	t.revision++
	t.mu.Unlock()
}

// changed reports whether new hosts arrived since the last publication.
func (t *hostTracker) changed() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.revision != t.published
}

// snapshot returns the known hosts sorted by address.
func (t *hostTracker) snapshot() []hostResult {
	t.mu.Lock()
	defer t.mu.Unlock()
	hosts := make([]hostResult, 0, len(t.hosts))
	for _, host := range t.hosts {
		hosts = append(hosts, host)
	}
	sortHosts(hosts)
	return hosts
}

// markPublished records that the current revision was streamed.
func (t *hostTracker) markPublished() {
	t.mu.Lock()
	t.published = t.revision
	t.mu.Unlock()
}

// sections builds the two result sections: the address grid and the device
// table. The grid keeps one cell per address so the layout never shifts
// while cells change colour.
func (t *hostTracker) sections(target scanTarget, hosts []hostResult, ready bool) []tool.Section {
	state := tool.SectionRunning
	if ready {
		state = tool.SectionReady
	}
	return []tool.Section{
		{
			ID:    "map",
			Title: "地址分布",
			State: state,
			Blocks: []tool.Block{{
				Kind: tool.BlockGrid,
				Data: map[string]any{
					"cells":  t.gridCells(target, hosts),
					"legend": gridLegend(),
				},
			}},
		},
		{
			ID:    "devices",
			Title: "在线设备",
			State: state,
			Blocks: []tool.Block{{
				Kind:    tool.BlockTable,
				Columns: []string{"地址", "设备", "厂商", "延迟", "端口"},
				Rows:    deviceRows(hosts, t.local),
			}},
		},
	}
}

// gridCells renders one cell per address: idle cells stay muted, discovered
// hosts turn green and the local address turns amber.
func (t *hostTracker) gridCells(target scanTarget, hosts []hostResult) []tool.StatusCell {
	known := make(map[string]hostResult, len(hosts))
	for _, host := range hosts {
		known[host.Address] = host
	}
	cells := make([]tool.StatusCell, 0, len(t.addresses))
	for _, address := range t.addresses {
		key := address.String()
		if key == target.Address {
			cells = append(cells, tool.StatusCell{Label: key, Tone: tool.ToneWarning, Detail: "本机"})
			continue
		}
		host, ok := known[key]
		if !ok {
			cells = append(cells, tool.StatusCell{Label: key, Detail: "无响应"})
			continue
		}
		cells = append(cells, tool.StatusCell{
			Label:  key,
			Tone:   tool.ToneSuccess,
			Detail: hostDetail(host),
		})
	}
	return cells
}

// gridLegend keeps the legend to the three colours the grid can show.
func gridLegend() []tool.StatusLegendItem {
	return []tool.StatusLegendItem{
		{Label: "在线", Tone: tool.ToneSuccess},
		{Label: "本机", Tone: tool.ToneWarning},
		{Label: "无响应"},
	}
}

// deviceRows renders the online device table.
func deviceRows(hosts []hostResult, local string) [][]string {
	rows := make([][]string, 0, len(hosts))
	for _, host := range hosts {
		fp := host.Fingerprint
		device := fp.OSGuess
		switch {
		case host.Address == local:
			device = "本机"
		case device == "":
			device = "未知设备"
		}
		rows = append(rows, []string{
			host.Address,
			device,
			firstNonEmpty(fp.Vendor, "—"),
			formatRTT(host.RTT),
			portsLabel(host.OpenPorts),
		})
	}
	return rows
}

// hostDetail is the short tooltip text of one discovered address.
func hostDetail(host hostResult) string {
	device := host.Fingerprint.OSGuess
	if device == "" {
		device = "在线设备"
	}
	return fmt.Sprintf("%s，%s", device, formatRTT(host.RTT))
}

// streamInterval keeps the update rate reasonable: a large subnet would
// otherwise resend a long cell list several times per second.
func streamInterval(addressCount int) time.Duration {
	switch {
	case addressCount > 2048:
		return 2 * time.Second
	case addressCount > 1024:
		return time.Second
	default:
		return 150 * time.Millisecond
	}
}
