package api

import (
	"net/http"

	"github.com/gorilla/websocket"
)

var sessionUpgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 4096,
	CheckOrigin: func(r *http.Request) bool {
		return true // Allow all origins in development
	},
}

var eventUpgrader = websocket.Upgrader{
	ReadBufferSize:  256,
	WriteBufferSize: 1024,
	CheckOrigin: func(r *http.Request) bool {
		return true
	},
}

func getSessionUpgrader() websocket.Upgrader {
	return sessionUpgrader
}

func getEventUpgrader() websocket.Upgrader {
	return eventUpgrader
}
