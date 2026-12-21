package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

// executeAction runs once, outside the model's retry loop. The helper compares
// the staged action against the unannotated user request before any write.
func executeAction(ctx context.Context, instruction string, p drawerProposal) string {
	const unavailable = "The local action helper is unavailable. Nothing changed."
	const uncertain = "I couldn't verify the outcome. Check the target before retrying."
	home, err := os.UserHomeDir()
	if err != nil || !filepath.IsAbs(home) || ctx.Err() != nil {
		return unavailable
	}
	body, err := json.Marshal(struct {
		Operation   string         `json:"operation"`
		Instruction string         `json:"instruction"`
		Proposal    drawerProposal `json:"proposal"`
	}{"execute", instruction, p})
	if err != nil {
		return unavailable
	}
	ctx, cancel := context.WithTimeout(ctx, 55*time.Second)
	defer cancel()
	helper := filepath.Join(home, ".local/libexec/quick-zarl/quick-action.py")
	cmd := exec.CommandContext(ctx, "/usr/bin/python3", "-I", "-B", helper)
	cmd.Env = []string{"HOME=" + home, "PATH=/usr/bin:/bin", "PYTHONNOUSERSITE=1", "PYTHONDONTWRITEBYTECODE=1"}
	for _, key := range []string{"XDG_RUNTIME_DIR", "DANKCAL_SOCKET", "TZ"} {
		if v, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+v)
		}
	}
	// Cancellation must also stop the helper's Home Assistant subprocess.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.Stdin = bytes.NewReader(body)
	pipe, err := cmd.StdoutPipe()
	if err != nil || cmd.Start() != nil {
		return unavailable
	}
	const limit = 4096
	data, err := io.ReadAll(io.LimitReader(pipe, limit+1))
	if err != nil || len(data) > limit {
		cancel()
	}
	var result struct {
		OK    *bool  `json:"ok"`
		Label string `json:"label"`
	}
	if cmd.Wait() != nil || ctx.Err() != nil || json.Unmarshal(data, &result) != nil || result.OK == nil || result.Label == "" {
		return uncertain
	}
	return result.Label
}
