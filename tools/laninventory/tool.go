// Package laninventory discovers usable IPv4 addresses on local networks.
// It is deliberately independent from networkconfig: the two tools share the
// plugin contract, not each other's internal implementation.
package laninventory

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cn-maul/OpenTools/sdk/tool"
)

const version = "1.5.0"

// maxConcurrentDials caps the TCP probes in flight at once. Every host probes
// every port, so without a cap a /20 scan would open thousands of sockets at
// the same time and stall the machine.
const maxConcurrentDials = 256

// dialSlots is shared by the whole run, so the cap holds no matter how many
// hosts are being scanned in parallel.
var dialSlots = make(chan struct{}, maxConcurrentDials)

// thoroughPorts is the fixed probe list: the tool always scans thoroughly so
// the result is comparable between runs.
var thoroughPorts = []int{
	445, 139, 135, 80, 443, 22, 3389, 9100, 631, 62078,
	21, 23, 53, 88, 110, 143, 389, 636, 8080, 8443, 8000, 548, 5000, 5001,
}

// Tool scans an IPv4 subnet and reports online and unused host addresses.
type Tool struct{}

// New returns the LAN inventory tool.
func New() Tool { return Tool{} }

// Definition describes the downloadable LAN scanner.
func (Tool) Definition() tool.Definition {
	return tool.Definition{
		ID:          "network.lan-addresses",
		Name:        "局域网可用 IP",
		Summary:     "扫描局域网在线主机与空闲地址。",
		Description: "自动识别网段，扫描中逐个点亮在线地址。只读，不修改网络配置。",
		Category:    "网络工具",
		Icon:        "svg:M4.5 14.5h3a1 1 0 0 1 1 1v3a1 1 0 0 1-1 1h-3a1 1 0 0 1-1-1v-3a1 1 0 0 1 1-1Z|M16.5 14.5h3a1 1 0 0 1 1 1v3a1 1 0 0 1-1 1h-3a1 1 0 0 1-1-1v-3a1 1 0 0 1 1-1Z|M10.5 4.5h3a1 1 0 0 1 1 1v3a1 1 0 0 1-1 1h-3a1 1 0 0 1-1-1v-3a1 1 0 0 1 1-1Z|M12 9.5v2.7m-6.5 2.3v-2.3h13v2.3",
		Keywords:    []string{"局域网", "LAN", "IP", "网段", "在线主机", "空闲地址", "ARP", "扫描"},
		Version:     version,
		Input: tool.Object(map[string]*tool.Schema{
			"network": tool.String("网段", "留空自动识别当前网卡。").
				WithWidget("", "192.168.1.0/24"),
			"timeout": tool.Number("超时", "单位毫秒。").
				WithDefault(350).
				WithMin(100).
				WithMax(2000).
				WithAdvanced(),
		}),
	}
}

type params struct {
	Network string  `json:"network"`
	Timeout float64 `json:"timeout"`
}

type scanTarget struct {
	Interface string `json:"interface"`
	Address   string `json:"address"`
	Prefix    int    `json:"prefix"`
	CIDR      string `json:"cidr"`
	Network   string `json:"network"`
	Gateway   string `json:"gateway"`
	MAC       string `json:"mac"`
}

type hostResult struct {
	Address     string
	RTT         time.Duration
	Method      string
	MAC         string
	OpenPorts   []int
	Fingerprint deviceFingerprint
}

// Run implements tool.Tool.
func (Tool) Run(ctx context.Context, input tool.Input, env tool.Environment, report tool.Reporter) (tool.Result, error) {
	if runtime.GOOS != "windows" {
		return tool.Result{}, errors.New("局域网可用 IP 工具当前仅支持 Windows")
	}
	var p params
	if err := input.Decode(&p); err != nil {
		return tool.Result{}, err
	}
	if p.Timeout == 0 {
		p.Timeout = 350
	}

	target, err := selectTarget(ctx, strings.TrimSpace(p.Network))
	if err != nil {
		return tool.Result{}, err
	}

	addresses, err := hostAddresses(target)
	if err != nil {
		return tool.Result{}, err
	}
	if len(addresses) > 4094 {
		return tool.Result{}, fmt.Errorf("网段 %s 包含 %d 个可用地址，请缩小到 /20 或更小的 IPv4 网段", target.CIDR, len(addresses))
	}

	tracker := newHostTracker(addresses, target.Address)
	timeout := time.Duration(p.Timeout) * time.Millisecond

	// Publish the empty grid first so the layout is stable from the start,
	// then keep republishing it while hosts are discovered.
	for _, section := range tracker.sections(target, nil, false) {
		report.Section(section)
	}
	tracker.markPublished()

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(streamInterval(len(addresses)))
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-stop:
				return
			case <-ticker.C:
				if !tracker.changed() {
					continue
				}
				hosts := tracker.snapshot()
				for _, section := range tracker.sections(target, hosts, false) {
					report.Section(section)
				}
				tracker.markPublished()
			}
		}
	}()

	hosts := scanHosts(ctx, addresses, neighbors(ctx), timeout, report, tracker.add)
	close(stop)
	wg.Wait()

	report.Log("info", fmt.Sprintf("开始识别 %d 台在线设备的类型", len(hosts)))
	fingerprintHosts(ctx, hosts, timeout)

	sortHosts(hosts)
	local := 0
	for _, host := range hosts {
		if host.Address == strings.TrimSpace(target.Address) {
			local++
		}
	}
	online := len(hosts) - local
	if err := ctx.Err(); err != nil {
		return tool.Result{}, err
	}
	sections := tracker.sections(target, hosts, true)
	for _, section := range sections {
		report.Section(section)
	}
	blocks := make([]tool.Block, 0, 2)
	for _, section := range sections {
		blocks = append(blocks, section.Blocks...)
	}
	return tool.Result{
		Summary: fmt.Sprintf("%s 在线 %d · 本机 %d · 无响应 %d", target.CIDR, online, local, len(addresses)-online-local),
		Blocks:  blocks,
	}, nil
}

// sortHosts orders hosts by numeric address so the grid and the table stay
// in the same order.
func sortHosts(hosts []hostResult) {
	sort.Slice(hosts, func(i, j int) bool {
		left, right := netip.MustParseAddr(hosts[i].Address), netip.MustParseAddr(hosts[j].Address)
		return left.Less(right)
	})
}

func portsLabel(ports []int) string {
	if len(ports) == 0 {
		return "—"
	}
	out := make([]string, 0, len(ports))
	for _, port := range ports {
		out = append(out, fmt.Sprint(port))
	}
	return strings.Join(out, ", ")
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func selectTarget(ctx context.Context, raw string) (scanTarget, error) {
	state, err := readWindowsNetwork(ctx)
	if err != nil {
		return scanTarget{}, err
	}
	if strings.TrimSpace(raw) != "" {
		prefix, err := netip.ParsePrefix(strings.TrimSpace(raw))
		if err != nil || !prefix.Addr().Is4() {
			return scanTarget{}, fmt.Errorf("扫描范围 %q 不是有效的 IPv4 CIDR，例如 192.168.1.0/24", raw)
		}
		prefix = prefix.Masked()
		best := state.Primary
		localAddress := ""
		for _, item := range state.Adapters {
			for _, address := range item.IPv4 {
				addr, parseErr := netip.ParseAddr(address.Address)
				if parseErr != nil || !addr.Is4() || !prefix.Contains(addr) {
					continue
				}
				best = item
				localAddress = addr.String()
			}
		}
		return scanTarget{
			Interface: fallback(best.Name, "手动指定"),
			Address:   localAddress,
			Prefix:    prefix.Bits(),
			CIDR:      prefix.String(),
			Network:   prefix.Masked().Addr().String(),
			Gateway:   first(best.Gateways),
			MAC:       best.MACAddress,
		}, nil
	}
	if state.Primary.Name == "" || len(state.Primary.IPv4) == 0 {
		return scanTarget{}, errors.New("未找到正在联网的物理网卡，请手动填写扫描范围")
	}
	address, err := netip.ParseAddr(firstAddress(state.Primary.IPv4))
	if err != nil || !address.Is4() {
		return scanTarget{}, errors.New("主网卡没有有效的 IPv4 地址")
	}
	prefix, err := netip.ParsePrefix(fmt.Sprintf("%s/%d", address, state.Primary.PrefixLength))
	if err != nil {
		return scanTarget{}, err
	}
	prefix = prefix.Masked()
	return scanTarget{
		Interface: state.Primary.Name,
		Address:   address.String(),
		Prefix:    prefix.Bits(),
		CIDR:      prefix.String(),
		Network:   prefix.Addr().String(),
		Gateway:   first(state.Primary.Gateways),
		MAC:       state.Primary.MACAddress,
	}, nil
}

func hostAddresses(target scanTarget) ([]netip.Addr, error) {
	prefix, err := netip.ParsePrefix(target.CIDR)
	if err != nil {
		return nil, err
	}
	if prefix.Bits() < 20 {
		return nil, fmt.Errorf("为避免扫描过多地址，扫描范围不能大于 /20（当前 %s）", target.CIDR)
	}
	if prefix.Bits() > 30 {
		return nil, fmt.Errorf("扫描范围 %s 不包含可用的主机地址，请使用 /30 或更大的 IPv4 网段", target.CIDR)
	}
	total := 1 << (32 - prefix.Bits())
	out := make([]netip.Addr, 0, max(0, total-2))
	for address := prefix.Masked().Addr().Next(); prefix.Contains(address) && address != prefix.Masked().Addr().Prev(); address = address.Next() {
		// The network and broadcast addresses are not usable hosts.
		if address == prefix.Masked().Addr() || address == lastAddr(prefix) {
			continue
		}
		out = append(out, address)
	}
	return out, nil
}

func lastAddr(prefix netip.Prefix) netip.Addr {
	bits := 32 - prefix.Bits()
	value := prefix.Masked().Addr().As4()
	number := uint32(value[0])<<24 | uint32(value[1])<<16 | uint32(value[2])<<8 | uint32(value[3])
	number |= (1 << bits) - 1
	return netip.AddrFrom4([4]byte{byte(number >> 24), byte(number >> 16), byte(number >> 8), byte(number)})
}

func (Tool) scanWorkers(addressCount int) int {
	return min(64, max(16, addressCount/8))
}

// scanHosts probes every address and reports each discovery through
// onFound, so the result view can update while the scan is still running.
func scanHosts(
	ctx context.Context,
	addresses []netip.Addr,
	arp map[string]string,
	timeout time.Duration,
	report tool.Reporter,
	onFound func(hostResult),
) []hostResult {
	ports := thoroughPorts
	workers := Tool{}.scanWorkers(len(addresses))
	queue := make(chan netip.Addr)
	results := make(chan hostResult)
	var total atomic.Int64
	total.Store(int64(len(addresses)))
	var done atomic.Int64
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for address := range queue {
				if ctx.Err() != nil {
					continue
				}
				if mac, ok := arp[address.String()]; ok {
					host := hostResult{Address: address.String(), Method: "ARP 邻居", MAC: mac}
					// ARP 命中的设备同样要探测端口，否则指纹识别缺少依据。
					if probed, ok := probeHost(ctx, address, ports, timeout); ok {
						probed.MAC = mac
						probed.Method = "ARP 邻居"
						host = probed
					}
					results <- host
					onFound(host)
					done.Add(1)
					report.Progress(done.Load(), total.Load())
					continue
				}
				if host, ok := probeHost(ctx, address, ports, timeout); ok {
					results <- host
					onFound(host)
				}
				done.Add(1)
				report.Progress(done.Load(), total.Load())
			}
		}()
	}
	go func() {
		defer close(queue)
		for _, address := range addresses {
			select {
			case <-ctx.Done():
				return
			case queue <- address:
			}
		}
	}()
	go func() {
		wg.Wait()
		close(results)
	}()
	hosts := make([]hostResult, 0)
	for host := range results {
		hosts = append(hosts, host)
	}
	return hosts
}

func probeHost(ctx context.Context, address netip.Addr, ports []int, timeout time.Duration) (hostResult, bool) {
	type probe struct {
		port     int
		duration time.Duration
	}
	probes := make(chan probe, len(ports))
	open := make(chan int, len(ports))
	var wg sync.WaitGroup
	for _, port := range ports {
		wg.Add(1)
		go func(port int) {
			defer wg.Done()
			// One global budget keeps a large subnet from opening thousands of
			// sockets at once; a canceled run stops waiting for a slot.
			select {
			case dialSlots <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-dialSlots }()
			start := time.Now()
			dialer := net.Dialer{Timeout: timeout}
			conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(address.String(), fmt.Sprint(port)))
			if err != nil {
				return
			}
			_ = conn.Close()
			open <- port
			probes <- probe{port: port, duration: time.Since(start)}
		}(port)
	}
	wg.Wait()
	close(probes)
	close(open)
	openPorts := make([]int, 0, len(open))
	for port := range open {
		openPorts = append(openPorts, port)
	}
	sort.Ints(openPorts)
	best := probe{}
	for item := range probes {
		if best.port == 0 || item.duration < best.duration {
			best = item
		}
	}
	if best.port == 0 {
		return hostResult{}, false
	}
	return hostResult{
		Address:   address.String(),
		RTT:       best.duration,
		Method:    fmt.Sprintf("TCP %d", best.port),
		OpenPorts: openPorts,
	}, true
}

func formatRTT(value time.Duration) string {
	if value <= 0 {
		return "未测量"
	}
	return fmt.Sprintf("%.0f ms", float64(value.Microseconds())/1000)
}

func first(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

func firstAddress(values []ipAddress) string {
	if len(values) == 0 {
		return ""
	}
	return values[0].Address
}

func fallback(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}
