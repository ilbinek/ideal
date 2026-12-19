package steam

import (
	"context"

	"github.com/0xAozora/go-steam/protocol"
	"golang.org/x/net/websocket"
)

// This file is an addition to the upstream module.

// wsConnection carries one message per WebSocket frame. TLS protects it, so the
// key exchange and the framing of the TCP connection do not exist here.
type wsConnection struct{ ws *websocket.Conn }

func (c *wsConnection) Read() (*protocol.Packet, error) {
	var data []byte
	if err := websocket.Message.Receive(c.ws, &data); err != nil {
		return nil, err
	}
	return protocol.NewPacket(data)
}

func (c *wsConnection) Write(message []byte) error { return websocket.Message.Send(c.ws, message) }
func (c *wsConnection) Close() error               { return c.ws.Close() }
func (c *wsConnection) SetEncryptionKey([]byte)    {}
func (c *wsConnection) IsEncrypted() bool          { return true }

// ConnectWebSocket connects to a server of the type "websockets", given as
// host:port. ctx only limits the connecting.
func (c *Client) ConnectWebSocket(ctx context.Context, endpoint string) error {
	c.Disconnect()

	config, err := websocket.NewConfig("wss://"+endpoint+"/cmsocket/", "https://steamcommunity.com")
	if err != nil {
		return err
	}
	ws, err := config.DialContext(ctx)
	if err != nil {
		return err
	}
	ws.PayloadType = websocket.BinaryFrame

	c.mutex.Lock()
	c.Conn = &wsConnection{ws: ws}
	c.writeChan = make(chan protocol.IMsg, 5)
	c.mutex.Unlock()

	// there is no key exchange to wait for
	c.Emit(&ConnectedEvent{})
	if !c.manual {
		go c.ReadLoop()
		go c.WriteLoop()
	}
	return nil
}
