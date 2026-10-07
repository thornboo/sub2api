//go:build unit

package service

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestChatFallbackRejectsGPT61SolToolsAfterModelMapping(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name, path, body string
	}{
		{"messages", "/v1/messages", `{"model":"public-alias","max_tokens":16,"messages":[{"role":"user","content":"hello"}],"tools":[{"name":"lookup","input_schema":{"type":"object"}}]}`},
		{"responses", "/v1/responses", `{"model":"public-alias","input":"hello","tools":[{"type":"function","name":"lookup","parameters":{"type":"object"}}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(tc.body)
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, tc.path, bytes.NewReader(body))
			account := forceChatResponsesFallbackAccount()
			account.Credentials["model_mapping"] = map[string]any{"public-alias": "gpt-6.1-sol"}
			upstream := &httpUpstreamRecorder{}
			svc := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: upstream}
			var err error
			if tc.name == "messages" {
				_, err = svc.ForwardAsAnthropic(context.Background(), c, account, body, "", "")
			} else {
				_, err = svc.Forward(context.Background(), c, account, body)
			}
			require.ErrorContains(t, err, "requires Responses for tool calls")
			require.Equal(t, http.StatusBadRequest, rec.Code)
			require.Nil(t, upstream.lastReq, "unsupported tool calls must stop before dispatch")
		})
	}
}
