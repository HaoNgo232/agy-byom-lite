package server

import (
	"encoding/base64"
	"fmt"
	"strings"
	"unicode"

	"agy-byom/internal/config"
)

// brandIconDataURIs pre-encodes each brand mark once as SVG data URIs so
// catalog entries can share the strings. The second URI is empty when the
// brand mark needs no dark-theme variant.
var brandIconDataURIs = func() map[string][2]string {
	out := make(map[string][2]string, len(modelBrandIcons))
	for brand, icon := range modelBrandIcons {
		light := modelIconDataURI(icon, false)
		dark := ""
		if darkURI := modelIconDataURI(icon, true); darkURI != light {
			dark = darkURI
		}
		out[brand] = [2]string{light, dark}
	}
	return out
}()

// catalogIconDetails returns the proto-JSON iconDetails payload Antigravity's
// model picker renders next to a catalog entry. The picker only accepts https
// or data:image/ URIs, so brand marks are inlined as SVG data URIs to keep the
// picker working offline.
func catalogIconDetails(m config.ModelConfig) map[string]any {
	uris, ok := brandIconDataURIs[detectModelBrand(m)]
	if !ok {
		uris = brandIconDataURIs["generic"]
	}
	return iconDetailsFromURIs(uris)
}

func genericIconDetails() map[string]any {
	return iconDetailsFromURIs(brandIconDataURIs["generic"])
}

func iconDetailsFromURIs(uris [2]string) map[string]any {
	details := map[string]any{"uri": uris[0]}
	if uris[1] != "" {
		details["darkUri"] = uris[1]
	}
	return details
}

func modelIconDataURI(icon modelBrandIcon, dark bool) string {
	body := icon.raw
	if body == "" {
		fill := icon.light
		if dark {
			fill = icon.dark
		}
		body = fmt.Sprintf(`<path fill="%s" d="%s"/>`, fill, icon.path)
	}
	svg := fmt.Sprintf(
		`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24" viewBox="%s">%s</svg>`,
		icon.viewBox, body,
	)
	return "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(svg))
}

func detectModelBrand(m config.ModelConfig) string {
	lower := strings.ToLower(modelBrandText(m))
	tokens := brandTokens(lower)
	fullLower := strings.ToLower(strings.Join([]string{m.ID, m.Alias, m.Name}, " "))
	fullTokens := brandTokens(fullLower)

	hasPrefix := func(prefixes ...string) bool {
		for token := range tokens {
			for _, prefix := range prefixes {
				if strings.HasPrefix(token, prefix) {
					return true
				}
			}
		}
		return false
	}
	hasToken := func(keys ...string) bool {
		for _, k := range keys {
			if tokens[k] {
				return true
			}
		}
		return false
	}
	hasDigitPrefix := func(prefix string) bool {
		for token := range tokens {
			if len(token) > len(prefix) && strings.HasPrefix(token, prefix) {
				next := token[len(prefix)]
				if next >= '0' && next <= '9' {
					return true
				}
			}
		}
		return false
	}
	hasFullTokenPrefix := func(prefixes ...string) bool {
		for token := range fullTokens {
			for _, prefix := range prefixes {
				if strings.HasPrefix(token, prefix) {
					return true
				}
			}
		}
		return false
	}
	hasOpenAIToken := func() bool {
		for token := range tokens {
			switch {
			case token == "openai", token == "gpt", token == "chatgpt", token == "codex":
				return true
			case strings.HasPrefix(token, "chatgpt"):
				return true
			case strings.HasPrefix(token, "codex"):
				return true
			case strings.HasPrefix(token, "gpt") && len(token) > 3 && token[3] >= '0' && token[3] <= '9':
				return true
			case len(token) >= 2 && token[0] == 'o' && token[1] >= '1' && token[1] <= '9':
				return true
			}
		}
		return false
	}
	isOpenCodeGroup := func() bool {
		return (hasToken("free") && hasToken("max")) ||
			strings.Contains(lower, "free max") || strings.Contains(lower, "free-max")
	}

	// Model-family tokens come before provider tokens so a route such as
	// "nvidia/meta-llama-3" or Name "NVIDIA Meta Llama 3" resolves to the
	// model family (Meta), while Nemotron still resolves to NVIDIA.
	switch {
	case hasPrefix("claude", "anthropic"):
		return "claude"
	case hasPrefix("deepseek"):
		return "deepseek"
	case hasPrefix("gemma", "gemini"):
		return "gemini"
	case hasPrefix("qwen", "qwq", "tongyi"):
		return "qwen"
	case hasPrefix("kimi", "moonshot"):
		return "kimi"
	case hasPrefix("minimax", "abab"):
		return "minimax"
	case hasPrefix("mistral", "codestral", "devstral", "pixtral", "magistral"):
		return "mistral"
	case hasPrefix("nemotron"):
		return "nvidia"
	case hasPrefix("grok", "xai") || strings.Contains(lower, "x-ai") || strings.Contains(lower, "x.ai"):
		return "xai"
	case hasPrefix("ernie"):
		return "baidu"
	case hasPrefix("doubao"):
		return "bytedance"
	case hasPrefix("sonar"):
		return "perplexity"
	case hasPrefix("muse", "llama"):
		return "meta"
	case hasPrefix("hunyuan", "tencent") || hasDigitPrefix("hy"):
		return "hunyuan"
	case hasPrefix("glm", "zhipu", "chatglm", "zai") || strings.Contains(lower, "z.ai"):
		return "zhipu"
	case hasPrefix("stepfun") || hasToken("step") || hasDigitPrefix("step"):
		return "stepfun"
	case hasPrefix("longcat"):
		return "longcat"
	case hasPrefix("mimo", "xiaomi"):
		return "xiaomi"
	case hasPrefix("subq", "subquadratic"):
		return "subq"
	case hasPrefix("cohere", "command"):
		return "cohere"
	case hasToken("phi") || hasDigitPrefix("phi") || hasPrefix("microsoft"):
		return "microsoft"
	case hasPrefix("granite", "ibm"):
		return "ibm"
	case hasToken("nova") || hasPrefix("amazon"):
		return "amazon"
	case hasOpenAIToken():
		return "openai"
	case isOpenCodeGroup():
		return "opencode"
	// Provider-only names fall through last when no model family matched.
	case hasPrefix("nvidia"):
		return "nvidia"
	case hasToken("meta"):
		return "meta"
	case hasPrefix("baidu"):
		return "baidu"
	case hasPrefix("bytedance"):
		return "bytedance"
	case hasPrefix("perplexity"):
		return "perplexity"
	case hasPrefix("opencode") || hasFullTokenPrefix("opencode"):
		return "opencode"
	default:
		return "generic"
	}
}

func brandTokens(lower string) map[string]bool {
	tokens := map[string]bool{}
	for _, field := range strings.FieldsFunc(lower, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}) {
		tokens[field] = true
	}
	return tokens
}

// modelBrandText strips provider prefixes (e.g. nvidia/meta-llama-3) so the
// model family, not the route, decides the logo.
func modelBrandText(m config.ModelConfig) string {
	return strings.Join([]string{lastPathSegment(m.ID), lastPathSegment(m.Alias), m.Name}, " ")
}

func lastPathSegment(value string) string {
	value = strings.TrimSpace(strings.ReplaceAll(value, "\\", "/"))
	if idx := strings.LastIndex(value, "/"); idx >= 0 && idx+1 < len(value) {
		return value[idx+1:]
	}
	return value
}
