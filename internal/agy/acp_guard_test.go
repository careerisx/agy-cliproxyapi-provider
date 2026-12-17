package agy

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestPromptGuard(t *testing.T) {
	cfg, _, _, log := setupFakeACP(t)
	cfg.ACPToolTransport = "prompt"
	cfg.DangerouslySkipPermissions = true
	c, err := acquireACP(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if c.guardDir == "" || c.guardDir == cfg.Workdir || c.cmd.Dir != c.guardDir || slices.Contains(c.cmd.Args, "--dangerously-skip-permissions") || !slices.Contains(c.cmd.Args, "--include-default-customizations=false") {
		t.Fatal("unsafe prompt process configuration")
	}
	hooks := filepath.Join(c.guardDir, ".agents", "hooks.json")
	data, err := os.ReadFile(hooks)
	if err != nil {
		t.Fatal(err)
	}
	var config map[string]struct {
		PreToolUse []struct {
			Matcher string
			Hooks   []struct{ Command string }
		}
	}
	if json.Unmarshal(data, &config) != nil {
		t.Fatal("invalid guard")
	}
	rule := config["relay-client-tools"].PreToolUse[0]
	if rule.Matcher != "*" {
		t.Fatal("guard must cover all local tools")
	}
	cmd := exec.Command("/bin/sh", "-c", rule.Hooks[0].Command)
	cmd.Stdin = strings.NewReader(`{"toolCall":{"name":"read_file"}}`)
	out, err := cmd.Output()
	var decision struct{ Decision string }
	if err != nil || json.Unmarshal(out, &decision) != nil || decision.Decision != "deny" {
		t.Fatal("prompt hook failed to deny")
	}
	if err := os.Remove(hooks); err != nil {
		t.Fatal(err)
	}
	if _, err := c.call(context.Background(), "session/prompt", map[string]any{}); err == nil {
		t.Fatal("missing prompt guard silently accepted")
	}
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatal("unguarded prompt reached process")
	}
}
