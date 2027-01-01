package protocol

import (
	"encoding/json"
	"strings"
	"testing"

	"agy-byom/internal/config"
)

func TestStripLeakedToolMarkup(t *testing.T) {
	in := "Running tests now.\n<|fim_prefix|>\n<parameter=cmd>go test</parameter>\n<function=run_command></function><tool_call></tool_call>"
	got := stripLeakedToolMarkup(in)
	if strings.Contains(got, "fim_prefix") || strings.Contains(got, "<parameter=") || strings.Contains(got, "<function=") || strings.Contains(got, "tool_call") {
		t.Fatalf("leaked tool markup not stripped: %q", got)
	}
	if !strings.Contains(got, "Running tests now.") {
		t.Fatalf("expected prose preserved, got %q", got)
	}
}

func TestOpenAISanitizeOrphanToolResultAndToolUse(t *testing.T) {
	model := config.ModelConfig{ID: "MiniMax-M3.1-Flash", SupportsTools: true, MaxTokens: 1000}
	req := &GeminiRequest{
		Contents: []GeminiContent{
			{Role: "user", Parts: []GeminiPart{{Text: "Summary of earlier conversation"}}},
			{Role: "user", Parts: []GeminiPart{{FunctionResponse: &GeminiFunctionResponse{
				ID: "call_15513674628401078492", Name: "run_command", Response: map[string]any{"output": "ok"},
			}}}},
			{Role: "model", Parts: []GeminiPart{{FunctionCall: &GeminiFunctionCall{
				ID: "call_dangling", Name: "read_file", Args: map[string]any{"path": "a.go"},
			}}}},
			{Role: "user", Parts: []GeminiPart{{Text: "Please continue"}}},
		},
	}
	out, err := GeminiToOpenAI(req, TranslateOptions{Model: model})
	if err != nil {
		t.Fatalf("translate: %v", err)
	}
	for _, m := range out.Messages {
		if m.Role == "tool" || len(m.ToolCalls) > 0 {
			t.Fatalf("expected no unpaired tool messages/calls, got %+v", m)
		}
	}
}

func TestOpenAIParametersJsonSchemaAndModelRoleFunctionResponse(t *testing.T) {
	model := config.ModelConfig{ID: "MiniMax-M3.1-Flash", SupportsTools: true, MaxTokens: 1000}
	req := &GeminiRequest{
		Tools: []GeminiTool{{
			FunctionDeclarations: []GeminiFunctionDeclaration{{
				Name: "read_file",
				ParametersJsonSchema: map[string]any{
					"$schema": "https://json-schema.org/draft/2020-12/schema",
					"type":    "object",
					"properties": map[string]any{
						"Path": map[string]any{"type": "string"},
					},
					"required": []any{"Path"},
				},
			}},
		}},
		Contents: []GeminiContent{
			{Role: "user", Parts: []GeminiPart{{Text: "Read go.mod"}}},
			{Role: "model", Parts: []GeminiPart{{FunctionCall: &GeminiFunctionCall{ID: "call_1", Name: "read_file", Args: map[string]any{"Path": "go.mod"}}}}},
			{Role: "model", Parts: []GeminiPart{{FunctionResponse: &GeminiFunctionResponse{ID: "call_1", Name: "read_file", Response: map[string]any{"output": "module agy-byom"}}}}},
		},
	}

	out, err := GeminiToOpenAI(req, TranslateOptions{Model: model})
	if err != nil {
		t.Fatalf("translate: %v", err)
	}
	if len(out.Tools) != 1 {
		t.Fatalf("expected 1 tool, got %d", len(out.Tools))
	}
	props, _ := out.Tools[0].Function.Parameters["properties"].(map[string]any)
	if _, ok := props["Path"]; !ok {
		t.Fatalf("expected Path property from parametersJsonSchema, got %+v", out.Tools[0].Function.Parameters)
	}
	if _, hasSchema := out.Tools[0].Function.Parameters["$schema"]; hasSchema {
		t.Fatalf("expected $schema stripped from tool parameters")
	}
	if len(out.Messages) != 3 || out.Messages[1].Role != "assistant" || out.Messages[2].Role != "tool" {
		raw, _ := json.Marshal(out.Messages)
		t.Fatalf("expected [user, assistant(tool_calls), tool], got %s", raw)
	}
}
