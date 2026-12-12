package systemconfig

import (
	"context"
	"strings"
	"testing"

	"github.com/cn-maul/OpenTools/sdk/tool"
)

func TestDefinitionIsValid(t *testing.T) {
	def := New().Definition()
	if err := tool.ValidateDefinition(def); err != nil {
		t.Fatalf("definition is invalid: %v", err)
	}
	if def.Version != version {
		t.Fatalf("version = %q, want %q", def.Version, version)
	}
	if def.ID != "system.inventory" {
		t.Fatalf("id = %q, want system.inventory", def.ID)
	}
	if def.Layout != "tabs" {
		t.Fatalf("layout = %q, want tabs", def.Layout)
	}
}

// TestSectionOrder pins the information architecture: the overview comes
// first, the network sits above the power and security sections.
func TestSectionOrder(t *testing.T) {
	got := strings.Join(inventorySectionIDs(), ",")
	want := "overview,board,processor,memory,graphics,disk,os,network,power,security"
	if got != want {
		t.Fatalf("section order = %s, want %s", got, want)
	}
}

func sampleSnapshot() snapshot {
	return snapshot{
		Computer: computerInfo{
			Name: "PC", Manufacturer: "HUAWEI", Model: "BOHL-WXX9",
			SystemType: "x64-based PC", Domain: "WORKGROUP", CurrentUser: "PC\\louis",
		},
		Board:    boardInfo{Manufacturer: "HUAWEI", Product: "BOHL-WXX9-PCB", Version: "M1090"},
		Firmware: firmwareInfo{Vendor: "HUAWEI", Version: "1.17", BootMode: "UEFI"},
		OS: operatingSystem{
			Caption: "Windows 11", Architecture: "64-bit",
			UptimeSeconds: 3600, LastBoot: "2026-12-07T19:17:00Z",
		},
		CPU: cpuInfo{
			Name: "AMD Ryzen 7 4700U", Cores: 8, LogicalProcessors: 8,
			MaxClockMHz: 2000, L2CacheKB: 4096, L3CacheKB: 8192,
		},
		Memory: memoryInfo{
			TotalBytes: 16 << 30, AvailableBytes: 11 << 30,
			SlotsTotal: 2, SlotsUsed: 2, Type: "DDR4", SpeedMHz: 2667,
			Modules: []memoryModule{
				{Index: 1, Slot: "DIMM 0", Capacity: 8 << 30, SpeedMHz: 2667, Type: "DDR4"},
				{Index: 2, Slot: "DIMM 0", Capacity: 8 << 30, SpeedMHz: 2667, Type: "DDR4"},
			},
		},
		Graphics: []graphicsInfo{
			{Name: "GameViewer Virtual Display Adapter", Kind: "虚拟显示适配器"},
			{Name: "AMD Radeon(TM) Graphics", Kind: "核显", MemoryBytes: 512 << 20},
		},
		Disks: []diskInfo{
			{Model: "SAMSUNG", SizeBytes: 512 << 30, MediaType: "固态硬盘", BusType: "NVMe", Health: "正常", Usage: "系统盘"},
		},
		Volumes: []volumeInfo{
			{DriveLetter: "C:", TotalBytes: 500 << 30, FreeBytes: 235 << 30, FileSystem: "NTFS"},
		},
		Network: []networkInfo{
			{Name: "WLAN", Physical: true, IPv4: []string{"192.168.1.9"}, DNS: []string{"fe80::1", "fe80::1"}},
			{Name: "vEthernet", Physical: false, IPv4: []string{"10.0.0.2"}},
		},
		Battery: batteryInfo{Present: true, Name: "BAT", ChargePercent: 70, PowerSource: "交流电源"},
		Power:   powerInfo{Scheme: "Winhance Power Plan", DisplayTimeout: 0, SleepTimeout: 0},
	}
}

// TestOverviewHasNoLoadMeter keeps the processor free of a live load meter.
func TestOverviewHasNoLoadMeter(t *testing.T) {
	section, ok := buildSection(sampleSnapshot(), sectionProcessor)
	if !ok {
		t.Fatal("processor section is missing")
	}
	for _, block := range section.Blocks {
		if block.Kind != tool.BlockFacts {
			t.Fatalf("processor section uses %q, want facts only", block.Kind)
		}
		for _, fact := range block.Data.(map[string]any)["items"].([]tool.Fact) {
			if strings.Contains(fact.Label, "负载") {
				t.Fatalf("processor shows a load meter: %+v", fact)
			}
		}
	}
}

func TestMemorySectionReportsSlotsAndType(t *testing.T) {
	section, ok := buildSection(sampleSnapshot(), sectionMemory)
	if !ok {
		t.Fatal("memory section is missing")
	}
	text := sectionText(t, section)
	for _, want := range []string{"已占用 2 / 共 2", "DDR4", "2667 MHz"} {
		if !strings.Contains(text, want) {
			t.Fatalf("memory section misses %q:\n%s", want, text)
		}
	}
}

// TestNetworkSplitsAdapters keeps the physical adapters in front of the
// virtual ones.
func TestNetworkSplitsAdapters(t *testing.T) {
	section, ok := buildSection(sampleSnapshot(), sectionNetwork)
	if !ok {
		t.Fatal("network section is missing")
	}
	if len(section.Blocks) != 2 {
		t.Fatalf("network blocks = %d, want 2 tables", len(section.Blocks))
	}
	for _, block := range section.Blocks {
		if block.Kind != tool.BlockTable {
			t.Fatalf("network block = %q, want a table", block.Kind)
		}
	}
	rows := section.Blocks[0].Rows
	if len(rows) != 2 {
		t.Fatalf("adapter rows = %d, want 2", len(rows))
	}
	if rows[0][0] != "WLAN" {
		t.Fatalf("first adapter = %q, want the physical one", rows[0][0])
	}
	if rows[0][3] != "物理" || rows[1][3] != "虚拟" {
		t.Fatalf("adapter kinds = %q / %q, want 物理 / 虚拟", rows[0][3], rows[1][3])
	}
	text := sectionText(t, section)
	if strings.Contains(text, "fe80::1 / fe80::1") {
		t.Fatalf("network repeats a DNS entry:\n%s", text)
	}
}

func TestDiskSectionShowsUsageAndCapacity(t *testing.T) {
	section, ok := buildSection(sampleSnapshot(), sectionDisk)
	if !ok {
		t.Fatal("disk section is missing")
	}
	tables := make([]tool.Block, 0, 2)
	for _, block := range section.Blocks {
		if block.Kind == tool.BlockTable {
			tables = append(tables, block)
		}
	}
	if len(tables) != 2 {
		t.Fatalf("disk tables = %d, want a volume table and a disk table", len(tables))
	}
	columns := strings.Join(tables[0].Columns, " ")
	for _, want := range []string{"已用", "剩余"} {
		if !strings.Contains(columns, want) {
			t.Fatalf("volume table misses the %q column: %s", want, columns)
		}
	}
	text := sectionText(t, section)
	if !strings.Contains(text, "固态") {
		t.Fatalf("disk section misses the media type:\n%s", text)
	}
}

// TestSectionsUseCalmLayout pins the organisation: single values are one row
// each in a plain list, and repeated devices are table rows.
func TestSectionsUseCalmLayout(t *testing.T) {
	state := sampleSnapshot()
	for _, id := range []string{sectionBoard, sectionProcessor, sectionOS, sectionSecurity, sectionPower} {
		section, ok := buildSection(state, id)
		if !ok {
			t.Fatalf("section %q is missing", id)
		}
		for _, block := range section.Blocks {
			if block.Kind != tool.BlockFacts {
				t.Fatalf("section %q uses %q, want a list", id, block.Kind)
			}
			if block.Variant != "" {
				t.Fatalf("section %q uses variant %q, want the default list", id, block.Variant)
			}
		}
	}
	for _, id := range []string{sectionMemory, sectionGraphics, sectionDisk, sectionNetwork} {
		section, ok := buildSection(state, id)
		if !ok {
			t.Fatalf("section %q is missing", id)
		}
		table := false
		for _, block := range section.Blocks {
			if block.Kind == tool.BlockTable {
				table = true
			}
		}
		if !table {
			t.Fatalf("section %q has no device table", id)
		}
	}
	overview, ok := buildSection(state, sectionOverview)
	if !ok {
		t.Fatal("overview section is missing")
	}
	tiles := false
	for _, block := range overview.Blocks {
		if block.Variant == "tiles" {
			tiles = true
		}
	}
	if !tiles {
		t.Fatal("overview section has no number tiles")
	}
}

// TestSectionsValidate keeps every published section inside the result
// contract, so a table with the wrong cell count or an unknown tone fails
// here instead of being dropped by the host.
func TestSectionsValidate(t *testing.T) {
	state := sampleSnapshot()
	for _, id := range inventorySectionIDs() {
		section, ok := buildSection(state, id)
		if !ok {
			continue
		}
		if err := tool.ValidateSection(section); err != nil {
			t.Fatalf("section %q is invalid: %v", id, err)
		}
	}
}

// TestOverviewShowsUsageMeters pins the dashboard: the overview carries the
// memory and volume bars, not only headline cards.
func TestOverviewShowsUsageMeters(t *testing.T) {
	section, ok := buildSection(sampleSnapshot(), sectionOverview)
	if !ok {
		t.Fatal("overview section is missing")
	}
	meters := 0
	for _, block := range section.Blocks {
		if block.Kind != tool.BlockMeter {
			continue
		}
		items, ok := block.Data.(map[string]any)["items"].([]tool.MeterItem)
		if !ok || len(items) == 0 {
			t.Fatal("usage meters carry no items")
		}
		meters = len(items)
	}
	if meters == 0 {
		t.Fatal("overview has no usage meters")
	}
}

// TestMemoryTypeLabel keeps the memory type under its real name.
func TestMemoryTypeLabel(t *testing.T) {
	section, ok := buildSection(sampleSnapshot(), sectionMemory)
	if !ok {
		t.Fatal("memory section is missing")
	}
	text := sectionText(t, section)
	if strings.Contains(text, "信号=") {
		t.Fatalf("memory still labels the type as 信号:\n%s", text)
	}
	if !strings.Contains(text, "类型=DDR4") {
		t.Fatalf("memory type is missing:\n%s", text)
	}
}

// TestProcessorVoltageUsesTenthsOfAVolt pins the WMI unit: CurrentVoltage is
// expressed in tenths of a volt, so 12 means 1.20 V.
func TestProcessorVoltageUsesTenthsOfAVolt(t *testing.T) {
	state := sampleSnapshot()
	state.CPU.VoltageTenths = 12
	section, ok := buildSection(state, sectionProcessor)
	if !ok {
		t.Fatal("processor section is missing")
	}
	text := sectionText(t, section)
	if !strings.Contains(text, "1.20 V") {
		t.Fatalf("voltage is not shown in volts:\n%s", text)
	}
}

func TestRunPublishesEverySection(t *testing.T) {
	if testing.Short() {
		t.Skip("the live probe needs Windows PowerShell")
	}
	reporter := &collectReporter{}
	result, err := New().Run(context.Background(), tool.Input{}, tool.Environment{}, reporter)
	if err != nil {
		t.Fatalf("run failed: %v", err)
	}
	if strings.TrimSpace(result.Summary) == "" {
		t.Fatal("summary is empty")
	}
	seen := make(map[string]tool.Section)
	for _, section := range reporter.sections {
		seen[section.ID] = section
	}
	for _, id := range inventorySectionIDs() {
		section, ok := seen[id]
		if !ok {
			t.Fatalf("section %q was never published", id)
		}
		// Every slot is published as running before the probes start, so a
		// slot that never left that state means its probe never reported.
		if section.State == tool.SectionRunning || section.State == tool.SectionPending {
			t.Fatalf("section %q never finished: %s", id, section.State)
		}
		if section.State == tool.SectionReady && len(section.Blocks) == 0 {
			t.Fatalf("section %q is ready without content", id)
		}
		for _, block := range section.Blocks {
			if block.Kind == tool.BlockNotice && strings.HasPrefix(block.Text, "采集失败") {
				t.Fatalf("section %q failed to collect: %s", id, block.Text)
			}
		}
	}
}

// collectReporter keeps the last state of every published section.
type collectReporter struct {
	sections []tool.Section
}

func (r *collectReporter) Log(string, string) {}

func (r *collectReporter) Progress(int64, int64) {}

func (r *collectReporter) Section(section tool.Section) {
	for i := range r.sections {
		if r.sections[i].ID == section.ID {
			r.sections[i] = section
			return
		}
	}
	r.sections = append(r.sections, section)
}

func sectionText(t *testing.T, section tool.Section) string {
	t.Helper()
	var builder strings.Builder
	for _, block := range section.Blocks {
		switch block.Kind {
		case tool.BlockFacts:
			for _, fact := range block.Data.(map[string]any)["items"].([]tool.Fact) {
				builder.WriteString(fact.Label + "=" + fact.Value + "\n")
				if fact.Detail != "" {
					builder.WriteString(fact.Detail + "\n")
				}
			}
		case tool.BlockMeter:
			for _, item := range block.Data.(map[string]any)["items"].([]tool.MeterItem) {
				builder.WriteString(item.Label + "=" + item.Detail + "\n")
			}
		case tool.BlockTable:
			for _, row := range block.Rows {
				builder.WriteString(strings.Join(row, " ") + "\n")
			}
		}
	}
	return builder.String()
}
