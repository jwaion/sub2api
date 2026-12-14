package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestBuildGeminiAIStudioModelActionURL(t *testing.T) {
	const base = "https://generativelanguage.googleapis.com"

	got, err := buildGeminiAIStudioModelActionURL(base, "gemini-2.5-pro", "generateContent", false)
	require.NoError(t, err)
	require.Equal(t, base+"/v1beta/models/gemini-2.5-pro:generateContent", got)

	got, err = buildGeminiAIStudioModelActionURL(base+"/", " gemini-2.5-flash ", "streamGenerateContent", true)
	require.NoError(t, err)
	require.Equal(t, base+"/v1beta/models/gemini-2.5-flash:streamGenerateContent?alt=sse", got)

	got, err = buildGeminiAIStudioModelActionURL(base, "gemini-2.5-pro", "countTokens", false)
	require.NoError(t, err)
	require.Equal(t, base+"/v1beta/models/gemini-2.5-pro:countTokens", got)
}

func TestBuildGeminiAIStudioModelActionURLTaggedModels(t *testing.T) {
	const base = "https://relay.example.com"
	for _, tc := range []struct{ model, escaped string }{
		{"[aistudio]gemini-4-neon", "%5Baistudio%5Dgemini-4-neon"},
		{"[Vertex AI Express]gemini-4-argon", "%5BVertex%20AI%20Express%5Dgemini-4-argon"},
		{"[官逆]gemini-3.1-pro", "%5B%E5%AE%98%E9%80%86%5Dgemini-3.1-pro"},
		{"gemini-3.8-flash-抗截断", "gemini-3.8-flash-%E6%8A%97%E6%88%AA%E6%96%AD"},
	} {
		t.Run(tc.model, func(t *testing.T) {
			require.True(t, IsSafeGeminiModelPathSegment(tc.model))
			got, err := buildGeminiAIStudioModelActionURL(base, tc.model, "countTokens", false)
			require.NoError(t, err)
			require.Equal(t, base+"/v1beta/models/"+tc.escaped+":countTokens", got)
		})
	}
}

// TestBuildGeminiAIStudioModelActionURLRejectsNonConformingModel 锁定不变式：
// 模型名来自客户端（native 路由的 URL 片段 / compat 路由的请求体），
// 只有合规的路径片段才允许拼进上游 URL。
func TestBuildGeminiAIStudioModelActionURLRejectsNonConformingModel(t *testing.T) {
	const base = "https://generativelanguage.googleapis.com"

	for _, model := range []string{
		"../../x/y",
		"..",
		".",
		"gemini-2.5-pro/../../x",
		`..\..\x`,
		"gemini-2.5-pro?a=b",
		"gemini-2.5-pro#frag",
		"gemini-2.5-pro%2f..",
		"gemini\t2.5",
		"gemini:pro",
		strings.Repeat("汉", 43), // 129 UTF-8 bytes
		"gemini\x00pro",
		"gemini-2.5-pro@001",
		"gemini~pro",
		"models/gemini-2.5-pro",
		"...",
		"",
		"   ",
	} {
		t.Run("model_"+model, func(t *testing.T) {
			_, err := buildGeminiAIStudioModelActionURL(base, model, "generateContent", false)
			require.Error(t, err, "model %q must be rejected", model)
			require.False(t, IsSafeGeminiModelPathSegment(model))
		})
	}

	// action 只允许已知取值，避免未来把可变字符串拼进 path。
	_, err := buildGeminiAIStudioModelActionURL(base, "gemini-2.5-pro", "deleteModel", false)
	require.Error(t, err)

	_, err = buildGeminiAIStudioModelActionURL("", "gemini-2.5-pro", "generateContent", false)
	require.Error(t, err)
}
