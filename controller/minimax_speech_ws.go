package controller

import (
	"github.com/QuantumNous/new-api/relay"
	"github.com/gin-gonic/gin"
)

// MiniMaxSpeechWebSocket bridges synchronous WebSocket text-to-speech traffic
// to MiniMax /ws/v1/t2a_v2.
func MiniMaxSpeechWebSocket(c *gin.Context) {
	serveMiniMaxSpeechWS(c, "/ws/v1/t2a_v2", false)
}

// MiniMaxSpeechBidiWebSocket bridges bidirectional streaming WebSocket
// text-to-speech traffic to MiniMax /ws/v1/t2a_v2_bidi.
func MiniMaxSpeechBidiWebSocket(c *gin.Context) {
	serveMiniMaxSpeechWS(c, "/ws/v1/t2a_v2_bidi", true)
}

func serveMiniMaxSpeechWS(c *gin.Context, upstreamPath string, isBidi bool) {
	ws, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	_ = relay.MiniMaxSpeechWebSocketHelper(c, ws, upstreamPath, isBidi)
}
