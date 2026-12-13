package filter

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type auditTranscript struct {
	path      string
	shellOnly bool
}

// shellTranscripts runs only for an explicitly selected transcript tree.
// WalkDir never follows symlinks. Antigravity's own log tree is handled by
// the original parser, so the same session cannot be counted twice.
func shellTranscripts(root string, audit *AgentUsageAudit) []auditTranscript {
	var sources []auditTranscript
	_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			if audit.Readable && !os.IsNotExist(err) {
				audit.Readable = false
				audit.UnreadablePath = root
			}
			return nil
		}
		if entry.IsDir() {
			if path != root && (entry.Name() == ".system_generated" || IsSensitivePath(path)) {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.Type().IsRegular() && filepath.Ext(path) == ".jsonl" && !IsSensitivePath(path) {
			sources = append(sources, auditTranscript{path: path, shellOnly: true})
		}
		return nil
	})
	return sources
}

// Decode only actual shell tool calls. Do not retain prompts, tool output,
// assistant text, or other event payloads in the audit records.
func decodeShellEvent(line []byte, cutoff time.Time) transcriptLine {
	var event struct {
		Type      string
		Timestamp string
		Cwd       string
		Payload   struct {
			Type      string
			Name      string
			Arguments json.RawMessage
		}
		Message struct {
			Role    string
			Content []struct {
				Type  string
				Name  string
				Input json.RawMessage
			}
		}
	}
	var rec transcriptLine
	if json.Unmarshal(line, &event) != nil {
		return rec
	}
	if ts, err := time.Parse(time.RFC3339Nano, event.Timestamp); err == nil && ts.Before(cutoff) {
		return rec
	}

	rec.Type = "PLANNER_RESPONSE"
	appendCommand := func(raw json.RawMessage) {
		// Codex serializes function arguments as a JSON string. Claude Code
		// stores the input object directly.
		if len(raw) > 0 && raw[0] == '"' {
			var encoded string
			if json.Unmarshal(raw, &encoded) != nil {
				return
			}
			raw = []byte(encoded)
		}
		var args map[string]any
		if json.Unmarshal(raw, &args) != nil {
			return
		}
		_, command := extractCommandFromArgs(args)
		if argv, ok := args["command"].([]any); ok {
			command = transcriptCommand(argv)
		}
		if strings.TrimSpace(command) == "" {
			return
		}
		cwd, _ := args["workdir"].(string)
		if cwd == "" {
			cwd, _ = args["cwd"].(string)
		}
		if cwd == "" {
			cwd = event.Cwd
		}
		rec.ToolCalls = append(rec.ToolCalls, transcriptToolCall{
			Name: "run_command",
			Args: map[string]any{"CommandLine": command, "Cwd": cwd},
		})
	}
	switch event.Type {
	case "response_item":
		if event.Payload.Type == "function_call" && isShellToolName(event.Payload.Name) {
			appendCommand(event.Payload.Arguments)
		}
	case "assistant":
		if event.Message.Role == "" || event.Message.Role == "assistant" {
			for _, block := range event.Message.Content {
				if block.Type == "tool_use" && block.Name == "Bash" {
					appendCommand(block.Input)
				}
			}
		}
	}
	return rec
}

// Older Codex shell events use argv instead of a command string.
func transcriptCommand(argv []any) string {
	words := make([]string, len(argv))
	for i, arg := range argv {
		s, ok := arg.(string)
		if !ok {
			return ""
		}
		words[i] = shellQuoteWord(s)
	}
	if len(argv) >= 3 && (argv[1] == "-c" || argv[1] == "-lc") {
		switch filepath.Base(argv[0].(string)) {
		case "sh", "bash", "zsh":
			return argv[2].(string)
		}
	}
	return strings.Join(words, " ")
}
