package agy

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
)

// ACP can run built-ins without requesting approval. Only the native process
// has an allowlist. No prompt content is interpolated into a hook command.
func toolGuard(native bool) []byte {
	command := `printf '%s' '{"decision":"deny","reason":"Only the client can execute tools."}'`
	if native {
		command = "nc gate"
	} else if runtime.GOOS == "windows" {
		command = "nc deny"
	}
	hook := map[string]any{"type": "command", "command": command, "timeout": 10}
	rules := []any{map[string]any{"matcher": "*", "hooks": []any{hook}}}
	data, _ := json.Marshal(map[string]any{"relay-client-tools": map[string]any{"PreToolUse": rules}})
	return data
}

func guardedWorkdir(native bool) (string, error) {
	dir, err := os.MkdirTemp("", "agy-cliproxyapi-provider-acp-*")
	if err != nil {
		return "", err
	}
	if err = os.Mkdir(filepath.Join(dir, ".agents"), 0700); err == nil {
		err = os.WriteFile(filepath.Join(dir, ".agents", "hooks.json"), toolGuard(native), 0600)
	}
	if err == nil && (native || runtime.GOOS == "windows") {
		name := "nc"
		if runtime.GOOS == "windows" {
			name += ".exe"
		}
		if len(relayBinary) == 0 {
			err = errors.New("MCP relay is missing; build with make build")
		} else {
			err = os.WriteFile(filepath.Join(dir, name), relayBinary, 0700)
		}
	}
	if err != nil {
		_ = os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

// Check before every prompt, including repairs, segmented input and resident
// reuse. A missing guard must not silently turn into an unguarded request.
func (c *acpClient) checkGuard() error {
	dir := c.guardDir
	if c.mcp != nil {
		dir = c.mcp.dir
	}
	if dir == "" {
		return errors.New("missing private ACP working directory")
	}
	raw, err := os.ReadFile(filepath.Join(dir, ".agents", "hooks.json"))
	if err != nil || !bytes.Equal(raw, toolGuard(c.mcp != nil)) {
		return errors.New("ACP tool isolation is unavailable")
	}
	return nil
}
