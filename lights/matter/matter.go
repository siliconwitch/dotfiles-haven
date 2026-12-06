// Package matter sends commands to matterjs-server and receives its events over its WebSocket API.
package matter

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"sync"

	"github.com/coder/websocket"
)

type Client struct {
	connection *websocket.Conn
	Events     chan Event // closed when the connection ends

	mutex   sync.Mutex
	nextID  int
	waiting map[string]chan message
	err     error
}

type Event struct {
	Name string          `json:"event"`
	Data json.RawMessage `json:"data"`
}

type Node struct {
	ID         uint64                     `json:"node_id"`
	Attributes map[string]json.RawMessage `json:"attributes"` // keyed by "endpoint/cluster/attribute"
}

type NodeEvent struct {
	Node      uint64          `json:"node_id"`
	Endpoint  int             `json:"endpoint_id"`
	Cluster   int             `json:"cluster_id"`
	Event     int             `json:"event_id"`
	Timestamp int64           `json:"timestamp"` // milliseconds on the device's clock
	Data      json.RawMessage `json:"data"`
}

type message struct {
	MessageID string          `json:"message_id"`
	Result    json.RawMessage `json:"result"`
	ErrorCode *int            `json:"error_code"`
	Details   string          `json:"details"`
	Event
}

func Dial(ctx context.Context, url string) (*Client, error) {
	connection, _, err := websocket.Dial(ctx, url, nil)

	if err != nil {
		return nil, err
	}

	connection.SetReadLimit(64 << 20) // start_listening returns every node's attributes in one message

	// The server sends its info before it accepts a command
	_, _, err = connection.Read(ctx)

	if err != nil {
		connection.CloseNow()
		return nil, err
	}

	client := &Client{
		connection: connection,
		Events:     make(chan Event, 256),
		waiting:    map[string]chan message{},
	}
	go client.read()

	return client, nil
}

func (c *Client) read() {
	var err error

	for {
		var data []byte
		_, data, err = c.connection.Read(context.Background())

		if err != nil {
			break
		}

		var received message
		err = json.Unmarshal(data, &received)

		if err != nil {
			break
		}

		if received.MessageID == "" {
			c.Events <- received.Event
			continue
		}

		c.mutex.Lock()
		reply, ok := c.waiting[received.MessageID]
		c.mutex.Unlock()

		if ok {
			reply <- received
		}
	}

	c.mutex.Lock()
	c.err = fmt.Errorf("matterjs-server connection: %w", err)
	for _, reply := range c.waiting {
		close(reply)
	}
	c.waiting = map[string]chan message{}
	c.mutex.Unlock()

	c.connection.CloseNow()
	close(c.Events)
}

// Command sends one API command and returns its result. args must marshal to a JSON object.
func (c *Client) Command(ctx context.Context, command string, args any) (json.RawMessage, error) {
	reply := make(chan message, 1)

	c.mutex.Lock()
	if c.err != nil {
		c.mutex.Unlock()
		return nil, c.err
	}
	c.nextID++
	id := strconv.Itoa(c.nextID)
	c.waiting[id] = reply
	c.mutex.Unlock()

	defer func() {
		c.mutex.Lock()
		delete(c.waiting, id)
		c.mutex.Unlock()
	}()

	request, err := json.Marshal(map[string]any{"message_id": id, "command": command, "args": args})

	if err != nil {
		return nil, fmt.Errorf("%s: %w", command, err)
	}

	err = c.connection.Write(ctx, websocket.MessageText, request)

	if err != nil {
		return nil, fmt.Errorf("%s: %w", command, err)
	}

	select {
	case received, ok := <-reply:
		if !ok {
			c.mutex.Lock()
			err = c.err
			c.mutex.Unlock()
			return nil, fmt.Errorf("%s: %w", command, err)
		}

		if received.ErrorCode != nil {
			return nil, fmt.Errorf("%s: error %d: %s", command, *received.ErrorCode, received.Details)
		}

		return received.Result, nil

	case <-ctx.Done():
		return nil, fmt.Errorf("%s: %w", command, ctx.Err())
	}
}

// Listen starts the event stream and returns every commissioned node.
func (c *Client) Listen(ctx context.Context) ([]Node, error) {
	result, err := c.Command(ctx, "start_listening", struct{}{})

	if err != nil {
		return nil, err
	}

	var nodes []Node
	err = json.Unmarshal(result, &nodes)

	if err != nil {
		return nil, fmt.Errorf("start_listening: %w", err)
	}

	return nodes, nil
}
