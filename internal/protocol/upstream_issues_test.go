package protocol

import (
	"encoding/json"
	"strings"
	"testing"

	"agy-byom/internal/config"
)

// TestUpstreamIssue_16_OpenAIPreserveReasoningContent verifies upstream #16/#22:
// Reasoning models using Preserve Thinking (DeepSeek R1, Qwen4) expect prior assistant
// reasoning_content replayed on multi-turn OpenAI-compatible requests when opted in via
// PreserveReasoning.
// Trigger: assistant turn with Thought=true + FunctionCall translated by GeminiToOpenAI
// with PreserveReasoning=true.
// PASS = outgoing JSON assistant message carries reasoning_content.
// FAIL = Thought part is dropped and reasoning_content is missing.
func TestUpstreamIssue_16_OpenAIPreserveReasoningContent(t *testing.T) {
	req := &GeminiRequest{
		Contents: []GeminiContent{
			{Role: "user", Parts: []GeminiPart{{Text: "Check status"}}},
			{Role: "model", Parts: []GeminiPart{
				{Thought: true, Text: "Need to inspect the health endpoint."},
				{FunctionCall: &GeminiFunctionCall{ID: "call_1", Name: "check_health", Args: map[string]any{}}},
			}},
			{Role: "user", Parts: []GeminiPart{
				{FunctionResponse: &GeminiFunctionResponse{ID: "call_1", Name: "check_health", Response: map[string]any{"ok": true}}},
			}},
		},
	}
	opts := TranslateOptions{
		Model: config.ModelConfig{
			ID:                "qwen4-max",
			Reasoning:         true,
			SupportsTools:     true,
			PreserveReasoning: true,
			MaxTokens:         8192,
			DefaultMaxOut:     4096,
		},
		PreserveReasoning: true,
	}
	out, err := GeminiToOpenAI(req, opts)
	if err != nil {
		t.Fatalf("GeminiToOpenAI: %v", err)
	}
	raw, _ := json.Marshal(out.Messages)
	if !strings.Contains(string(raw), `"reasoning_content"`) {
		t.Fatalf("upstream #16 confirmed: GeminiToOpenAI dropped Thought part and emitted no reasoning_content: %s", raw)
	}
}

// TestUpstreamIssue_36_OpenAIStreamSynthesizesMissingToolCallID verifies part of upstream #36:
// OpenAI-compatible streams that omit tool_call.id must still yield a non-empty deterministic
// FunctionCall.ID on the emitted Gemini chunk so subsequent tool_result correlation works.
// Trigger: SSE stream chunk with tool_calls[0].id == "".
// PASS = emitted Gemini FunctionCall.ID is non-empty.
// FAIL = FunctionCall.ID is empty string.
func TestUpstreamIssue_36_OpenAIStreamSynthesizesMissingToolCallID(t *testing.T) {
	sse := strings.Join([]string{
		`data: {"id":"chatcmpl-1","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"a.txt\"}"}}]},"finish_reason":null}]}`,
		`data: {"id":"chatcmpl-1","choices":[{"index":0,"delta":{},"finish_reason":"tool_calls"}]}`,
		`data: [DONE]`,
		``,
	}, "\n\n")

	var gotID string
	var sawCall bool
	_, err := StreamOpenAIToGemini(strings.NewReader(sse), "test/model", func(chunk *GeminiResponse) error {
		for _, c := range chunk.Candidates {
			if c.Content == nil {
				continue
			}
			for _, p := range c.Content.Parts {
				if p.FunctionCall != nil {
					sawCall = true
					gotID = p.FunctionCall.ID
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("StreamOpenAIToGemini: %v", err)
	}
	if !sawCall {
		t.Fatalf("expected emitted functionCall")
	}
	if strings.TrimSpace(gotID) == "" {
		t.Fatalf("upstream #36 confirmed: StreamOpenAIToGemini emitted empty FunctionCall.ID when upstream omitted tool_call.id")
	}
}

// TestUpstreamIssue_132_NormalizeJSONSchemaNestedFreeFormObject verifies upstream #132:
// normalizeJSONSchema must NOT inject empty "properties": {} into nested free-form object
// parameters (such as call_mcp_tool.Arguments), because OpenAI backends treat that as zero
// allowed keys and strip all arguments to {}.
// Trigger: root OBJECT schema containing nested Arguments node with type=OBJECT and no properties.
// PASS = nested Arguments node omits "properties" (root may keep "properties").
// FAIL = nested Arguments node receives synthesized "properties": {}.
func TestUpstreamIssue_132_NormalizeJSONSchemaNestedFreeFormObject(t *testing.T) {
	in := map[string]any{
		"type": "OBJECT",
		"properties": map[string]any{
			"ToolName": map[string]any{
				"type":        "STRING",
				"description": "MCP tool name",
			},
			"Arguments": map[string]any{
				"type":        "OBJECT",
				"description": "Free-form tool arguments",
			},
		},
	}
	out := normalizeJSONSchema(in)
	props, ok := out["properties"].(map[string]any)
	if !ok {
		t.Fatalf("root properties missing: %#v", out)
	}
	argsSchema, ok := props["Arguments"].(map[string]any)
	if !ok {
		t.Fatalf("nested Arguments schema missing: %#v", props)
	}
	if nestedProps, exists := argsSchema["properties"]; exists {
		t.Fatalf("upstream #132 confirmed: normalizeJSONSchema injected properties=%#v into nested free-form object schema", nestedProps)
	}
}
