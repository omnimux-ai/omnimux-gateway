package deepseek

import (
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConvertOpenAIRequestMapsDeveloperRoleToSystem(t *testing.T) {
	adaptor := &Adaptor{}

	t.Run("nil request returns error", func(t *testing.T) {
		_, err := adaptor.ConvertOpenAIRequest(nil, nil, nil)
		require.Error(t, err)
	})

	t.Run("rewrites developer role to system while preserving other roles", func(t *testing.T) {
		req := &dto.GeneralOpenAIRequest{
			Model: "deepseek-chat",
			Messages: []dto.Message{
				{Role: "developer", Content: "follow repo rules"},
				{Role: "system", Content: "keep concise"},
				{Role: "user", Content: "hello"},
				{Role: "assistant", Content: "hi"},
			},
		}

		convertedAny, err := adaptor.ConvertOpenAIRequest(nil, nil, req)
		require.NoError(t, err)

		converted, ok := convertedAny.(*dto.GeneralOpenAIRequest)
		require.True(t, ok)
		require.Len(t, converted.Messages, 4)

		assert.Equal(t, "system", converted.Messages[0].Role)
		assert.Equal(t, "follow repo rules", converted.Messages[0].Content)
		assert.Equal(t, "system", converted.Messages[1].Role)
		assert.Equal(t, "user", converted.Messages[2].Role)
		assert.Equal(t, "assistant", converted.Messages[3].Role)
	})

	t.Run("rewrites developer role alongside v4 thinking suffix normalization", func(t *testing.T) {
		info := &relaycommon.RelayInfo{
			OriginModelName: "deepseek-v4-chat-max",
			ChannelMeta: &relaycommon.ChannelMeta{
				UpstreamModelName: "deepseek-v4-chat-max",
			},
		}
		req := &dto.GeneralOpenAIRequest{
			Model: "deepseek-v4-chat-max",
			Messages: []dto.Message{
				{Role: "developer", Content: "follow repo rules"},
				{Role: "user", Content: "hello"},
			},
		}

		convertedAny, err := adaptor.ConvertOpenAIRequest(nil, info, req)
		require.NoError(t, err)

		converted, ok := convertedAny.(*dto.GeneralOpenAIRequest)
		require.True(t, ok)
		require.Len(t, converted.Messages, 2)
		assert.Equal(t, "system", converted.Messages[0].Role)
		assert.Equal(t, "user", converted.Messages[1].Role)
		assert.Equal(t, "deepseek-v4-chat", converted.Model)
		assert.Equal(t, "deepseek-v4-chat", info.UpstreamModelName)
		assert.JSONEq(t, `{"type":"enabled"}`, string(converted.THINKING))
		assert.Equal(t, "max", converted.ReasoningEffort)
		assert.Equal(t, "max", info.ReasoningEffort)
	})
}
