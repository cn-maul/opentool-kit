package systemconfig

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/cn-maul/OpenTools/sdk/tool"
)

const version = "1.8.0"

// Tool reports hardware, operating system, network and security state.
type Tool struct{}

// New returns the system inventory tool.
func New() Tool { return Tool{} }

// Definition implements tool.Tool.
func (Tool) Definition() tool.Definition {
	return tool.Definition{
		ID:          "system.inventory",
		Name:        "系统配置",
		Summary:     "读取本机硬件、系统、磁盘、网络与安全状态。",
		Description: "只读采集，不修改任何设置。",
		Category:    "系统工具",
		Icon:        "svg:M5.5 4.5h13a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2h-13a2 2 0 0 1-2-2v-8a2 2 0 0 1 2-2Z|M8 20h8M12 16.5V20M7 8h4m-4 3h7",
		Keywords:    []string{"系统", "配置", "硬件", "电脑", "CPU", "内存", "显卡", "磁盘", "主板", "BIOS", "安全"},
		Version:     version,
		// The report is ten sections of dense values, so a tab strip keeps
		// one group on screen instead of one long scroll.
		Layout: "tabs",
		Input:  tool.Object(map[string]*tool.Schema{}),
	}
}

// Run implements tool.Tool.
func (Tool) Run(ctx context.Context, input tool.Input, env tool.Environment, report tool.Reporter) (tool.Result, error) {
	state, err := collect(ctx, report)
	if err != nil {
		return tool.Result{}, err
	}
	state.Profile = "full"
	if err := ctx.Err(); err != nil {
		return tool.Result{}, err
	}

	sections := inventorySections(state)
	blocks := make([]tool.Block, 0, len(sections)+2)
	for _, section := range sections {
		report.Section(section)
		blocks = append(blocks, section.Blocks...)
	}
	for _, warning := range resultWarnings(state) {
		report.Section(tool.Section{
			ID:     sectionWarning,
			Title:  "注意",
			State:  tool.SectionReady,
			Blocks: []tool.Block{{Kind: tool.BlockNotice, Tone: tool.ToneWarning, Text: warning}},
		})
	}
	return tool.Result{
		Summary: inventorySummary(state),
		Blocks:  blocks,
	}, nil
}

const (
	sectionOverview  = "overview"
	sectionBoard     = "board"
	sectionProcessor = "processor"
	sectionMemory    = "memory"
	sectionGraphics  = "graphics"
	sectionDisk      = "disk"
	sectionOS        = "os"
	sectionNetwork   = "network"
	sectionPower     = "power"
	sectionSecurity  = "security"
	sectionWarning   = "warning"
)

// sectionTitles maps a section id to its title.
var sectionTitles = map[string]string{
	sectionOverview:  "总览",
	sectionBoard:     "主板与 BIOS",
	sectionProcessor: "处理器",
	sectionMemory:    "内存",
	sectionGraphics:  "显卡",
	sectionDisk:      "硬盘",
	sectionOS:        "系统",
	sectionNetwork:   "网络",
	sectionPower:     "电池与电源",
	sectionSecurity:  "安全",
	sectionWarning:   "注意",
}

func sectionTitle(id string) string {
	return sectionTitles[id]
}

// inventorySectionIDs lists the sections in the order they are shown.
func inventorySectionIDs() []string {
	return []string{
		sectionOverview, sectionBoard, sectionProcessor, sectionMemory,
		sectionGraphics, sectionDisk, sectionOS, sectionNetwork,
		sectionPower, sectionSecurity,
	}
}

// inventorySections builds one ready section per group of facts.
func inventorySections(state snapshot) []tool.Section {
	sections := make([]tool.Section, 0, len(inventorySectionIDs()))
	for _, id := range inventorySectionIDs() {
		section, ok := buildSection(state, id)
		if !ok {
			continue
		}
		sections = append(sections, section)
	}
	return sections
}

// buildSection renders one result section from the collected snapshot.
func buildSection(state snapshot, id string) (tool.Section, bool) {
	title := sectionTitle(id)
	if title == "" {
		return tool.Section{}, false
	}
	var blocks []tool.Block
	switch id {
	case sectionOverview:
		blocks = overviewBlocks(state)
	case sectionBoard:
		blocks = boardBlocks(state)
	case sectionProcessor:
		blocks = processorBlocks(state)
	case sectionMemory:
		blocks = memoryBlocks(state)
	case sectionGraphics:
		blocks = graphicsBlocks(state)
	case sectionDisk:
		blocks = diskBlocks(state)
	case sectionOS:
		blocks = osBlocks(state)
	case sectionNetwork:
		blocks = networkBlocks(state)
	case sectionPower:
		blocks = powerBlocks(state)
	case sectionSecurity:
		blocks = securityBlocks(state)
	}
	if len(blocks) == 0 {
		return tool.Section{}, false
	}
	return tool.Section{
		ID:     id,
		Title:  title,
		State:  tool.SectionReady,
		Blocks: blocks,
	}, true
}

// inventorySummary is a noun phrase, not a sentence.
func inventorySummary(state snapshot) string {
	parts := make([]string, 0, 6)
	if name := fallback(state.Computer.Model, state.Computer.Name); name != "" {
		parts = append(parts, name)
	}
	if caption := state.OS.Caption; caption != "" {
		parts = append(parts, caption)
	}
	if name := state.CPU.Name; name != "" {
		parts = append(parts, name)
	}
	if summary := memorySummary(state.Memory); summary != "" {
		parts = append(parts, summary)
	}
	if summary := graphicsSummary(state.Graphics); summary != "" {
		parts = append(parts, summary)
	}
	if summary := diskSummary(state.Disks); summary != "" {
		parts = append(parts, summary)
	}
	return strings.Join(parts, " · ")
}

// overviewBlocks shows the hardware profile of the machine: a row of
// headline cards first, the details in a dense grid.
func overviewBlocks(state snapshot) []tool.Block {
	tiles := make([]tool.Fact, 0, 6)
	addTile := func(fact tool.Fact) {
		if strings.TrimSpace(fact.Value) == "" {
			return
		}
		tiles = append(tiles, fact)
	}
	addTile(tool.Fact{
		Label:  "处理器",
		Value:  cpuTile(state.CPU),
		Detail: state.CPU.Name,
	})
	addTile(tool.Fact{
		Label:  "内存",
		Value:  memoryTile(state.Memory),
		Detail: memoryTileDetail(state.Memory),
	})
	addTile(tool.Fact{
		Label:  "显卡",
		Value:  graphicsTile(state.Graphics),
		Detail: graphicsTileDetail(state.Graphics),
	})
	addTile(tool.Fact{
		Label:  "磁盘",
		Value:  diskTile(state.Disks),
		Detail: diskTileDetail(state.Disks),
	})
	if state.Battery.Present {
		addTile(tool.Fact{
			Label:  "电池",
			Value:  batteryTile(state.Battery),
			Detail: fallback(state.Battery.PowerSource, ""),
			Meter: &tool.FactMeter{
				Value: float64(state.Battery.ChargePercent),
				Max:   100,
				Tone:  batteryTone(state.Battery.ChargePercent),
			},
		})
	}
	uptime := time.Duration(state.OS.UptimeSeconds) * time.Second
	addTile(tool.Fact{
		Label:  "开机时长",
		Value:  uptimeTile(uptime),
		Detail: formatDate(state.OS.LastBoot),
	})
	// The overview stays a glanceable dashboard: headline cards and usage
	// bars only. Every single value lives in the section that owns it, so
	// nothing is repeated here.
	meters := usageMeters(state)
	if len(tiles) == 0 && len(meters) == 0 {
		return nil
	}
	blocks := make([]tool.Block, 0, 2)
	if len(tiles) > 0 {
		blocks = append(blocks, tileBlock("", tiles))
	}
	if len(meters) > 0 {
		blocks = append(blocks, tool.Block{
			Kind:  tool.BlockMeter,
			Title: "资源占用",
			Data:  map[string]any{"items": meters},
		})
	}
	return blocks
}

// usageMeters turns memory and volume usage into bars, so the overview reads
// as a dashboard instead of a list of numbers.
func usageMeters(state snapshot) []tool.MeterItem {
	items := make([]tool.MeterItem, 0, len(state.Volumes)+1)
	if info := state.Memory; info.TotalBytes > 0 {
		used := info.TotalBytes - info.AvailableBytes
		if used < 0 {
			used = 0
		}
		percent := float64(used) * 100 / float64(info.TotalBytes)
		items = append(items, tool.MeterItem{
			Label:  "内存占用",
			Value:  math.Round(percent*10) / 10,
			Max:    100,
			Detail: fmt.Sprintf("已用 %s / 共 %s", formatBytes(used), formatBytes(info.TotalBytes)),
			Tone:   percentTone(percent),
		})
	}
	for _, volume := range state.Volumes {
		used := volume.TotalBytes - volume.FreeBytes
		if used < 0 {
			used = 0
		}
		percent := float64(0)
		if volume.TotalBytes > 0 {
			percent = float64(used) * 100 / float64(volume.TotalBytes)
		}
		label := fallback(volume.DriveLetter, "?")
		if volume.Label != "" {
			label += " " + volume.Label
		}
		items = append(items, tool.MeterItem{
			Label: label,
			Value: math.Round(percent*10) / 10,
			Max:   100,
			Detail: fmt.Sprintf("已用 %s / 共 %s · 剩余 %s · %s",
				formatBytes(used), formatBytes(volume.TotalBytes),
				formatBytes(volume.FreeBytes), fallback(volume.FileSystem, "未知")),
			Tone: percentTone(percent),
		})
	}
	return items
}

// boardBlocks shows the board and the firmware.
func boardBlocks(state snapshot) []tool.Block {
	board := state.Board
	firmware := state.Firmware
	facts := []tool.Fact{
		{Label: "制造商", Value: fallback(board.Manufacturer, "未知"), Group: "主板"},
		{Label: "型号", Value: fallback(board.Product, "未知"), Group: "主板"},
		{Label: "版本", Value: fallback(board.Version, "未知"), Group: "主板"},
		{Label: "序列号", Value: fallback(board.SerialNumber, "未知"), Group: "主板"},
		{Label: "厂商", Value: fallback(firmware.Vendor, "未知"), Group: "BIOS"},
		{Label: "版本", Value: fallback(firmware.Version, "未知"), Group: "BIOS"},
		{Label: "发布日期", Value: fallback(formatDate(firmware.ReleaseDate), "未知"), Group: "BIOS"},
		{Label: "启动模式", Value: fallback(firmware.BootMode, "未知"), Group: "BIOS"},
		{Label: "序列号", Value: fallback(firmware.SerialNumber, "未知"), Group: "BIOS"},
	}
	return []tool.Block{listBlock("", facts)}
}

// processorBlocks describes the CPU without a live load meter.
func processorBlocks(state snapshot) []tool.Block {
	cpu := state.CPU
	facts := []tool.Fact{
		{Label: "名称", Value: fallback(cpu.Name, "未知")},
		{Label: "制造商", Value: fallback(cpu.Manufacturer, "未知")},
		{Label: "物理核心", Value: countLabel(cpu.Cores, "核")},
		{Label: "逻辑线程", Value: countLabel(cpu.LogicalProcessors, "线程")},
		{Label: "架构", Value: fallback(cpu.Architecture, "未知")},
		{Label: "最高频率", Value: fallback(formatMHz(cpu.MaxClockMHz), "未知")},
	}
	if cpu.Socket != "" {
		facts = append(facts, tool.Fact{Label: "插槽", Value: cpu.Socket})
	}
	if cpu.L2CacheKB > 0 || cpu.L3CacheKB > 0 {
		facts = append(facts, tool.Fact{Label: "缓存", Value: cacheLabel(cpu.L2CacheKB, cpu.L3CacheKB)})
	}
	if cpu.VoltageTenths > 0 {
		facts = append(facts, tool.Fact{
			Label: "额定电压",
			Value: fmt.Sprintf("%.2f V", float64(cpu.VoltageTenths)/10),
		})
	}
	if cpu.Virtualization != "" {
		facts = append(facts, tool.Fact{Label: "固件虚拟化", Value: cpu.Virtualization, Tone: stateTone(cpu.Virtualization)})
	}
	return []tool.Block{listBlock("", facts)}
}

// memoryBlocks shows the totals as a list and every module as a table row, so
// the modules read as a parts list instead of a wall of repeated labels.
func memoryBlocks(state snapshot) []tool.Block {
	info := state.Memory
	if info.TotalBytes <= 0 && len(info.Modules) == 0 {
		return nil
	}
	used := info.TotalBytes - info.AvailableBytes
	if used < 0 {
		used = 0
	}
	percent := float64(0)
	if info.TotalBytes > 0 {
		percent = float64(used) * 100 / float64(info.TotalBytes)
	}
	// The plain list renders only a label and a value, so the usage detail
	// travels inside the value instead of a caption and a bar.
	facts := []tool.Fact{{
		Label: "内存占用",
		Value: fmt.Sprintf("%.0f%% · 已用 %s / 共 %s", percent, formatBytes(used), formatBytes(info.TotalBytes)),
	}}
	facts = append(facts,
		tool.Fact{Label: "总容量", Value: formatBytes(info.TotalBytes)},
		tool.Fact{Label: "可用", Value: formatBytes(info.AvailableBytes)},
	)
	if info.SlotsTotal > 0 || info.SlotsUsed > 0 {
		facts = append(facts, tool.Fact{
			Label: "插槽",
			Value: fmt.Sprintf("已占用 %d / 共 %d", info.SlotsUsed, info.SlotsTotal),
		})
	}
	if info.Type != "" {
		facts = append(facts, tool.Fact{Label: "类型", Value: info.Type})
	}
	if info.SpeedMHz > 0 {
		facts = append(facts, tool.Fact{Label: "频率", Value: mhzLabel(info.SpeedMHz)})
	}
	blocks := []tool.Block{listBlock("", facts)}
	if len(info.Modules) == 0 {
		return blocks
	}
	rows := make([][]string, 0, len(info.Modules))
	for _, module := range info.Modules {
		rows = append(rows, []string{
			fallback(module.Slot, "未知插槽"),
			formatBytes(module.Capacity),
			fallback(module.Type, "未知"),
			mhzLabel(module.SpeedMHz),
			mhzLabel(module.ConfiguredMHz),
			fallback(module.Manufacturer, "未知"),
			fallback(module.PartNumber, "未知"),
			fallback(module.FormFactor, "未知"),
		})
	}
	blocks = append(blocks, tableBlock("内存条", []string{
		"插槽", "容量", "类型", "标称频率", "实际频率", "厂商", "料号", "外形",
	}, rows))
	return blocks
}

// graphicsBlocks lists every display adapter as one table row.
func graphicsBlocks(state snapshot) []tool.Block {
	if len(state.Graphics) == 0 {
		return nil
	}
	rows := make([][]string, 0, len(state.Graphics))
	for _, item := range sortGraphics(state.Graphics) {
		rows = append(rows, []string{
			fallback(item.Name, "未知显卡"),
			fallback(item.Kind, "显示适配器"),
			fallback(item.Vendor, "未知"),
			graphicsMemory(item),
			fallback(item.DriverVersion, "未知"),
			fallback(formatDate(item.DriverDate), "未知"),
			fallback(item.Status, "未知"),
			fallback(item.Resolution, "未提供"),
		})
	}
	return []tool.Block{tableBlock("显示适配器", []string{
		"显卡", "类型", "厂商", "显存", "驱动版本", "驱动日期", "状态", "分辨率",
	}, rows)}
}

// diskBlocks shows the physical disks and the volume usage.
func diskBlocks(state snapshot) []tool.Block {
	if len(state.Disks) == 0 && len(state.Volumes) == 0 {
		return nil
	}
	blocks := make([]tool.Block, 0, 3)

	ssd, hdd := 0, 0
	total := int64(0)
	for _, disk := range state.Disks {
		total += disk.SizeBytes
		switch {
		case strings.Contains(disk.MediaType, "固态"):
			ssd++
		case strings.Contains(disk.MediaType, "机械"):
			hdd++
		}
	}
	overview := []tool.Fact{
		{Label: "磁盘数量", Value: fmt.Sprintf("%d 块", len(state.Disks))},
	}
	if ssd > 0 || hdd > 0 {
		overview = append(overview, tool.Fact{
			Label: "介质类型",
			Value: fmt.Sprintf("固态 %d · 机械 %d", ssd, hdd),
		})
	}
	if total > 0 {
		overview = append(overview, tool.Fact{Label: "物理总容量", Value: formatBytes(total)})
	}
	blocks = append(blocks, listBlock("概况", overview))

	if len(state.Volumes) > 0 {
		rows := make([][]string, 0, len(state.Volumes))
		for _, volume := range state.Volumes {
			used := volume.TotalBytes - volume.FreeBytes
			if used < 0 {
				used = 0
			}
			percent := float64(0)
			if volume.TotalBytes > 0 {
				percent = float64(used) * 100 / float64(volume.TotalBytes)
			}
			rows = append(rows, []string{
				fallback(volume.DriveLetter, "?"),
				fallback(volume.Label, "—"),
				fallback(volume.FileSystem, "未知"),
				formatBytes(volume.TotalBytes),
				formatBytes(used),
				formatBytes(volume.FreeBytes),
				fmt.Sprintf("%.0f%%", percent),
			})
		}
		blocks = append(blocks, tableBlock("卷", []string{
			"盘符", "卷标", "文件系统", "总容量", "已用", "剩余", "占用",
		}, rows))
	}
	if len(state.Disks) > 0 {
		rows := make([][]string, 0, len(state.Disks))
		for _, disk := range state.Disks {
			status := fallback(disk.Health, "未知")
			if disk.Usage != "" {
				status = disk.Usage + " · " + status
			}
			rows = append(rows, []string{
				fallback(disk.Model, "未知磁盘"),
				fallback(disk.MediaType, "未知"),
				formatBytes(disk.SizeBytes),
				fallback(disk.BusType, "未知"),
				fallback(disk.Firmware, "未提供"),
				formatHours(disk.PowerOnHours),
				formatHealth(disk),
				formatTemperature(disk.Temperature),
				status,
			})
		}
		blocks = append(blocks, tableBlock("物理磁盘", []string{
			"磁盘", "类型", "容量", "接口", "固件", "通电时间", "健康度", "温度", "状态",
		}, rows))
	}
	return blocks
}

// osBlocks keeps the system facts and adds the machine identity, so the
// values that used to be repeated in the overview live in one place.
func osBlocks(state snapshot) []tool.Block {
	osInfo := state.OS
	computer := state.Computer
	facts := []tool.Fact{
		{Label: "版本", Value: fallback(osInfo.Caption, "未知"), Group: "系统"},
		{Label: "系统版本", Value: fallback(osInfo.Version, "未知"), Group: "系统"},
		{Label: "Build", Value: fallback(osInfo.Build, "未知"), Group: "系统"},
		{Label: "架构", Value: fallback(osInfo.Architecture, "未知"), Group: "系统"},
		{Label: "安装时间", Value: fallback(formatDate(osInfo.InstallDate), "未知"), Group: "系统"},
		{Label: "上次启动", Value: fallback(formatDate(osInfo.LastBoot), "未知"), Group: "系统"},
		{Label: "已运行", Value: fallback(formatDuration(time.Duration(osInfo.UptimeSeconds)*time.Second), "未知"), Group: "系统"},
		{Label: "时区", Value: fallback(osInfo.TimeZone, "未知"), Group: "系统"},
		{Label: "区域格式", Value: fallback(osInfo.Locale, "未知"), Group: "系统"},
		{Label: "主机名", Value: fallback(computer.Name, "未知"), Group: "设备"},
		{Label: "制造商 / 型号", Value: joinNonEmpty(" / ", computer.Manufacturer, computer.Model), Group: "设备"},
		{Label: "系统类型", Value: fallback(computer.SystemType, "未知"), Group: "设备"},
		{Label: "域 / 工作组", Value: fallback(computer.Domain, "未知"), Group: "设备"},
		{Label: "当前用户", Value: fallback(computer.CurrentUser, "未知"), Group: "设备"},
		{Label: "权限", Value: adminLabel(computer.IsAdmin), Group: "设备"},
	}
	return []tool.Block{listBlock("", facts)}
}

// networkBlocks lists the physical adapters first and the virtual ones after.
// Identity and addressing are two tables, because a wide table of addresses
// is harder to read than two narrow ones.
func networkBlocks(state snapshot) []tool.Block {
	if len(state.Network) == 0 {
		return []tool.Block{listBlock("", []tool.Fact{{Label: "网卡", Value: "未检测到网卡"}})}
	}
	adapters := make([]networkInfo, 0, len(state.Network))
	for _, item := range state.Network {
		if item.Physical {
			adapters = append(adapters, item)
		}
	}
	for _, item := range state.Network {
		if !item.Physical {
			adapters = append(adapters, item)
		}
	}
	identity := make([][]string, 0, len(adapters))
	addresses := make([][]string, 0, len(adapters))
	for _, item := range adapters {
		kind := "虚拟"
		if item.Physical {
			kind = "物理"
		}
		name := fallback(item.Name, "未命名网卡")
		identity = append(identity, []string{
			name,
			fallback(item.Description, "未提供"),
			fallback(item.Type, "网卡"),
			kind,
			fallback(item.Status, "未知"),
			fallback(item.LinkSpeed, "未知"),
			fallback(item.MACAddress, "未提供"),
		})
		addresses = append(addresses, []string{
			name,
			joinList(uniqueStrings(item.IPv4)),
			joinList(uniqueStrings(item.IPv6)),
			joinList(uniqueStrings(item.Gateways)),
			joinList(uniqueStrings(item.DNS)),
		})
	}
	return []tool.Block{
		tableBlock("网卡", []string{"网卡", "描述", "类型", "属性", "状态", "协商速率", "物理地址"}, identity),
		tableBlock("地址", []string{"网卡", "IPv4", "IPv6", "网关", "DNS"}, addresses),
	}
}

// powerBlocks shows the battery level and the power plan as one list.
func powerBlocks(state snapshot) []tool.Block {
	battery := state.Battery
	plan := state.Power
	var facts []tool.Fact
	if battery.Present {
		facts = append(facts, tool.Fact{
			Label: "电池电量",
			Value: fmt.Sprintf("%.0f%% · %s", float64(battery.ChargePercent),
				joinNonEmpty(" · ", fallback(battery.Name, ""), fallback(battery.PowerSource, ""), fallback(battery.Status, ""))),
		})
	}
	facts = append(facts,
		tool.Fact{Label: "电源来源", Value: fallback(battery.PowerSource, "未知")},
		tool.Fact{Label: "电池", Value: fallback(battery.Name, "无电池设备")},
	)
	if battery.DesignVoltage > 0 {
		facts = append(facts, tool.Fact{
			Label: "额定电压",
			Value: fmt.Sprintf("%.2f V", float64(battery.DesignVoltage)/1000),
		})
	}
	if plan.Scheme != "" {
		facts = append(facts, tool.Fact{Label: "电源计划", Value: plan.Scheme})
	}
	if plan.DisplayTimeout >= 0 {
		facts = append(facts, tool.Fact{Label: "关闭屏幕", Value: timeoutLabel(plan.DisplayTimeout)})
	}
	if plan.SleepTimeout >= 0 {
		facts = append(facts, tool.Fact{Label: "进入睡眠", Value: timeoutLabel(plan.SleepTimeout)})
	}
	if len(facts) == 0 {
		return nil
	}
	return []tool.Block{listBlock("", facts)}
}

// securityBlocks shows the security posture of the machine.
func securityBlocks(state snapshot) []tool.Block {
	info := state.Security
	facts := []tool.Fact{
		{Label: "安全启动", Value: fallback(info.SecureBoot, "未知"), Tone: stateTone(info.SecureBoot)},
		{Label: "TPM", Value: joinNonEmpty(" · ", info.TPM, info.TPMVersion), Tone: stateTone(info.TPM)},
		{Label: "Defender", Value: fallback(info.Defender, "未知"), Tone: stateTone(info.Defender)},
		{Label: "实时保护", Value: fallback(info.DefenderRealtime, "未知"), Tone: stateTone(info.DefenderRealtime)},
	}
	if info.DefenderEngine != "" && info.DefenderEngine != "0.0.0.0" {
		facts = append(facts, tool.Fact{Label: "引擎版本", Value: info.DefenderEngine})
	}
	if info.SignatureVersion != "" {
		facts = append(facts, tool.Fact{Label: "病毒库版本", Value: info.SignatureVersion})
	}
	if info.SignatureUpdated != "" {
		facts = append(facts, tool.Fact{Label: "病毒库更新", Value: formatDate(info.SignatureUpdated)})
	}
	if info.LastScan != "" {
		facts = append(facts, tool.Fact{Label: "最近扫描", Value: formatDate(info.LastScan)})
	}
	facts = append(facts,
		tool.Fact{Label: "防火墙", Value: fallback(info.Firewall, "未知"), Tone: stateTone(info.Firewall)},
		tool.Fact{Label: "BitLocker", Value: fallback(info.BitLocker, "未知"), Tone: stateTone(info.BitLocker)},
		tool.Fact{Label: "用户账户控制", Value: fallback(info.UserControl, "未知"), Tone: stateTone(info.UserControl)},
		tool.Fact{Label: "硬件虚拟化", Value: fallback(info.Virtualization, "未知"), Tone: stateTone(info.Virtualization)},
	)
	return []tool.Block{listBlock("", facts)}
}

// listBlock renders one value per row with the label on the left. A tab has
// room for a calm list, so the dense multi-column grid is not needed.
func listBlock(title string, facts []tool.Fact) tool.Block {
	return tool.Block{
		Kind:  tool.BlockFacts,
		Title: title,
		Data:  map[string]any{"items": facts},
	}
}

// tableBlock renders repeated devices as one row per device, so a reader
// compares columns instead of scanning repeated label/value pairs.
func tableBlock(title string, columns []string, rows [][]string) tool.Block {
	return tool.Block{
		Kind:    tool.BlockTable,
		Title:   title,
		Columns: columns,
		Rows:    rows,
	}
}

// tileBlock turns the facts into large number tiles for a quick read.
func tileBlock(title string, facts []tool.Fact) tool.Block {
	return tool.Block{
		Kind:    tool.BlockFacts,
		Title:   title,
		Variant: "tiles",
		Data:    map[string]any{"items": facts},
	}
}

// percentTone colours a load or usage meter by pressure, not by pass/fail.
func percentTone(value float64) tool.Tone {
	switch {
	case value >= 90:
		return tool.ToneDanger
	case value >= 70:
		return tool.ToneWarning
	default:
		return tool.ToneSuccess
	}
}

// cpuTile is the headline number of the processor.
func cpuTile(cpu cpuInfo) string {
	if cpu.Cores <= 0 {
		return ""
	}
	if cpu.LogicalProcessors > 0 && cpu.LogicalProcessors != cpu.Cores {
		return fmt.Sprintf("%d 核 · %d 线程", cpu.Cores, cpu.LogicalProcessors)
	}
	return fmt.Sprintf("%d 核", cpu.Cores)
}

// memoryTile is the headline number of the memory.
func memoryTile(info memoryInfo) string {
	if info.TotalBytes <= 0 {
		return ""
	}
	return formatBytes(info.TotalBytes)
}

// diskTile is the headline number of the storage.
func diskTile(items []diskInfo) string {
	total := int64(0)
	for _, disk := range items {
		total += disk.SizeBytes
	}
	if total <= 0 {
		return ""
	}
	return formatBytes(total)
}

// batteryTile is the headline number of the battery.
func batteryTile(info batteryInfo) string {
	if !info.Present {
		return ""
	}
	return strconv.Itoa(info.ChargePercent) + "%"
}

// uptimeTile keeps the uptime short enough for a tile.
func uptimeTile(value time.Duration) string {
	if value <= 0 {
		return ""
	}
	days := int(value / (24 * time.Hour))
	if days > 0 {
		return fmt.Sprintf("%d 天", days)
	}
	hours := int(value / time.Hour)
	if hours > 0 {
		return fmt.Sprintf("%d 小时", hours)
	}
	return fmt.Sprintf("%d 分钟", int(value/time.Minute))
}

// memoryTileDetail describes the memory in one line.
func memoryTileDetail(info memoryInfo) string {
	parts := make([]string, 0, 3)
	if info.Type != "" && info.Type != "未知" {
		parts = append(parts, info.Type)
	}
	if info.SlotsUsed > 0 {
		parts = append(parts, fmt.Sprintf("%d 根", info.SlotsUsed))
	}
	if info.SlotsTotal > 0 {
		parts = append(parts, fmt.Sprintf("插槽 %d/%d", info.SlotsUsed, info.SlotsTotal))
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, " · ")
}

// graphicsTile is the name of the adapter that drives the display.
func graphicsTile(items []graphicsInfo) string {
	for _, item := range sortGraphics(items) {
		if virtualGraphics(item) {
			continue
		}
		return fallback(item.Name, "")
	}
	if len(items) > 0 {
		return fallback(items[0].Name, "")
	}
	return ""
}

// graphicsTileDetail describes the adapter in one line.
func graphicsTileDetail(items []graphicsInfo) string {
	for _, item := range sortGraphics(items) {
		if virtualGraphics(item) {
			continue
		}
		parts := make([]string, 0, 3)
		if item.Kind != "" {
			parts = append(parts, item.Kind)
		}
		if memory := graphicsMemory(item); memory != "未知" {
			parts = append(parts, memory)
		}
		if item.DriverVersion != "" {
			parts = append(parts, "驱动 "+item.DriverVersion)
		}
		return strings.Join(parts, " · ")
	}
	return ""
}

// diskTileDetail describes the storage in one line.
func diskTileDetail(items []diskInfo) string {
	if len(items) == 0 {
		return ""
	}
	parts := make([]string, 0, 4)
	ssd, hdd := 0, 0
	for _, disk := range items {
		switch {
		case strings.Contains(disk.MediaType, "固态"):
			ssd++
		case strings.Contains(disk.MediaType, "机械"):
			hdd++
		}
	}
	if ssd > 0 {
		parts = append(parts, fmt.Sprintf("固态 %d", ssd))
	}
	if hdd > 0 {
		parts = append(parts, fmt.Sprintf("机械 %d", hdd))
	}
	for _, disk := range items {
		if disk.Usage == "系统盘" {
			parts = append(parts, "系统盘")
			break
		}
	}
	for _, disk := range items {
		if disk.BusType != "" {
			parts = append(parts, disk.BusType)
			break
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return strings.Join(parts, " · ")
}

// batteryTone colours the charge level by how much is left.
func batteryTone(percent int) tool.Tone {
	switch {
	case percent < 20:
		return tool.ToneDanger
	case percent < 40:
		return tool.ToneWarning
	default:
		return tool.ToneSuccess
	}
}

// stateTone colours a state by what it means, so the value reads
// without a sentence.
func stateTone(value string) tool.Tone {
	switch strings.TrimSpace(value) {
	case "已启用", "已就绪", "已连接", "正常":
		return tool.ToneSuccess
	case "未启用", "未检测到", "已断开", "警告", "已检测到，未就绪":
		return tool.ToneWarning
	case "无法读取", "不支持或未知":
		return tool.ToneNeutral
	default:
		return ""
	}
}

func cpuSummary(cpu cpuInfo) string {
	if cpu.Name == "" {
		return ""
	}
	parts := []string{cpu.Name}
	if cpu.Cores > 0 {
		parts = append(parts, fmt.Sprintf("%d 核", cpu.Cores))
	}
	if cpu.LogicalProcessors > 0 && cpu.LogicalProcessors != cpu.Cores {
		parts = append(parts, fmt.Sprintf("%d 线程", cpu.LogicalProcessors))
	}
	return strings.Join(parts, " · ")
}

func memorySummary(info memoryInfo) string {
	if info.TotalBytes <= 0 {
		return ""
	}
	parts := []string{formatBytes(info.TotalBytes)}
	if info.Type != "" && info.Type != "未知" {
		parts = append(parts, info.Type)
	}
	return strings.Join(parts, " · ")
}

func graphicsSummary(items []graphicsInfo) string {
	for _, item := range items {
		if item.Kind == "虚拟显示适配器" {
			continue
		}
		parts := []string{fallback(item.Name, "未知显卡")}
		if item.Kind != "" {
			parts = append(parts, item.Kind)
		}
		return strings.Join(parts, " · ")
	}
	if len(items) > 0 {
		return fallback(items[0].Name, "")
	}
	return ""
}

func diskSummary(items []diskInfo) string {
	if len(items) == 0 {
		return ""
	}
	ssd, hdd := 0, 0
	total := int64(0)
	for _, disk := range items {
		total += disk.SizeBytes
		switch {
		case strings.Contains(disk.MediaType, "固态"):
			ssd++
		case strings.Contains(disk.MediaType, "机械"):
			hdd++
		}
	}
	parts := []string{fmt.Sprintf("%d 块磁盘", len(items))}
	if ssd > 0 && hdd == 0 {
		parts = append(parts, "固态")
	} else if hdd > 0 && ssd == 0 {
		parts = append(parts, "机械")
	}
	if total > 0 {
		parts = append(parts, formatBytes(total))
	}
	return strings.Join(parts, " · ")
}

// sortGraphics puts the real adapters first and virtual display
// adapters last, so the section reads like a machine, not a driver list.
func sortGraphics(items []graphicsInfo) []graphicsInfo {
	out := append([]graphicsInfo(nil), items...)
	sort.SliceStable(out, func(i, j int) bool {
		return !virtualGraphics(out[i]) && virtualGraphics(out[j])
	})
	return out
}

func virtualGraphics(item graphicsInfo) bool {
	return item.Kind == "虚拟显示适配器"
}

func graphicsMemory(item graphicsInfo) string {
	if item.MemoryBytes <= 0 {
		return "未知"
	}
	if item.Kind == "核显" {
		return fmt.Sprintf("共享内存 %s", formatBytes(item.MemoryBytes))
	}
	return formatBytes(item.MemoryBytes)
}

// uniqueStrings removes repeated entries while keeping the order.
func uniqueStrings(values []string) []string {
	seen := make(map[string]bool, len(values))
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}

func countLabel(value int, unit string) string {
	if value <= 0 {
		return "未知"
	}
	return fmt.Sprintf("%d %s", value, unit)
}

func cacheLabel(l2, l3 int) string {
	parts := make([]string, 0, 2)
	if l2 > 0 {
		parts = append(parts, fmt.Sprintf("L2 %d KB", l2))
	}
	if l3 > 0 {
		parts = append(parts, fmt.Sprintf("L3 %d KB", l3))
	}
	if len(parts) == 0 {
		return "未知"
	}
	return strings.Join(parts, " · ")
}

func formatHours(value int) string {
	if value <= 0 {
		return "未提供"
	}
	return strconv.Itoa(value) + " 小时"
}

// mhzLabel keeps a memory clock readable in a table cell.
func mhzLabel(value int) string {
	if value <= 0 {
		return "未提供"
	}
	return strconv.Itoa(value) + " MHz"
}

// joinList renders a list of addresses inside one table cell.
func joinList(values []string) string {
	if len(values) == 0 {
		return "—"
	}
	return strings.Join(values, " / ")
}

func formatHealth(disk diskInfo) string {
	if disk.WearPercent > 0 {
		return strconv.Itoa(100-disk.WearPercent) + "%"
	}
	return "未提供"
}

func formatTemperature(value int) string {
	if value <= 0 {
		return "未提供"
	}
	return strconv.Itoa(value) + " °C"
}

func timeoutLabel(seconds int64) string {
	switch {
	case seconds < 0:
		return "未知"
	case seconds == 0:
		return "从不"
	case seconds >= 3600 && seconds%3600 == 0:
		return fmt.Sprintf("%d 小时", seconds/3600)
	default:
		return fmt.Sprintf("%d 分钟", seconds/60)
	}
}

func adminLabel(isAdmin bool) string {
	if isAdmin {
		return "管理员"
	}
	return "标准用户"
}

// resultWarnings lists only the states a user must not misread.
func resultWarnings(state snapshot) []string {
	var warnings []string
	if state.Security.SecureBoot == "不支持或未知" {
		warnings = append(warnings, "安全启动状态无法读取，虚拟机、旧版 BIOS 或权限限制都可能导致该结果。")
	}
	if state.Security.TPM == "无法读取" {
		warnings = append(warnings, "TPM 状态无法读取，不代表设备一定没有 TPM。")
	}
	return warnings
}

func fallback(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func joinNonEmpty(separator string, values ...string) string {
	parts := make([]string, 0, len(values))
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			parts = append(parts, strings.TrimSpace(value))
		}
	}
	if len(parts) == 0 {
		return "未知"
	}
	return strings.Join(parts, separator)
}

func formatBytes(value int64) string {
	if value <= 0 {
		return "未知"
	}
	const (
		kib = 1024
		mib = 1024 * kib
		gib = 1024 * mib
		tib = 1024 * gib
	)
	switch {
	case value >= tib:
		return fmt.Sprintf("%.2f TB", float64(value)/tib)
	case value >= gib:
		return fmt.Sprintf("%.1f GB", float64(value)/gib)
	case value >= mib:
		return fmt.Sprintf("%.0f MB", float64(value)/mib)
	default:
		return fmt.Sprintf("%.0f KB", float64(value)/kib)
	}
}

func formatMHz(value int) string {
	if value <= 0 {
		return ""
	}
	return fmt.Sprintf("%.2f GHz", float64(value)/1000)
}

func formatDate(value string) string {
	if strings.TrimSpace(value) == "" {
		return ""
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed.Local().Format("2006-01-02 15:04")
		}
	}
	return value
}

func formatDuration(value time.Duration) string {
	if value <= 0 {
		return ""
	}
	days := int(value / (24 * time.Hour))
	hours := int(value%(24*time.Hour)) / int(time.Hour)
	minutes := int(value%time.Hour) / int(time.Minute)
	if days > 0 {
		return fmt.Sprintf("%d 天 %d 小时", days, hours)
	}
	return fmt.Sprintf("%d 小时 %d 分钟", hours, minutes)
}
