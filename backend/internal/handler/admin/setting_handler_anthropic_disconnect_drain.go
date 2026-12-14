package admin

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *SettingHandler) GetAnthropicDisconnectDrainSettings(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	settings, err := h.settingService.GetAnthropicDisconnectDrainSettings(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, settings)
}

type anthropicDrainUpdate struct {
	enabled        *bool
	timeoutSeconds *int
	accountIDs     []int64
	reset          bool
}

// An explicit [] enables every eligible account. Reject duplicate or missing
// keys rather than letting JSON's last value silently remove an allowlist.
func (u *anthropicDrainUpdate) decode(body io.Reader) bool {
	decoder := json.NewDecoder(body)
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return false
	}
	fields := map[string]any{
		"enabled": &u.enabled, "timeout_seconds": &u.timeoutSeconds,
		"account_ids": &u.accountIDs, "reset": &u.reset,
	}
	for decoder.More() {
		key, err := decoder.Token()
		name, ok := key.(string)
		if err != nil || !ok || fields[name] == nil || decoder.Decode(fields[name]) != nil {
			return false
		}
		delete(fields, name)
	}
	if token, err := decoder.Token(); err != nil || token != json.Delim('}') || decoder.Decode(new(any)) != io.EOF {
		return false
	}
	if _, omitted := fields["reset"]; !omitted {
		return u.reset && len(fields) == 3
	}
	return u.enabled != nil && u.timeoutSeconds != nil && u.accountIDs != nil
}

func (h *SettingHandler) UpdateAnthropicDisconnectDrainSettings(c *gin.Context) {
	var req anthropicDrainUpdate
	if !req.decode(http.MaxBytesReader(c.Writer, c.Request.Body, 1<<20)) {
		response.BadRequest(c, "Provide enabled, timeout_seconds and account_ids, or reset=true alone")
		return
	}
	ctx := c.Request.Context()
	var err error
	if req.reset {
		err = h.settingService.ResetAnthropicDisconnectDrainSettings(ctx)
	} else {
		err = h.settingService.SetAnthropicDisconnectDrainSettings(ctx, &service.AnthropicDisconnectDrainSettings{
			Enabled: *req.enabled, TimeoutSeconds: *req.timeoutSeconds, AccountIDs: req.accountIDs,
		})
	}
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	h.GetAnthropicDisconnectDrainSettings(c)
}
