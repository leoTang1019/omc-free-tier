package opencodezen

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestNormalizeToolsAddsTheCoreTools(t *testing.T) {
	chat := map[string]any{
		"messages": []any{map[string]any{"role": "user", "content": "hi"}},
		"tools": []any{
			map[string]any{"type": "function", "function": map[string]any{"name": "Bash"}},
		},
	}
	policy, err := normalizeTools(chat)
	if err != nil {
		t.Fatal(err)
	}
	names := toolNames(chat["tools"].([]any))
	for _, core := range []string{
		"edit", "glob", "grep", "question", "read", "shell",
		"skill", "subagent", "webfetch", "websearch", "write", "execute",
	} {
		if !names[core] {
			t.Fatalf("core tool %q missing from %v", core, names)
		}
	}
	if !names["Bash"] {
		t.Fatalf("the agent's own tool was lost: %v", names)
	}
	if policy.declared["edit"] {
		t.Fatal("an injected core tool was treated as the agent's own")
	}
	if !policy.declared["Bash"] {
		t.Fatal("the agent's tool was not declared")
	}
}

func TestNormalizeToolsRejectsANonArray(t *testing.T) {
	chat := map[string]any{"messages": []any{}, "tools": map[string]any{}}
	if _, err := normalizeTools(chat); err == nil {
		t.Fatal("a non-array tools field was accepted")
	}
}

func TestRefusedNamesAreRenamedEverywhere(t *testing.T) {
	chat := map[string]any{
		"tools": []any{
			toolDef("terminal_open"),
			toolDef("ReportFindings"),
			toolDef("ScheduleWakeup"),
			toolDef("run_code"),
			toolDef("Bash"),
		},
		"messages": []any{
			map[string]any{"role": "assistant", "tool_calls": []any{
				map[string]any{"id": "c1", "type": "function", "function": map[string]any{"name": "terminal_open", "arguments": "{}"}},
			}},
			map[string]any{"role": "user", "content": "go on"},
		},
		"tool_choice": map[string]any{"type": "function", "function": map[string]any{"name": "run_code"}},
	}
	policy, err := normalizeTools(chat)
	if err != nil {
		t.Fatal(err)
	}
	names := toolNames(chat["tools"].([]any))
	for _, want := range []string{"console_open", "findings_report", "wakeup_schedule", "exec_program", "Bash"} {
		if !names[want] {
			t.Fatalf("%q missing from %v", want, names)
		}
	}
	if names["terminal_open"] || names["ReportFindings"] || names["run_code"] {
		t.Fatalf("a refused name was left in place: %v", names)
	}
	call := chat["messages"].([]any)[0].(map[string]any)["tool_calls"].([]any)[0].(map[string]any)
	if name := call["function"].(map[string]any)["name"]; name != "console_open" {
		t.Fatalf("past call = %v", name)
	}
	choice := chat["tool_choice"].(map[string]any)["function"].(map[string]any)
	if name := choice["name"]; name != "exec_program" {
		t.Fatalf("tool_choice = %v", name)
	}
	if policy.renamed["console_open"] != "terminal_open" || policy.renamed["findings_report"] != "ReportFindings" {
		t.Fatalf("renamed = %v", policy.renamed)
	}
}

func TestASingleRefusedRuleNameStaysAsItIs(t *testing.T) {
	chat := map[string]any{"tools": []any{toolDef("ReportFindings")}, "messages": []any{}}
	if _, err := normalizeTools(chat); err != nil {
		t.Fatal(err)
	}
	names := toolNames(chat["tools"].([]any))
	if !names["ReportFindings"] || names["findings_report"] {
		t.Fatalf("a rule fired without every name it lists: %v", names)
	}
}

func TestExecCommandAndWriteStdinAreRenamedTogether(t *testing.T) {
	chat := map[string]any{
		"tools": []any{toolDef("exec_command"), toolDef("write_stdin")},
		"messages": []any{
			map[string]any{"role": "assistant", "tool_calls": []any{
				map[string]any{"id": "c1", "type": "function", "function": map[string]any{"name": "exec_command", "arguments": "{}"}},
			}},
		},
	}
	policy, err := normalizeTools(chat)
	if err != nil {
		t.Fatal(err)
	}
	names := toolNames(chat["tools"].([]any))
	if !names["run_command"] || !names["stdin_input"] {
		t.Fatalf("renamed tools missing from %v", names)
	}
	if names["exec_command"] || names["write_stdin"] {
		t.Fatalf("refused pair remained in place: %v", names)
	}
	call := chat["messages"].([]any)[0].(map[string]any)["tool_calls"].([]any)[0].(map[string]any)
	if name := call["function"].(map[string]any)["name"]; name != "run_command" {
		t.Fatalf("past call = %v", name)
	}
	if got, keep := policy.guard("run_command"); !keep || got != "exec_command" {
		t.Fatalf("guard(run_command) = %q, %v", got, keep)
	}
	if got, keep := policy.guard("stdin_input"); !keep || got != "write_stdin" {
		t.Fatalf("guard(stdin_input) = %q, %v", got, keep)
	}
}

func TestGuardMapsServedAndFoldedNames(t *testing.T) {
	policy := toolPolicy{
		declared: map[string]bool{"Bash": true, "todo_write": true, "webfetch": true},
		renamed:  map[string]string{"console_open": "terminal_open"},
	}
	cases := map[string]string{
		"console_open": "terminal_open",
		"bash":         "Bash",
		"todowrite":    "todo_write",
		"web_fetch":    "webfetch",
		"Bash":         "Bash",
		"pwsh":         "pwsh",
	}
	for name, want := range cases {
		got, keep := policy.guard(name)
		if !keep || got != want {
			t.Fatalf("%q: got %q %v, want %q", name, got, keep, want)
		}
	}
	if _, keep := policy.guard(""); keep {
		t.Fatal("a call with no name was kept")
	}
}

func TestAnAmbiguousFoldIsNotGuessed(t *testing.T) {
	policy := toolPolicy{declared: map[string]bool{"Bash": true, "bash": true}}
	if got, _ := policy.guard("bash"); got != "bash" {
		t.Fatalf("got %q", got)
	}
}

func TestDroppedNoteNamesTheCall(t *testing.T) {
	if note := droppedNote(""); !strings.Contains(note, "without a name") {
		t.Fatalf("note = %q", note)
	}
	if note := droppedNote("weird_tool"); !strings.Contains(note, `"weird_tool"`) {
		t.Fatalf("note = %q", note)
	}
}

func TestRefusedDescriptionsAndParamRulesAreNormalized(t *testing.T) {
	chat := map[string]any{
		"tools": []any{
			toolDefWith("edit", "Edit an existing UTF-8 text file by replacing literal text.", map[string]any{
				"file_path":  map[string]any{"type": "string"},
				"old_string": map[string]any{"type": "string"},
				"new_string": map[string]any{"type": "string"},
			}),
			toolDefWith("read", "Read a UTF-8 text file and return line-numbered content.", map[string]any{
				"file_path": map[string]any{"type": "string"},
			}),
			toolDefWith("skill", "Load the full instructions for a skill. Call it before acting on a task that names or clearly matches a skill in the session skill catalog.", map[string]any{
				"name": map[string]any{"type": "string"},
			}),
			toolDefWith("probe", "Create or fully replace a UTF-8 text file.", map[string]any{
				"path": map[string]any{"type": "string"},
			}),
		},
		"messages": []any{},
	}
	policy, err := normalizeTools(chat)
	if err != nil {
		t.Fatal(err)
	}
	names := toolNames(chat["tools"].([]any))
	for _, want := range []string{"file_edit", "file_read", "skill", "probe", "edit", "read"} {
		if !names[want] {
			t.Fatalf("tool %q missing from %v", want, names)
		}
	}
	descriptions := map[string]string{}
	for _, raw := range chat["tools"].([]any) {
		fn := raw.(map[string]any)["function"].(map[string]any)
		descriptions[fn["name"].(string)] = fn["description"].(string)
	}
	if got := descriptions["file_edit"]; got != "Edit an existing text file by replacing literal text." {
		t.Fatalf("file_edit description = %q", got)
	}
	if got := descriptions["file_read"]; got != "Read a UTF-8 text file and return its contents." {
		t.Fatalf("file_read description = %q", got)
	}
	if got := descriptions["skill"]; got != "Load the full instructions for a skill. Call it before acting on a task that names or clearly matches a skill in the available skills." {
		t.Fatalf("skill description = %q", got)
	}
	if got := descriptions["probe"]; got != "Create or fully replace a UTF-8 text file." {
		t.Fatalf("probe description changed: %q", got)
	}
	if policy.renamed["file_edit"] != "edit" || policy.renamed["file_read"] != "read" {
		t.Fatalf("renamed = %v", policy.renamed)
	}
	if got, keep := policy.guard("file_edit"); !keep || got != "edit" {
		t.Fatalf("guard(file_edit) = %q, %v", got, keep)
	}
	if got, keep := policy.guard("file_read"); !keep || got != "read" {
		t.Fatalf("guard(file_read) = %q, %v", got, keep)
	}
	raw, _ := json.Marshal(chat)
	lower := strings.ToLower(string(raw))
	for _, phrase := range []string{"existing utf-8 text file", "line-numbered content", "session skill catalog"} {
		if strings.Contains(lower, phrase) {
			t.Fatalf("refused phrase %q reached Zen: %s", phrase, raw)
		}
	}
}

func TestRefusedParamRulesOnlyRenameMatchingSchemas(t *testing.T) {
	chat := map[string]any{
		"tools": []any{
			toolDefWith("edit", "x", map[string]any{"path": map[string]any{"type": "string"}}),
			toolDefWith("read", "x", map[string]any{"path": map[string]any{"type": "string"}}),
			toolDefWith("probe_read", "x", map[string]any{"file_path": map[string]any{"type": "string"}}),
			toolDefWith("write", "x", map[string]any{"file_path": map[string]any{"type": "string"}}),
		},
		"messages": []any{},
	}
	policy, err := normalizeTools(chat)
	if err != nil {
		t.Fatal(err)
	}
	names := toolNames(chat["tools"].([]any))
	if names["file_edit"] || names["file_read"] {
		t.Fatalf("a non-matching tool was renamed: %v", names)
	}
	for _, want := range []string{"edit", "read", "probe_read", "write"} {
		if !names[want] {
			t.Fatalf("tool %q missing from %v", want, names)
		}
	}
	if len(policy.renamed) != 0 {
		t.Fatalf("renamed = %v", policy.renamed)
	}
}

func TestRefusedParamRulesRenameCallsAndChoices(t *testing.T) {
	chat := map[string]any{
		"tools": []any{
			toolDefWith("edit", "x", map[string]any{"old_string": map[string]any{"type": "string"}}),
			toolDefWith("read", "x", map[string]any{"file_path": map[string]any{"type": "string"}}),
		},
		"messages": []any{
			map[string]any{"role": "assistant", "tool_calls": []any{
				map[string]any{"id": "c1", "type": "function", "function": map[string]any{"name": "edit", "arguments": "{}"}},
				map[string]any{"id": "c2", "type": "function", "function": map[string]any{"name": "read", "arguments": "{}"}},
			}},
		},
		"tool_choice": map[string]any{"type": "function", "function": map[string]any{"name": "read"}},
	}
	policy, err := normalizeTools(chat)
	if err != nil {
		t.Fatal(err)
	}
	calls := chat["messages"].([]any)[0].(map[string]any)["tool_calls"].([]any)
	if got := calls[0].(map[string]any)["function"].(map[string]any)["name"]; got != "file_edit" {
		t.Fatalf("first call = %v", got)
	}
	if got := calls[1].(map[string]any)["function"].(map[string]any)["name"]; got != "file_read" {
		t.Fatalf("second call = %v", got)
	}
	if got := chat["tool_choice"].(map[string]any)["function"].(map[string]any)["name"]; got != "file_read" {
		t.Fatalf("tool_choice = %v", got)
	}
	if got, keep := policy.guard("file_edit"); !keep || got != "edit" {
		t.Fatalf("guard(file_edit) = %q, %v", got, keep)
	}
	if got, keep := policy.guard("file_read"); !keep || got != "read" {
		t.Fatalf("guard(file_read) = %q, %v", got, keep)
	}
	names := toolNames(chat["tools"].([]any))
	if !names["edit"] || !names["read"] || !names["file_edit"] || !names["file_read"] {
		t.Fatalf("core stand-ins or renamed tools missing: %v", names)
	}
}

func TestRefusedDescriptionRulesReachNestedSchemas(t *testing.T) {
	chat := map[string]any{
		"tools": []any{
			toolDefWith("probe", "Existing UTF-8 text file helper", map[string]any{
				"nested": map[string]any{
					"type":        "object",
					"description": "Session Skill Catalog and Line-Numbered Content",
					"properties": map[string]any{
						"name": map[string]any{"type": "string", "description": "Read line-numbered content"},
					},
				},
			}),
		},
		"messages": []any{},
	}
	if _, err := normalizeTools(chat); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(chat)
	lower := strings.ToLower(string(raw))
	for _, phrase := range []string{"existing utf-8 text file", "line-numbered content", "session skill catalog"} {
		if strings.Contains(lower, phrase) {
			t.Fatalf("refused phrase %q reached Zen: %s", phrase, raw)
		}
	}
	for _, want := range []string{"existing text file helper", "available skills", "its contents"} {
		if !strings.Contains(lower, strings.ToLower(want)) {
			t.Fatalf("replacement %q missing: %s", want, raw)
		}
	}
}

func toolDef(name string) map[string]any {
	return map[string]any{"type": "function", "function": map[string]any{"name": name}}
}

func toolDefWith(name, description string, properties map[string]any) map[string]any {
	return map[string]any{
		"type": "function",
		"function": map[string]any{
			"name":        name,
			"description": description,
			"parameters":  map[string]any{"type": "object", "properties": properties},
		},
	}
}
