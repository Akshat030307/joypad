package agent

import (
	"strings"
	"testing"
	"time"
)

func TestCommandPowerShell(t *testing.T) {
	b, _ := box(t)
	commandTimeout = 3 * time.Second
	defer func() { commandTimeout = 2 * time.Minute }()
	out, err := do(t, b, "run_command", map[string]any{"command": "Write-Output hello; exit 3"})
	if err != nil || !strings.Contains(out, "hello") || !strings.Contains(out, "[exit code 3]") {
		t.Errorf("%v %q", err, out)
	}
	if out, _ = do(t, b, "run_command", map[string]any{"command": "Start-Sleep 30"}); !strings.Contains(out, "stopped after") {
		t.Errorf("got %q", out)
	}
}
