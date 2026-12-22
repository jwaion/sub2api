package admin

import (
	"encoding/json"
	"io"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/gin-gonic/gin"
)

func (h *SettingHandler) GetOpenAISpaceDomains(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	list, err := h.settingService.OpenAISpaceDomains(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"domains": list})
}

func (h *SettingHandler) UpdateOpenAISpaceDomains(c *gin.Context) {
	// Require exactly one explicit array, including [] to disable filtering.
	d := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10))
	var list []string
	start, e := d.Token()
	key, ke := d.Token()
	if e != nil || start != json.Delim('{') || ke != nil || key != "domains" || d.Decode(&list) != nil || list == nil || d.More() {
		response.BadRequest(c, "Provide a single domains array")
		return
	}
	if end, err := d.Token(); err != nil || end != json.Delim('}') || d.Decode(new(any)) != io.EOF {
		response.BadRequest(c, "Invalid domains request")
		return
	}
	saved, err := h.settingService.SetOpenAISpaceDomains(c.Request.Context(), list)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	response.Success(c, gin.H{"domains": saved})
}
