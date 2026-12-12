//go:build windows

package systemconfig

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// runPowerShell uses the inbox Windows PowerShell 5.1 so the tool does not
// depend on PowerShell 7 being installed on the user's computer.
func runPowerShell(ctx context.Context, script string) ([]byte, error) {
	cmd, cleanup, err := powerShellCommand(ctx, script)
	if err != nil {
		return nil, err
	}
	defer cleanup()
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return nil, context.Canceled
		}
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = err.Error()
		}
		return nil, fmt.Errorf("Windows PowerShell 执行失败：%s", detail)
	}
	return stdout.Bytes(), nil
}

// runPowerShellLines streams stdout one line at a time. The Windows
// inventory script emits fixed markers, so sections become visible while the
// remaining probes are still running.
func runPowerShellLines(ctx context.Context, script string, handle func(string) error) error {
	cmd, cleanup, err := powerShellCommand(ctx, script)
	if err != nil {
		return err
	}
	defer cleanup()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("打开 PowerShell 输出失败：%w", err)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("启动 Windows PowerShell 失败：%w", err)
	}

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64<<10), 16<<20)
	for scanner.Scan() {
		if err := handle(scanner.Text()); err != nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
			return err
		}
	}
	scanErr := scanner.Err()
	waitErr := cmd.Wait()
	if errors.Is(ctx.Err(), context.Canceled) {
		return context.Canceled
	}
	if scanErr != nil {
		return fmt.Errorf("读取 PowerShell 输出失败：%w", scanErr)
	}
	if waitErr != nil {
		detail := strings.TrimSpace(stderr.String())
		if detail == "" {
			detail = waitErr.Error()
		}
		return fmt.Errorf("Windows PowerShell 执行失败：%s", detail)
	}
	return nil
}

// powerShellCommand prepares a Windows PowerShell 5.1 invocation.
//
// The inventory script is long, so it is written to a temporary file instead
// of being passed as an encoded command: the Windows command line limit is
// far below the size of the encoded script.
func powerShellCommand(ctx context.Context, script string) (*exec.Cmd, func(), error) {
	executable := filepath.Join(
		os.Getenv("SystemRoot"),
		"System32",
		"WindowsPowerShell",
		"v1.0",
		"powershell.exe",
	)
	if _, err := os.Stat(executable); err != nil {
		found, lookupErr := exec.LookPath("powershell.exe")
		if lookupErr != nil {
			return nil, func() {}, errors.New("未找到 Windows PowerShell 5.1")
		}
		executable = found
	}
	// Force UTF-8 stdout before converting the result to JSON. The script
	// file carries a byte order mark so PowerShell 5.1 reads Chinese text
	// as UTF-8 instead of the system code page.
	script = "$OutputEncoding = New-Object System.Text.UTF8Encoding $false\n" +
		"[Console]::OutputEncoding = $OutputEncoding\n" +
		script
	path, err := writeScriptFile(script)
	if err != nil {
		return nil, func() {}, err
	}
	cleanup := func() { _ = os.Remove(path) }
	cmd := exec.CommandContext(
		ctx,
		executable,
		"-NoLogo",
		"-NoProfile",
		"-NonInteractive",
		"-ExecutionPolicy",
		"Bypass",
		"-File",
		path,
	)
	cmd.Env = append(os.Environ(), "NO_COLOR=1")
	return cmd, cleanup, nil
}

// writeScriptFile stores the script in the temporary directory of the
// current user and marks it as UTF-8 for Windows PowerShell 5.1.
func writeScriptFile(script string) (string, error) {
	dir := os.TempDir()
	file, err := os.CreateTemp(dir, "opentools-*.ps1")
	if err != nil {
		return "", fmt.Errorf("创建临时脚本失败：%w", err)
	}
	defer file.Close()
	header := []byte{0xEF, 0xBB, 0xBF}
	if _, err := file.Write(header); err != nil {
		return "", fmt.Errorf("写入临时脚本失败：%w", err)
	}
	// The Go string already holds UTF-8 text; the BOM tells PowerShell
	// 5.1 to read the file as UTF-8 instead of the system code page.
	if _, err := file.Write([]byte(script)); err != nil {
		return "", fmt.Errorf("写入临时脚本失败：%w", err)
	}
	return file.Name(), nil
}
