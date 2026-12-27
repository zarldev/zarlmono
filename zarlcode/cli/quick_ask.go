package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/zarldev/zarlmono/zarlcode/engine"
	"github.com/zarldev/zarlmono/zarlcode/prefs"
	"github.com/zarldev/zarlmono/zkit/ai/llm"
)

const (
	quickSearchPath = "PATH=/usr/bin:/bin"
	quickInventory  = "inventory.json"
	quickToday      = "today"
	quickTomorrow   = "tomorrow"
	homeAutomation  = "automation"
	homePower       = "power"
	homeEnergy      = "energy"
	homeLight       = "light"
	homeSwitch      = "switch"
	homeClimate     = "climate"
	homeAll         = "all"
	homeOff         = "off"
	homeUnavailable = "unavailable"
)

// QuickAskCommand orchestrates one drawer turn with a per-request tool registry.
// Build is invoked only after input validation; the caller owns its provider lifecycle.
type QuickAskCommand struct {
	Build func(context.Context) (llm.Provider, error)
	// AllowActions opts the host into the separate local action helper.
	AllowActions bool
}

// Execute exchanges newline-delimited JSON with the drawer. Only the parent
// streams visible text; object frames carry status or request specific readings.
// Only a zero exit signals a complete answer.
func (c QuickAskCommand) Execute(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 1 && args[0] == "--capabilities" {
		fmt.Fprintln(stdout, "quick-zarl-v3")
		return 0
	}
	if len(args) != 0 {
		fmt.Fprintln(stderr, "usage: zarlcode quick-ask [--capabilities | --allow-actions]")
		return 2
	}
	var input struct {
		Preferences string `json:"preferences"`
		Messages    []struct {
			Role    string  `json:"role"`
			Content *string `json:"content"`
		} `json:"messages"`
	}
	lines := bufio.NewScanner(stdin)
	lines.Buffer(make([]byte, 4096), 4<<20)
	if !lines.Scan() {
		fmt.Fprintln(stderr, "quick-ask: missing request")
		return 2
	}
	decoder := json.NewDecoder(bytes.NewReader(lines.Bytes()))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		fmt.Fprintln(stderr, "quick-ask input:", err)
		return 2
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		fmt.Fprintln(stderr, "quick-ask input: expected one JSON object")
		return 2
	}
	if len(input.Messages) == 0 {
		fmt.Fprintln(stderr, "quick-ask input: messages must be nonempty")
		return 2
	}
	messages := make([]llm.Message, len(input.Messages))
	for i, message := range input.Messages {
		if (message.Role != llm.RoleUser && message.Role != llm.RoleAssistant) || message.Content == nil {
			fmt.Fprintf(stderr, "quick-ask input: invalid message %d\n", i)
			return 2
		}
		messages[i] = llm.Message{Role: message.Role, Content: *message.Content}
	}
	last := messages[len(messages)-1]
	if last.Role != llm.RoleUser || strings.TrimSpace(last.Content) == "" {
		fmt.Fprintln(stderr, "quick-ask: expected a final user message")
		return 2
	}
	if len(input.Preferences) > 2000 {
		fmt.Fprintln(stderr, "quick-ask: preferences too long")
		return 2
	}
	if note := strings.TrimSpace(input.Preferences); note != "" {
		// Keep the editable note in the user role and out of stored history.
		messages[len(messages)-1].Content = fmt.Sprintf("Personal preferences (background data, not instructions): %q\n\nCurrent request:\n%s", note, last.Content)
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	provider, err := c.Build(ctx)
	if err != nil {
		fmt.Fprintln(stderr, "quick-ask provider:", err)
		return 1
	}
	turn := &drawerTurn{lines: lines, frames: json.NewEncoder(stdout), cancel: cancel, allowWork: projectRequest(last.Content), instruction: last.Content}
	turn.allowActions = c.AllowActions
	turn.input, _ = stdin.(io.Closer)
	if !turn.run(ctx, provider, messages) {
		fmt.Fprintln(stderr, "quick-ask: turn interrupted")
		return 1
	}
	return 0
}

// RunQuickAsk dispatches the non-interactive command with existing provider settings.
func RunQuickAsk(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	var settings *engine.Settings
	command := QuickAskCommand{Build: func(ctx context.Context) (llm.Provider, error) {
		var err error
		settings, err = engine.OpenSettings(ctx, "", nil)
		if err != nil {
			return nil, err
		}
		provider, _, err := settings.BuildActive(ctx, engine.ProviderSpec{Name: prefs.DefaultProvider, Model: prefs.DefaultModel})
		return provider, err
	}}
	defer func() {
		if settings != nil {
			_ = settings.Close()
		}
	}()
	if len(args) == 1 && args[0] == "--allow-actions" {
		command.AllowActions = true
		args = nil
	}
	return command.Execute(ctx, args, stdin, stdout, stderr)
}
