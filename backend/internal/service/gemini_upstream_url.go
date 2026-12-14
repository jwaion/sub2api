package service

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

const geminiAIStudioModelsPath = "/v1beta/models"

// 中转模型名可带渠道标签或中文。允许清单仅应用于 Gemini 的单个模型路径片段。
var geminiModelPathSegment = regexp.MustCompile(`^[\w.\[\] \p{Han}-]+$`)

// geminiAIStudioActions 是允许出现在上游 URL 里的 action 集合，与 ForwardNative
// 的入站校验保持一致，同时避免 compat 侧把可变字符串直接拼进 path。
var geminiAIStudioActions = map[string]struct{}{
	"generateContent":       {},
	"streamGenerateContent": {},
	"countTokens":           {},
}

// buildGeminiAIStudioModelActionURL 组装 AI Studio 的
// /v1beta/models/{model}:{action} 上游 URL。
//
// native 和 compat 路由均传入原始模型名（或映射后的模型名），在这里统一编码。
func buildGeminiAIStudioModelActionURL(baseURL, model, action string, stream bool) (string, error) {
	trimmedBase := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if trimmedBase == "" {
		return "", errors.New("gemini base url is required")
	}
	modelPath, err := geminiAIStudioModelPath(model)
	if err != nil {
		return "", err
	}
	trimmedAction := strings.TrimSpace(action)
	if _, ok := geminiAIStudioActions[trimmedAction]; !ok {
		return "", fmt.Errorf("unsupported gemini action: %s", trimmedAction)
	}

	fullURL := trimmedBase + modelPath + ":" + trimmedAction
	if stream {
		fullURL += "?alt=sse"
	}
	return fullURL, nil
}

func geminiAIStudioModelPath(model string) (string, error) {
	model = strings.TrimSpace(model)
	if model == "" {
		return "", errors.New("gemini model is required")
	}
	if !IsSafeGeminiModelPathSegment(model) {
		return "", errors.New("invalid gemini model for upstream url path")
	}
	return geminiAIStudioModelsPath + "/" + url.PathEscape(model), nil
}

// IsSafeGeminiModelPathSegment 供 handler 层在解析出 URL 里的模型名后立刻校验，
// 让客户端拿到明确的 400，而不是等到构造上游请求时才报错。
func IsSafeGeminiModelPathSegment(model string) bool {
	model = strings.TrimSpace(model)
	return len(model) <= maxUpstreamPathSegmentLen && strings.Trim(model, ".") != "" && geminiModelPathSegment.MatchString(model)
}
