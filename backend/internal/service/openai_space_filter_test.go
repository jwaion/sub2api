//go:build unit

package service

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	openaiwsv2 "github.com/Wei-Shaw/sub2api/internal/service/openai_ws_v2"
	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const testSpaceItem = `{"type":"message","id":"msg_gateway_space_example","status":"completed","role":"assistant","content":[{"type":"output_text","text":" "}]}`
const testSpaceTool = `{"type":"function_call","id":"fc_example","call_id":"call_example","name":"example","arguments":"{}"}`
const testSpaceOutput = `{"id":"resp_gateway_space_example","output":[` + testSpaceItem + `,` + testSpaceTool + `],"usage":{"input_tokens":11,"output_tokens":2}}`
const testSpaceStart = `{"type":"response.output_item.added","output_index":0,"item":{"id":"msg_gateway_space_example","type":"message","role":"assistant","content":[]}}`
const testSpaceDelta = `{"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_gateway_space_example","delta":" "}`
const testSpaceDone = `{"type":"response.output_item.done","output_index":0,"item":` + testSpaceItem + `}`

func spaceSSE(events ...string) string {
	var b strings.Builder
	for _, e := range events {
		b.WriteString("event: " + gjson.Get(e, "type").String() + "\r\ndata: " + e + "\r\n\r\n")
	}
	return b.String()
}

func spaceGateway(t *testing.T) (*OpenAIGatewayService, *Account) {
	t.Helper()
	cfg := &config.Config{}
	svc := &OpenAIGatewayService{cfg: cfg, settingService: NewSettingService(&panelRateLimitSettingRepo{}, cfg)}
	_, err := svc.settingService.SetOpenAISpaceDomains(t.Context(), []string{"alpha.example"})
	require.NoError(t, err)
	return svc, &Account{ID: 13, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
}
func spaceHTTP(t *testing.T, svc *OpenAIGatewayService, a *Account, dest, input string) string {
	t.Helper()
	req := httptest.NewRequest("POST", dest, nil)
	req.Host = "alpha.example"
	resp := &http.Response{Body: io.NopCloser(strings.NewReader(input)), StatusCode: 200, Header: make(http.Header)}
	svc.filterSpaceResponse(req, a, resp)
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return string(data)
}
func TestOpenAISpaceDomainReloadAndAttempts(t *testing.T) {
	cfg := &config.Config{}
	repo := &panelRateLimitSettingRepo{}
	writer := NewSettingService(repo, cfg)
	svc := &OpenAIGatewayService{cfg: cfg, settingService: NewSettingService(repo, cfg)}
	a := &Account{Platform: PlatformOpenAI}
	const target = "https://API.Alpha.Example:8443/prefix/v1/responses"
	check := func(dest string, filter bool) {
		got := spaceHTTP(t, svc, a, dest, testSpaceOutput)
		if !filter {
			require.Equal(t, testSpaceOutput, got)
			return
		}
		require.Equal(t, "fc_example", gjson.Get(got, "output.0.id").String())
		require.Equal(t, "resp_gateway_space_example", gjson.Get(got, "id").String())
		require.Equal(t, "11", gjson.Get(got, "usage.input_tokens").Raw)
	}
	check(target, false)
	list, err := writer.SetOpenAISpaceDomains(t.Context(), []string{" API.Alpha.Example ", "beta.example"})
	require.NoError(t, err)
	require.Equal(t, []string{"api.alpha.example", "beta.example"}, list)
	check(target, true)
	for _, bad := range []string{"https://alpha.example", "https://x.api.alpha.example", "https://api.alpha.example.invalid", "https://xxapi.alpha.example", "https://else.example/api.alpha.example?host=api.alpha.example", "https://api.alpha.example@else.example"} {
		check(bad, false)
	}
	a.ID = 812
	check("https://beta.example/path", true)
	a.Platform = PlatformGemini
	check(target, false)
	a.Platform = PlatformOpenAI
	_, err = writer.SetOpenAISpaceDomains(t.Context(), []string{"beta.example"})
	require.NoError(t, err)
	check(target, false)
	check("https://beta.example/", true)
	_, err = writer.SetOpenAISpaceDomains(t.Context(), []string{})
	require.NoError(t, err)
	check("https://beta.example/", false)
}

func TestOpenAISpaceExactContentAndSnapshots(t *testing.T) {
	s, a := spaceGateway(t)
	filter := func(in string) string { return spaceHTTP(t, s, a, "https://alpha.example/v1/responses", in) }
	for _, pair := range [][2]string{{"msg_gateway_space_example", "msg_normal"}, {"assistant", "user"}, {"output_text", "refusal"}, {`"text":" "`, `"text":"  "`}, {`"text":" "`, `"text":"\n"`}, {`"text":" "`, `"text":"  hello\n"`}, {`"text":" "}`, `"text":" "},{"type":"output_text","text":"text"}`}, {"completed", "in_progress"}} {
		raw := strings.ReplaceAll(testSpaceOutput, pair[0], pair[1])
		require.Equal(t, raw, filter(raw))
	}
	second := `{"output":[` + testSpaceTool + `,` + testSpaceItem + `]}`
	require.Equal(t, second, filter(second))
	ordinary := spaceSSE(testSpaceStart, testSpaceDelta, strings.Replace(testSpaceDelta, `"delta":" "`, `"delta":"  real\n"`, 1), strings.Replace(testSpaceDone, `"text":" "`, `"text":"   real\n"`, 1))
	require.Equal(t, ordinary, filter(ordinary))
	keep := ": heartbeat\r\n\r\n"
	raw := spaceSSE(testSpaceStart, testSpaceDelta) + keep + spaceSSE(testSpaceDone, `{"type":"response.in_progress","response":`+testSpaceOutput+`}`, `{"type":"response.output_item.added","output_index":1,"item":`+testSpaceTool+`}`, `{"type":"response.function_call_arguments.delta","output_index":1,"item_id":"fc_example","delta":"{}"}`, `{"type":"response.completed","response":`+testSpaceOutput+`}`)
	got := filter(raw)
	require.NotContains(t, got, "msg_gateway_space_")
	require.NotContains(t, got, "event: response.output_text")
	require.Equal(t, 2, strings.Count(got, `"output_index":0`))
	require.Equal(t, 2, strings.Count(got, `"output_tokens":2`))
	require.Contains(t, got, keep)
	require.Contains(t, got, "call_example")
	require.Contains(t, got, "resp_gateway_space_example")
	require.Equal(t, raw, spaceHTTP(t, s, a, "https://else.example", raw))
}

func TestOpenAISpaceFailureBeforeOutput(t *testing.T) {
	for _, pass := range []bool{false, true} {
		for _, finish := range []string{"", spaceSSE(testSpaceDone)} {
			svc, a := spaceGateway(t)
			r := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(r)
			c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
			raw := spaceSSE(testSpaceStart, testSpaceDelta) + finish + spaceSSE(`{"type":"error","error":{"type":"service_unavailable_error","message":"Our servers are currently overloaded. Please try again later."}}`)
			resp := &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(raw))}
			svc.filterSpaceResponse(httptest.NewRequest("POST", "https://alpha.example/v1/responses", nil), a, resp)
			var err error
			if pass {
				_, err = svc.handleStreamingResponsePassthrough(t.Context(), resp, c, a, time.Now(), "model", "model")
			} else {
				_, err = svc.handleStreamingResponse(t.Context(), resp, c, a, time.Now(), "model", "model")
			}
			var fail *UpstreamFailoverError
			require.ErrorAs(t, err, &fail)
			require.False(t, c.Writer.Written())
			require.Empty(t, r.Body.String())
		}
	}
}

type spaceSocket struct {
	openaiwsv2.FrameConn
	data []string
}

func (c *spaceSocket) ReadFrame(context.Context) (coderws.MessageType, []byte, error) {
	if len(c.data) == 0 {
		return coderws.MessageText, nil, io.ErrUnexpectedEOF
	}
	b := c.data[0]
	c.data = c.data[1:]
	return coderws.MessageText, []byte(b), nil
}
func TestOpenAISpaceSocketTurns(t *testing.T) {
	s, a := spaceGateway(t)
	terminal := `{"type":"response.failed","response":` + testSpaceOutput + `}`
	frames := &spaceSocket{data: []string{testSpaceStart, testSpaceDelta, testSpaceDone, terminal, testSpaceStart}}
	conn := &spaceFrameConn{FrameConn: frames, gateway: s, account: a, dest: "wss://ALPHA.example:8080/route"}
	_, b, err := conn.ReadFrame(t.Context())
	require.NoError(t, err)
	require.Equal(t, "fc_example", gjson.GetBytes(b, "response.output.0.id").String())
	_, err = s.settingService.SetOpenAISpaceDomains(t.Context(), []string{})
	require.NoError(t, err)
	_, b, err = conn.ReadFrame(t.Context())
	require.NoError(t, err)
	require.Equal(t, testSpaceStart, string(b))
	f := &spaceFilter{}
	frames.data = []string{testSpaceStart, testSpaceDelta}
	_, err = f.readMessage(func() ([]byte, error) { _, msg, e := frames.ReadFrame(t.Context()); return msg, e })
	require.ErrorIs(t, err, io.ErrUnexpectedEOF)
}

func TestOpenAISpaceConversionFailover(t *testing.T) {
	for _, chat := range []bool{false, true} {
		s, repo, a := newCompatStreamSideEffectsService(spaceSSE(testSpaceStart, testSpaceDelta, testSpaceDone, compatStreamAuthErrorEvent))
		s.settingService = NewSettingService(&panelRateLimitSettingRepo{}, &config.Config{})
		_, err := s.settingService.SetOpenAISpaceDomains(t.Context(), []string{"api.openai.com"})
		require.NoError(t, err)
		body := []byte(`{"model":"gpt-5.5","max_tokens":1024,"messages":[{"role":"user","content":"test"}],"stream":true}`)
		if chat {
			c, _ := newCompatStreamContext("/v1/chat/completions", body)
			_, err = s.ForwardAsChatCompletions(t.Context(), c, a, body, "", "gpt-5.5")
		} else {
			c, _ := newCompatStreamContext("/v1/messages", body)
			_, err = s.ForwardAsAnthropic(t.Context(), c, a, body, "", "gpt-5.5")
		}
		var fail *UpstreamFailoverError
		require.True(t, errors.As(err, &fail), "%v", err)
		require.Len(t, repo.errorCalls, 1)
	}
}

func TestOpenAISpaceAttemptUsesFinalRequestURL(t *testing.T) {
	s, a := spaceGateway(t)
	incoming := httptest.NewRequest("POST", "https://alpha.example/v1/responses", nil)
	incoming.Host = "alpha.example"
	for _, step := range []struct {
		host   string
		filter bool
	}{{"alpha.example", true}, {"other.example", false}, {"ALPHA.example:8443", true}} {
		actual := httptest.NewRequest("POST", "https://"+step.host+"/api/v1/responses", nil)
		r := &http.Response{StatusCode: 200, Request: actual, Body: io.NopCloser(strings.NewReader(testSpaceOutput))}
		s.filterSpaceResponse(incoming, a, r)
		b, err := io.ReadAll(r.Body)
		require.NoError(t, err)
		require.NoError(t, r.Body.Close())
		if step.filter {
			require.NotContains(t, string(b), spaceMessagePrefix)
		} else {
			require.Equal(t, testSpaceOutput, string(b))
		}
	}
}

func TestOpenAISpaceSSEReferencesAndGaps(t *testing.T) {
	s, a := spaceGateway(t)
	numbered := func(raw, n string) string { return `{"sequence_number":` + n + `,` + raw[1:] }
	created := `{"type":"response.created","sequence_number":0,"response":{"id":"resp_gateway_space_example","output":[]}}`
	actual := `{"type":"response.output_text.delta","item_id":"msg_example","sequence_number":6,"output_index":1,"content_index":0,"delta":" "}`
	input := spaceSSE(created, numbered(testSpaceStart, "1"), numbered(testSpaceDelta, "2"), numbered(testSpaceDone, "3"), actual)
	got := spaceHTTP(t, s, a, "https://alpha.example/v1/responses", input)
	require.Equal(t, spaceSSE(created, `{"type":"response.output_text.delta","item_id":"msg_example","sequence_number":3,"output_index":0,"content_index":0,"delta":" "}`), got)
}
