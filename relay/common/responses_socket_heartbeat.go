package common

import (
	"time"

	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gorilla/websocket"
)

const (
	responsesSocketPingInterval = 30 * time.Second
	responsesSocketPongTimeout  = 3 * responsesSocketPingInterval
	responsesSocketPingTimeout  = 5 * time.Second
)

// NOTE: Gorilla requires the Pong handler to be installed before the read loop starts.
func StartResponsesSocketHeartbeat(ws *websocket.Conn, done <-chan struct{}) {
	if !operation_setting.GetGeneralSetting().PingIntervalEnabled {
		return
	}
	refreshDeadline := func(string) error {
		return ws.SetReadDeadline(time.Now().Add(responsesSocketPongTimeout))
	}
	if err := refreshDeadline(""); err != nil {
		_ = ws.Close()
		return
	}
	ws.SetPongHandler(refreshDeadline)
	go func() {
		ticker := time.NewTicker(responsesSocketPingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				if err := ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(responsesSocketPingTimeout)); err != nil {
					_ = ws.Close()
					return
				}
			}
		}
	}()
}
