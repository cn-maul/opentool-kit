//go:build windows

package systemconfig

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/cn-maul/OpenTools/sdk/tool"
)

// probeSections maps a probe script section id to the result section the
// user sees. The device probe feeds the overview, which is rebuilt whenever
// new data arrives.
var probeSections = map[string]string{
	"device":    sectionOverview,
	"board":     sectionBoard,
	"processor": sectionProcessor,
	"memory":    sectionMemory,
	"graphics":  sectionGraphics,
	"disk":      sectionDisk,
	"os":        sectionOS,
	"network":   sectionNetwork,
	"power":     sectionPower,
	"security":  sectionSecurity,
}

// probeGroup is one Windows PowerShell process. Every group streams its own
// sections, so the groups run side by side and the fastest one shows up
// first instead of waiting for the slowest provider of the previous probe.
type probeGroup struct {
	name   string
	probes []string
	script string
}

// probeGroups splits the inventory into independent processes. The probes are
// grouped by cost: the cheap WMI classes share one process, while storage,
// networking and the security cmdlets each get their own so a slow provider
// cannot hold the rest of the report back.
func probeGroups() []probeGroup {
	return []probeGroup{
		{name: "device", probes: []string{"device", "board", "processor"}, script: scriptPreamble + scriptDevice},
		{name: "memory", probes: []string{"memory", "graphics"}, script: scriptPreamble + scriptMemory},
		{name: "storage", probes: []string{"disk"}, script: scriptPreamble + scriptDisk},
		{name: "system", probes: []string{"os", "network"}, script: scriptPreamble + scriptSystem},
		{name: "security", probes: []string{"power", "security"}, script: scriptPreamble + scriptSecurity},
	}
}

func collect(ctx context.Context, report tool.Reporter) (snapshot, error) {
	if err := ctx.Err(); err != nil {
		return snapshot{}, err
	}

	ids := inventorySectionIDs()
	groups := probeGroups()

	// Publish every slot up front. A tabbed host keeps the order in which the
	// sections first appear, so the layout must not depend on which probe
	// happens to finish first.
	for _, id := range ids {
		report.Section(tool.Section{ID: id, Title: sectionTitle(id), State: tool.SectionRunning})
	}

	var (
		mu       sync.Mutex
		value    snapshot
		seen     = make(map[string]bool, len(ids))
		failures = make(map[string]error, len(groups))
	)

	publish := func(id string) {
		if section, ok := buildSection(value, id); ok {
			report.Section(section)
		}
	}

	var wg sync.WaitGroup
	for _, group := range groups {
		wg.Add(1)
		go func(group probeGroup) {
			defer wg.Done()
			err := runPowerShellLines(ctx, group.script, func(line string) error {
				line = strings.TrimSpace(line)
				index := strings.Index(line, "OT_SECTION ")
				if index < 0 {
					return nil
				}
				field := strings.TrimSpace(line[index+len("OT_SECTION "):])
				id, raw, ok := strings.Cut(field, " ")
				if !ok || raw == "" {
					return fmt.Errorf("系统检测返回了无效的分段：%s", line)
				}
				host, ok := probeSections[id]
				if !ok {
					return fmt.Errorf("系统检测返回了未知的分段：%s", id)
				}
				var part snapshot
				if err := json.Unmarshal([]byte(raw), &part); err != nil {
					return fmt.Errorf("解析系统检测分段 %s 失败：%w", id, err)
				}
				mu.Lock()
				defer mu.Unlock()
				mergeSnapshot(&value, part)
				publish(host)
				if host != sectionOverview {
					// The overview is composed from every probe, so it is
					// refreshed as soon as new data lands.
					publish(sectionOverview)
				}
				if !seen[host] {
					seen[host] = true
					report.Progress(int64(len(seen)), int64(len(ids)))
				}
				return nil
			})
			if err == nil {
				return
			}
			mu.Lock()
			failures[group.name] = err
			mu.Unlock()
		}(group)
	}
	wg.Wait()

	if err := ctx.Err(); err != nil {
		return snapshot{}, err
	}
	if len(failures) == len(groups) {
		// Nothing ran at all, which is a real failure and not an empty machine.
		for _, group := range groups {
			if err := failures[group.name]; err != nil {
				return snapshot{}, err
			}
		}
	}

	failed := make(map[string]error)
	for _, group := range groups {
		err := failures[group.name]
		if err == nil {
			continue
		}
		for _, probe := range group.probes {
			failed[probeSections[probe]] = err
		}
	}
	for _, id := range ids {
		if seen[id] {
			continue
		}
		text := "未检测到该项。"
		tone := tool.ToneNeutral
		if err := failed[id]; err != nil {
			text = "采集失败：" + err.Error()
			tone = tool.ToneWarning
		}
		report.Section(tool.Section{
			ID:     id,
			Title:  sectionTitle(id),
			State:  tool.SectionSkipped,
			Blocks: []tool.Block{{Kind: tool.BlockNotice, Tone: tone, Text: text}},
		})
	}

	value.SchemaVersion = 1
	if value.CollectedAt == "" {
		value.CollectedAt = time.Now().Format(time.RFC3339)
	}
	return value, nil
}

// scriptPreamble holds the helpers every probe group shares.
const scriptPreamble = `
$ErrorActionPreference = "SilentlyContinue"

function EmitSection($id, $value) {
    Write-Output ("OT_SECTION " + $id + " " + ($value | ConvertTo-Json -Depth 8 -Compress))
}

function TextOrEmpty($value) {
    if ($null -eq $value) { return "" }
    return ([string]$value).Trim()
}

function DateIso($value) {
    if ($null -eq $value) { return "" }
    try { return ([datetime]$value).ToString("o") } catch { return TextOrEmpty $value }
}

function DiskHealth($value) {
    switch (TextOrEmpty $value) {
        "Healthy" { return "正常" }
        "Warning" { return "警告" }
        "Unhealthy" { return "异常" }
        default { return TextOrEmpty $value }
    }
}

function SecurityText($enabled, $enabledText, $disabledText) {
    if ($enabled -eq $true) { return $enabledText }
    return $disabledText
}

function MemoryTypeName($smbiosType, $speed) {
    switch ([int]$smbiosType) {
        34 { return "DDR5" }
        26 { return "DDR4" }
        24 { return "DDR3" }
        22 { return "DDR2" }
        21 { return "DDR2" }
        20 { return "DDR" }
    }
    if ([int]$speed -ge 4800) { return "DDR5" }
    if ([int]$speed -ge 3200) { return "DDR4" }
    if ([int]$speed -ge 2133) { return "DDR3" }
    if ([int]$speed -ge 800) { return "DDR2" }
    return "未知"
}

function FormFactorName($value) {
    switch ([int]$value) {
        8 { return "DIMM" }
        12 { return "SODIMM" }
        13 { return "SRIMM" }
        default { return "" }
    }
}

function GraphicsKind($name, $vendor) {
    $text = "$name $vendor"
    if ($text -match "(?i)(virtual|virtualbox|vmware|hyper-v|indirect|remote|idd|basic display|gameviewer)") { return "虚拟显示适配器" }
    if ($text -match "(?i)(geforce|rtx|quadro|radeon\s+rx|gtx|titan|arc\s+a\d|radeon\s+pro)") { return "独立显卡" }
    if ($text -match "(?i)(intel|iris|uhd|hd graphics|radeon.*graphics|vega|mali|adreno|apple m\d)") { return "核显" }
    return "显示适配器"
}

function ResolutionText($value) {
    $text = TextOrEmpty $value
    if (-not $text) { return "" }
    $parts = $text -split "\s+x\s+"
    if ($parts.Count -ge 2) { return ($parts[0].Trim() + " x " + $parts[1].Trim()) }
    return $text
}

function AdapterTypeName($mediaType) {
    if ($mediaType -eq "802.3") { return "以太网" }
    if ($mediaType -eq "Native 802.11") { return "无线" }
    if ($mediaType -eq "IP") { return "隧道" }
    return TextOrEmpty $mediaType
}

function AdapterStatusName($status) {
    switch (TextOrEmpty $status) {
        "Up" { return "已连接" }
        "Disconnected" { return "已断开" }
        "Disabled" { return "已禁用" }
        default { return TextOrEmpty $status }
    }
}

# GpuMemoryMap reads the real video memory the driver reports. AdapterRAM is a
# 32 bit field, so it overflows on any card with 4 GB or more.
function GpuMemoryMap {
    $map = @{}
    $base = "HKLM:\SYSTEM\CurrentControlSet\Control\Class\{4d36e968-e325-11ce-bfc1-08002be10318}"
    try {
        foreach ($key in @(Get-ChildItem -Path $base -ErrorAction Stop | Where-Object { $_.PSChildName -match "^\d{4}$" })) {
            $props = Get-ItemProperty -Path $key.PSPath -ErrorAction SilentlyContinue
            if (-not $props) { continue }
            $desc = TextOrEmpty $props.DriverDesc
            if (-not $desc) { continue }
            $size = 0
            $wide = $props.PSObject.Properties["HardwareInformation.qwMemorySize"]
            if ($wide -and $wide.Value) { $size = [int64]$wide.Value }
            if ($size -le 0) {
                $narrow = $props.PSObject.Properties["HardwareInformation.MemorySize"]
                if ($narrow -and $narrow.Value) { $size = [int64]$narrow.Value }
            }
            if ($size -gt 0) { $map[$desc] = $size }
        }
    } catch { }
    return $map
}

# PowerTimeout reads one setting of the active power plan. The plan prints the
# AC index before the DC index, so the last two values of a setting are
# "当前交流电源设置索引" and "当前直流电源设置索引".
function PowerTimeout($output, $guid, $useDC) {
    if (-not $output) { return -1 }
    $pattern = "[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}"
    $guids = [regex]::Matches($output, $pattern)
    $start = -1
    for ($i = 0; $i -lt $guids.Count; $i++) {
        if ($guids[$i].Value -eq $guid) { $start = $i; break }
    }
    if ($start -lt 0) { return -1 }
    $from = $guids[$start].Index
    $to = $output.Length
    if ($start + 1 -lt $guids.Count) { $to = $guids[$start + 1].Index }
    $tail = $output.Substring($from, $to - $from)
    $values = [regex]::Matches($tail, "0x([0-9a-fA-F]{8})")
    if ($values.Count -lt 2) { return -1 }
    $position = if ($useDC) { $values.Count - 1 } else { $values.Count - 2 }
    return [int64]::Parse($values[$position].Groups[1].Value, [Globalization.NumberStyles]::HexNumber)
}
`

// scriptDevice reports the machine, the board and the processor.
const scriptDevice = `
$computer = Get-CimInstance Win32_ComputerSystem
$principal = [Security.Principal.WindowsPrincipal][Security.Principal.WindowsIdentity]::GetCurrent()
EmitSection "device" ([ordered]@{
    collectedAt = (Get-Date).ToString("o")
    computer = [ordered]@{
        name = TextOrEmpty $computer.Name
        manufacturer = TextOrEmpty $computer.Manufacturer
        model = TextOrEmpty $computer.Model
        systemType = TextOrEmpty $computer.SystemType
        domain = if ($computer.PartOfDomain) { TextOrEmpty $computer.Domain } else { TextOrEmpty $computer.Workgroup }
        currentUser = "$env:USERDOMAIN\$env:USERNAME"
        isAdmin = $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
    }
})

$board = Get-CimInstance Win32_BaseBoard
$bios = Get-CimInstance Win32_BIOS
# firmware_type is only set for an elevated process, so the boot disk decides
# when the environment variable is missing.
$bootMode = TextOrEmpty $env:firmware_type
if (-not $bootMode) {
    try {
        $bootDisk = @(Get-Disk | Where-Object { $_.IsBoot -or $_.IsSystem }) | Select-Object -First 1
        if ($bootDisk) {
            if ($bootDisk.PartitionStyle -eq "GPT") { $bootMode = "UEFI（推断）" }
            elseif ($bootDisk.PartitionStyle -eq "MBR") { $bootMode = "传统 BIOS（推断）" }
        }
    } catch { }
}
EmitSection "board" ([ordered]@{
    board = [ordered]@{
        manufacturer = TextOrEmpty $board.Manufacturer
        product = TextOrEmpty $board.Product
        version = TextOrEmpty $board.Version
        serialNumber = TextOrEmpty $board.SerialNumber
    }
    firmware = [ordered]@{
        vendor = TextOrEmpty $bios.Manufacturer
        version = TextOrEmpty $bios.SMBIOSBIOSVersion
        releaseDate = DateIso $bios.ReleaseDate
        bootMode = $bootMode
        serialNumber = TextOrEmpty $bios.SerialNumber
    }
})

$cpu = Get-CimInstance Win32_Processor | Select-Object -First 1
$voltageTenths = 0
if ($cpu.CurrentVoltage) {
    # CurrentVoltage is expressed in tenths of a volt and bit 7 is a legacy
    # flag, so 1.2 V arrives as 12 and not as 1200 millivolts.
    $tenths = ([int]$cpu.CurrentVoltage) -band 0x7F
    if ($tenths -gt 0 -and $tenths -le 40) { $voltageTenths = $tenths }
}
EmitSection "processor" ([ordered]@{
    cpu = [ordered]@{
        name = TextOrEmpty $cpu.Name
        manufacturer = TextOrEmpty $cpu.Manufacturer
        architecture = if ($cpu.AddressWidth) { "$($cpu.AddressWidth) 位" } else { "" }
        cores = if ($cpu.NumberOfCores) { [int]$cpu.NumberOfCores } else { 0 }
        logicalProcessors = if ($cpu.NumberOfLogicalProcessors) { [int]$cpu.NumberOfLogicalProcessors } else { 0 }
        maxClockMHz = if ($cpu.MaxClockSpeed) { [int]$cpu.MaxClockSpeed } else { 0 }
        currentClockMHz = if ($cpu.CurrentClockSpeed) { [int]$cpu.CurrentClockSpeed } else { 0 }
        socket = TextOrEmpty $cpu.SocketDesignation
        l2CacheKB = if ($cpu.L2CacheSize) { [int]$cpu.L2CacheSize } else { 0 }
        l3CacheKB = if ($cpu.L3CacheSize) { [int]$cpu.L3CacheSize } else { 0 }
        voltageTenths = $voltageTenths
        virtualization = if ($cpu.VirtualizationFirmwareEnabled -eq $true) { "已启用" } else { "未启用" }
    }
})
`

// scriptMemory reports the memory modules and the display adapters.
const scriptMemory = `
$computer = Get-CimInstance Win32_ComputerSystem
$os = Get-CimInstance Win32_OperatingSystem

$memoryModules = @()
$moduleIndex = 0
foreach ($module in @(Get-CimInstance Win32_PhysicalMemory)) {
    $moduleIndex = $moduleIndex + 1
    $memoryModules += [ordered]@{
        slot = TextOrEmpty $module.DeviceLocator
        index = $moduleIndex
        manufacturer = TextOrEmpty $module.Manufacturer
        partNumber = TextOrEmpty $module.PartNumber
        capacityBytes = if ($module.Capacity) { [int64]$module.Capacity } else { 0 }
        speedMHz = if ($module.Speed) { [int]$module.Speed } else { 0 }
        configuredMHz = if ($module.ConfiguredClockSpeed) { [int]$module.ConfiguredClockSpeed } else { 0 }
        type = MemoryTypeName $module.SMBIOSMemoryType $module.Speed
        formFactor = FormFactorName $module.FormFactor
    }
}
$slotsTotal = 0
foreach ($array in @(Get-CimInstance Win32_PhysicalMemoryArray)) {
    $slotsTotal = $slotsTotal + [int]$array.MemoryDevices
}
$memoryTotal = if ($computer.TotalPhysicalMemory) { [int64]$computer.TotalPhysicalMemory } else { 0 }
$memoryAvailable = if ($os.FreePhysicalMemory) { [int64]$os.FreePhysicalMemory * 1024 } else { 0 }
$memoryType = "未知"
$memorySpeed = 0
if ($memoryModules.Count -gt 0) {
    $memoryType = $memoryModules[0].type
    $memorySpeed = $memoryModules[0].speedMHz
}
EmitSection "memory" ([ordered]@{
    memory = [ordered]@{
        totalBytes = $memoryTotal
        availableBytes = $memoryAvailable
        slotsTotal = $slotsTotal
        slotsUsed = $memoryModules.Count
        type = $memoryType
        speedMHz = $memorySpeed
        modules = $memoryModules
    }
})

$gpuMemory = GpuMemoryMap
$graphics = @()
foreach ($gpu in @(Get-CimInstance Win32_VideoController)) {
    $name = TextOrEmpty $gpu.Name
    $memoryBytes = 0
    if ($gpuMemory.ContainsKey($name)) { $memoryBytes = [int64]$gpuMemory[$name] }
    if ($memoryBytes -le 0 -and $gpu.AdapterRAM) {
        # A reading at the 32 bit ceiling is an overflow, not 4 GB of memory.
        $ram = [int64]$gpu.AdapterRAM
        if ($ram -gt 0 -and $ram -lt 4294901760) { $memoryBytes = $ram }
    }
    $graphics += [ordered]@{
        name = $name
        vendor = TextOrEmpty $gpu.AdapterCompatibility
        kind = GraphicsKind $gpu.Name $gpu.AdapterCompatibility
        driverVersion = TextOrEmpty $gpu.DriverVersion
        driverDate = DateIso $gpu.DriverDate
        memoryBytes = $memoryBytes
        status = TextOrEmpty $gpu.Status
        resolution = ResolutionText $gpu.VideoModeDescription
    }
}
EmitSection "graphics" ([ordered]@{ graphics = $graphics })
`

// scriptDisk reports the physical disks and the volumes.
const scriptDisk = `
$disks = @()
foreach ($disk in @(Get-PhysicalDisk)) {
    $powerOnHours = 0
    $wear = 0
    $temperature = 0
    $counter = Get-StorageReliabilityCounter -PhysicalDisk $disk
    if ($counter) {
        if ($counter.PowerOnHours) { $powerOnHours = [int]$counter.PowerOnHours }
        if ($counter.Wear) { $wear = [int]$counter.Wear }
        if ($counter.Temperature) { $temperature = [int]$counter.Temperature }
    }
    $usage = "数据盘"
    foreach ($native in @(Get-Disk)) {
        if ($native.FriendlyName -eq $disk.FriendlyName) {
            if ($native.IsBoot -or $native.IsSystem) { $usage = "系统盘" }
        }
    }
    $disks += [ordered]@{
        model = TextOrEmpty $disk.FriendlyName
        sizeBytes = if ($disk.Size) { [int64]$disk.Size } else { 0 }
        busType = TextOrEmpty $disk.BusType
        mediaType = if ($disk.MediaType -eq "SSD") { "固态硬盘" } elseif ($disk.MediaType -eq "HDD") { "机械硬盘" } else { "未知" }
        health = DiskHealth $disk.HealthStatus
        firmware = TextOrEmpty $disk.FirmwareVersion
        usage = $usage
        powerOnHours = $powerOnHours
        wearPercent = $wear
        temperature = $temperature
    }
}
if ($disks.Count -eq 0) {
    foreach ($disk in @(Get-CimInstance Win32_DiskDrive)) {
        $disks += [ordered]@{
            model = TextOrEmpty $disk.Model
            sizeBytes = if ($disk.Size) { [int64]$disk.Size } else { 0 }
            busType = TextOrEmpty $disk.InterfaceType
            mediaType = "未知"
            health = DiskHealth $disk.Status
            firmware = ""
            usage = "数据盘"
            powerOnHours = 0
            wearPercent = 0
            temperature = 0
        }
    }
}
$volumes = @()
foreach ($volume in @(Get-CimInstance Win32_LogicalDisk -Filter "DriveType=3")) {
    $volumes += [ordered]@{
        driveLetter = TextOrEmpty $volume.DeviceID
        label = TextOrEmpty $volume.VolumeName
        fileSystem = TextOrEmpty $volume.FileSystem
        totalBytes = if ($volume.Size) { [int64]$volume.Size } else { 0 }
        freeBytes = if ($volume.FreeSpace) { [int64]$volume.FreeSpace } else { 0 }
    }
}
EmitSection "disk" ([ordered]@{ disks = $disks; volumes = $volumes })
`

// scriptSystem reports the operating system and the network adapters.
const scriptSystem = `
$computer = Get-CimInstance Win32_ComputerSystem
$os = Get-CimInstance Win32_OperatingSystem
$installDate = ""
$lastBoot = ""
$uptimeSeconds = 0
if ($os) {
    $installDate = DateIso $os.InstallDate
    $lastBoot = DateIso $os.LastBootUpTime
    if ($os.LastBootUpTime) {
        $uptimeSeconds = [int64][Math]::Max(0, ((Get-Date) - [datetime]$os.LastBootUpTime).TotalSeconds)
    }
}
EmitSection "os" ([ordered]@{
    os = [ordered]@{
        caption = TextOrEmpty $os.Caption
        version = TextOrEmpty $os.Version
        build = TextOrEmpty $os.BuildNumber
        architecture = TextOrEmpty $os.OSArchitecture
        installDate = $installDate
        lastBoot = $lastBoot
        uptimeSeconds = $uptimeSeconds
        timeZone = TextOrEmpty ([TimeZoneInfo]::Local.DisplayName)
        locale = TextOrEmpty ([Globalization.CultureInfo]::CurrentCulture.DisplayName)
    }
})

$physical = @()
$virtual = @()
foreach ($adapter in @(Get-NetAdapter | Where-Object { -not $_.Hidden })) {
    $config = Get-NetIPConfiguration -InterfaceIndex $adapter.InterfaceIndex
    $ipv4 = @($config.IPv4Address | ForEach-Object { TextOrEmpty $_.IPAddress } | Where-Object { $_ })
    $ipv6 = @($config.IPv6Address | ForEach-Object { TextOrEmpty $_.IPAddress } | Where-Object { $_ })
    $gateways = @($config.IPv4DefaultGateway | ForEach-Object { TextOrEmpty $_.NextHop } | Where-Object { $_ })
    $dns = @($config.DNSServer | ForEach-Object { $_.ServerAddresses } | Where-Object { $_ })
    $isPhysical = $false
    if ($null -ne $adapter.HardwareInterface) {
        $isPhysical = [bool]$adapter.HardwareInterface
    } else {
        $isPhysical = ($adapter.InterfaceDescription -notmatch "(?i)(virtual|hyper-v|vmware|tap-|npcap|wintun|loopback|bluetooth)")
    }
    $entry = [ordered]@{
        name = TextOrEmpty $adapter.InterfaceAlias
        description = TextOrEmpty $adapter.InterfaceDescription
        type = AdapterTypeName $adapter.MediaType
        status = AdapterStatusName $adapter.Status
        linkSpeed = TextOrEmpty $adapter.LinkSpeed
        macAddress = TextOrEmpty $adapter.MacAddress
        ipv4 = $ipv4
        ipv6 = $ipv6
        gateways = $gateways
        dns = $dns
        physical = $isPhysical
    }
    if ($isPhysical) { $physical += $entry } else { $virtual += $entry }
}
$network = @()
foreach ($entry in $physical) { $network += $entry }
foreach ($entry in $virtual) { $network += $entry }
EmitSection "network" ([ordered]@{ network = $network })
`

// scriptSecurity reports the battery, the power plan and the security state.
const scriptSecurity = `
$computer = Get-CimInstance Win32_ComputerSystem
$batteryState = Get-CimInstance Win32_Battery | Select-Object -First 1
$battery = [ordered]@{
    present = $false
    name = ""
    chargePercent = 0
    status = ""
    powerSource = ""
    designVoltage = 0
}
if ($batteryState) {
    $battery.present = $true
    $battery.name = TextOrEmpty $batteryState.Name
    $battery.chargePercent = if ($batteryState.EstimatedChargeRemaining) { [int]$batteryState.EstimatedChargeRemaining } else { 0 }
    $battery.status = TextOrEmpty $batteryState.Status
    $battery.designVoltage = if ($batteryState.DesignVoltage) { [int]$batteryState.DesignVoltage } else { 0 }
}
try {
    Add-Type -AssemblyName System.Windows.Forms
    $powerStatus = [System.Windows.Forms.SystemInformation]::PowerStatus
    if ($powerStatus.PowerLineStatus -eq [System.Windows.Forms.PowerLineStatus]::Online) { $battery.powerSource = "交流电源" }
    elseif ($powerStatus.PowerLineStatus -eq [System.Windows.Forms.PowerLineStatus]::Offline) { $battery.powerSource = "电池供电" }
    else { $battery.powerSource = "未知" }
    if ($powerStatus.BatteryLifePercent -ge 0 -and $powerStatus.BatteryLifePercent -le 1) {
        $battery.chargePercent = [int][Math]::Round($powerStatus.BatteryLifePercent * 100)
    }
} catch {
    $battery.powerSource = "未知"
}

$plan = powercfg /getactivescheme 2>$null | Out-String
$planName = ""
if ($plan -match "\(([^)\r\n]+)\)\s*$") { $planName = $Matches[1].Trim() }
$planDetail = powercfg /q SCHEME_CURRENT 2>$null | Out-String
# The timeouts only describe the machine while it runs on the current source.
$onBattery = ($battery.powerSource -eq "电池供电")
$power = [ordered]@{
    scheme = $planName
    displayTimeout = PowerTimeout $planDetail "3c0bc021-c8a8-4e07-a973-6b14cbcb2b7e" $onBattery
    sleepTimeout = PowerTimeout $planDetail "29f6c1db-86da-48c5-9fdb-f2b67b1f44da" $onBattery
}
EmitSection "power" ([ordered]@{ battery = $battery; power = $power })

$secureBoot = "不支持或未知"
try {
    $enabled = Confirm-SecureBootUEFI -ErrorAction Stop
    $secureBoot = SecurityText $enabled "已启用" "未启用"
} catch {
    $secureBoot = "不支持或未知"
}

$tpm = "无法读取"
$tpmVersion = ""
try {
    $tpmState = Get-Tpm -ErrorAction Stop
    if ($tpmState.TpmPresent) {
        $tpm = if ($tpmState.TpmReady) { "已就绪" } else { "已检测到，未就绪" }
        $tpmVersion = TextOrEmpty $tpmState.ManufacturerVersion
    } else {
        $tpm = "未检测到"
    }
} catch {
    $tpm = "无法读取"
}

$defender = "无法读取"
$defenderRealtime = "无法读取"
$defenderEngine = ""
$signatureVersion = ""
$signatureUpdated = ""
$lastScan = ""
try {
    $mp = Get-MpComputerStatus -ErrorAction Stop
    $defender = SecurityText $mp.AntivirusEnabled "已启用" "未启用"
    $defenderRealtime = SecurityText $mp.RealTimeProtectionEnabled "已启用" "未启用"
    $defenderEngine = TextOrEmpty $mp.AMEngineVersion
    $signatureVersion = TextOrEmpty $mp.AntivirusSignatureVersion
    $signatureUpdated = DateIso $mp.AntivirusSignatureLastUpdated
    $lastScan = DateIso $mp.QuickScanEndTime
} catch {
    $defender = "无法读取"
    $defenderRealtime = "无法读取"
}

$firewall = "无法读取"
try {
    $profiles = @(Get-NetFirewallProfile -ErrorAction Stop)
    $enabledProfiles = @($profiles | Where-Object { $_.Enabled -eq $true }).Count
    $firewall = "$enabledProfiles/$($profiles.Count) 个配置文件已启用"
} catch {
    $firewall = "无法读取"
}

$bitlocker = "无法读取"
try {
    $systemVolume = Get-BitLockerVolume -MountPoint $env:SystemDrive -ErrorAction Stop
    $bitlocker = TextOrEmpty $systemVolume.ProtectionStatus
    if ($bitlocker -eq "On") { $bitlocker = "系统盘已加密" }
    elseif ($bitlocker -eq "Off") { $bitlocker = "系统盘未加密" }
} catch {
    $bitlocker = "无法读取"
}

$userControl = "无法读取"
try {
    $enableLua = (Get-ItemProperty "HKLM:\SOFTWARE\Microsoft\Windows\CurrentVersion\Policies\System" -ErrorAction Stop).EnableLUA
    if ($enableLua -eq 1) { $userControl = "已启用" }
    elseif ($enableLua -eq 0) { $userControl = "未启用" }
} catch {
    $userControl = "无法读取"
}

$virtualization = if ($computer.HypervisorPresent) { "已启用" } else { "未检测到" }
EmitSection "security" ([ordered]@{
    security = [ordered]@{
        secureBoot = $secureBoot
        tpm = $tpm
        tpmVersion = $tpmVersion
        defender = $defender
        defenderRealtime = $defenderRealtime
        defenderEngine = $defenderEngine
        signatureVersion = $signatureVersion
        signatureUpdated = $signatureUpdated
        lastScan = $lastScan
        firewall = $firewall
        bitLocker = $bitlocker
        virtualization = $virtualization
        userControl = $userControl
    }
})
`
