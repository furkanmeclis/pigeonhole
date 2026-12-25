package control

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// RuntimeFile is the file (in the data directory) where `serve` publishes its ports.
const RuntimeFile = "runtime.json"

// Runtime describes a running `pigeonholed serve`.
type Runtime struct {
	MCPPort     int    `json:"mcp_port"`
	ControlPort int    `json:"control_port"`
	PID         int    `json:"pid"`
	Version     string `json:"version"`
}

// ErrNotRunning means no live `pigeonholed serve` was found.
var ErrNotRunning = errors.New("Pigeonhole is not running")

// WriteRuntime atomically writes home/runtime.json with mode 0600.
func WriteRuntime(home string, rt Runtime) error {
	b, err := json.Marshal(rt)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(home, ".runtime-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name) // no-op after a successful rename
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, filepath.Join(home, RuntimeFile))
}

// RemoveRuntime deletes home/runtime.json (errors ignored).
func RemoveRuntime(home string) { _ = os.Remove(filepath.Join(home, RuntimeFile)) }

// ReadRuntime reads home/runtime.json. ErrNotRunning if it is missing, malformed or names a
// process that no longer exists.
func ReadRuntime(home string) (Runtime, error) {
	b, err := os.ReadFile(filepath.Join(home, RuntimeFile))
	if errors.Is(err, os.ErrNotExist) {
		return Runtime{}, ErrNotRunning
	}
	if err != nil {
		return Runtime{}, err
	}
	var rt Runtime
	if err := json.Unmarshal(b, &rt); err != nil || rt.MCPPort <= 0 || rt.MCPPort > 65535 {
		return Runtime{}, ErrNotRunning
	}
	if rt.PID > 0 {
		if !processExists(rt.PID) {
			return Runtime{}, ErrNotRunning
		}
	}
	return rt, nil
}

// MCPEndpoint is the MCP URL for a runtime.
func (rt Runtime) MCPEndpoint() string { return fmt.Sprintf("http://127.0.0.1:%d/mcp", rt.MCPPort) }
