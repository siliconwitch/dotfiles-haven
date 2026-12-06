// Package control turns remote presses, wheel turns and scene requests into bulb commands.
package control

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"lights/matter"
)

type Config struct {
	Listen  string          `json:"listen"`
	Remotes []uint64        `json:"remotes"` // Matter node IDs
	Kelvin  int             `json:"kelvin"`
	Dial    Dial            `json:"dial"`
	Bulbs   map[string]Bulb `json:"bulbs"`
}

// Dial is the brightness of every lit bulb outside cinema mode
type Dial struct {
	Start int `json:"start"` // percent, after a single click
	Min   int `json:"min"`   // percent
	Step  int `json:"step"`  // percent per click of the wheel
}

type Bulb struct {
	Node   uint64 `json:"node"`
	Cinema int    `json:"cinema"` // brightness in cinema mode in percent, 0 for off
}

var ErrUnknownScene = errors.New("unknown scene")

const (
	off = iota
	on
	cinema
)

type Controller struct {
	client *matter.Client
	dial   Dial
	mireds int

	mutex   sync.Mutex
	mode    int
	level   int                  // the dial, in percent
	buttons map[button]int       // +1 for clockwise, -1 for counterclockwise, 0 for the button
	counted map[button]int       // presses counted so far in the current multi-press
	heard   map[button]time.Time // when the button's last event arrived
	clocks  map[uint64]clock     // the last accepted event of each remote
	bulbs   map[uint64]*bulb
}

type bulb struct {
	cinema  int
	state   state        // the newest state sent or reported
	pending chan command // the newest command waiting to be sent, so a turn of the wheel never queues
	busy    bool         // a command is pending or being sent, so reports from the bulb are stale
}

type state struct {
	on     bool
	level  int // 1-254
	mireds int
}

type command struct {
	state      state
	colour     bool
	transition int // tenths of a second
}

type clock struct {
	timestamp int64 // on the remote's clock, in milliseconds
	delay     int64 // from the timestamp to arrival, in milliseconds
}

type button struct {
	node     uint64
	endpoint int
}

func New(ctx context.Context, client *matter.Client, config Config) (*Controller, error) {
	nodes, err := client.Listen(ctx)

	if err != nil {
		return nil, err
	}

	attributes := map[uint64]map[string]json.RawMessage{}
	for _, node := range nodes {
		attributes[node.ID] = node.Attributes
	}

	controller := &Controller{
		client:  client,
		dial:    config.Dial,
		mireds:  (1000000 + config.Kelvin/2) / config.Kelvin,
		mode:    off,
		level:   config.Dial.Start,
		buttons: map[button]int{},
		counted: map[button]int{},
		heard:   map[button]time.Time{},
		clocks:  map[uint64]clock{},
		bulbs:   map[uint64]*bulb{},
	}

	for name, bulbConfig := range config.Bulbs {
		nodeAttributes, ok := attributes[bulbConfig.Node]

		if !ok {
			return nil, fmt.Errorf("bulb %s: node %d is not commissioned", name, bulbConfig.Node)
		}

		bulb := &bulb{
			cinema:  bulbConfig.Cinema,
			state:   state{false, 254, 0},
			pending: make(chan command, 1),
		}
		json.Unmarshal(nodeAttributes["1/6/0"], &bulb.state.on)
		json.Unmarshal(nodeAttributes["1/8/0"], &bulb.state.level)
		json.Unmarshal(nodeAttributes["1/768/7"], &bulb.state.mireds)

		controller.bulbs[bulbConfig.Node] = bulb
		go controller.send(bulbConfig.Node, bulb)
	}

	// Each switch endpoint carries semantic tags, and namespace 0x43 says what it does
	for _, node := range config.Remotes {
		nodeAttributes, ok := attributes[node]

		if !ok {
			return nil, fmt.Errorf("remote: node %d is not commissioned", node)
		}

		for path, value := range nodeAttributes {
			endpointText, found := strings.CutSuffix(path, "/29/4")

			if !found || endpointText == "0" {
				continue
			}

			endpoint, err := strconv.Atoi(endpointText)

			if err != nil {
				return nil, fmt.Errorf("remote %d: attribute %s: %w", node, path, err)
			}

			var tags []struct {
				Namespace int `json:"1"`
				Tag       int `json:"2"`
			}
			err = json.Unmarshal(value, &tags)

			if err != nil {
				return nil, fmt.Errorf("remote %d endpoint %d: %w", node, endpoint, err)
			}

			for _, tag := range tags {
				switch {
				case tag.Namespace == 0x43 && tag.Tag == 2: // Toggle
					controller.buttons[button{node, endpoint}] = 0
				case tag.Namespace == 0x43 && tag.Tag == 3: // Up
					controller.buttons[button{node, endpoint}] = 1
				case tag.Namespace == 0x43 && tag.Tag == 4: // Down
					controller.buttons[button{node, endpoint}] = -1
				}
			}
		}
	}

	// A remote's uptime runs on the clock that dates its presses, so it gives the replay check below its first
	// reference. Until then a press could be a replay, so it is ignored
	for _, node := range config.Remotes {
		go func() {
			for {
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				result, err := client.Command(ctx, "read_attribute", map[string]any{"node_id": node, "attribute_path": "0/51/2"})
				cancel()
				arrived := time.Now().UnixMilli()

				var uptime map[string]int64
				if err == nil {
					err = json.Unmarshal(result, &uptime)
				}

				if err == nil && uptime["0/51/2"] > 0 {
					controller.mutex.Lock()
					controller.clocks[node] = clock{uptime["0/51/2"] * 1000, arrived - uptime["0/51/2"]*1000}
					controller.mutex.Unlock()
					return
				}

				log.Printf("remote %d: uptime %s: %v", node, result, err)
				time.Sleep(10 * time.Second)
			}
		}()
	}

	return controller, nil
}

func (c *Controller) HandleEvent(event matter.Event) {
	c.mutex.Lock()
	defer c.mutex.Unlock()

	switch event.Name {
	case "attribute_updated":
		var fields []json.RawMessage
		json.Unmarshal(event.Data, &fields)

		if len(fields) != 3 {
			return
		}

		var node uint64
		var path string
		json.Unmarshal(fields[0], &node)
		json.Unmarshal(fields[1], &path)

		bulb, ok := c.bulbs[node]

		if !ok || bulb.busy {
			return
		}

		switch path {
		case "1/6/0":
			json.Unmarshal(fields[2], &bulb.state.on)
		case "1/8/0":
			json.Unmarshal(fields[2], &bulb.state.level)
		case "1/768/7":
			json.Unmarshal(fields[2], &bulb.state.mireds)
		}

	case "node_event":
		var nodeEvent matter.NodeEvent
		json.Unmarshal(event.Data, &nodeEvent)

		pressed := button{nodeEvent.Node, nodeEvent.Endpoint}
		direction, ok := c.buttons[pressed]

		if !ok || nodeEvent.Cluster != 0x3b {
			return
		}

		// A remote that lost its subscription holds its presses and replays them when matterjs-server subscribes again,
		// up to 15 minutes later. A press that took longer to arrive than the last accepted one is stale. The allowance
		// covers retries and the BILRESA's clock running up to 3% slow, and a remote's clock restarting means it rebooted
		delay := time.Now().UnixMilli() - nodeEvent.Timestamp
		last, known := c.clocks[nodeEvent.Node]

		if !known || nodeEvent.Timestamp >= last.timestamp && delay-last.delay > 3000+(nodeEvent.Timestamp-last.timestamp)*3/100 {
			return
		}

		c.clocks[nodeEvent.Node] = clock{nodeEvent.Timestamp, delay}

		var data struct {
			Current int `json:"currentNumberOfPressesCounted"`
			Total   int `json:"totalNumberOfPressesCounted"`
		}
		json.Unmarshal(nodeEvent.Data, &data)

		// The wheel reports each click as a press, like the button. InitialPress starts a multi-press and repeats within
		// it without counting, MultiPressOngoing carries the count, which jumps several clicks on a fast turn, and
		// MultiPressComplete ends it. Each event acts on the presses not yet counted. A press a second after the last
		// event starts a new multi-press, so a lost MultiPressComplete doesn't join two
		previous := c.counted[pressed]
		if time.Since(c.heard[pressed]) > time.Second {
			previous = 0
		}
		c.heard[pressed] = time.Now()

		count := 0
		switch nodeEvent.Event {
		case 1: // InitialPress
			count = max(previous, 1)
		case 5: // MultiPressOngoing
			count = data.Current
		case 6: // MultiPressComplete
			count = data.Total
		default:
			return
		}

		c.counted[pressed] = count
		if nodeEvent.Event == 6 {
			c.counted[pressed] = 0
		}

		if count <= previous {
			return
		}

		// The first click acts at once. A second click overrides it, and each bulb sends only its newest state
		if direction == 0 && previous == 0 {
			c.toggle()
		}

		if direction == 0 && previous < 2 && count >= 2 {
			c.apply(cinema, 0)
		}

		if direction != 0 {
			c.turn(direction * (count - previous))
		}
	}
}

func (c *Controller) Toggle() {
	c.mutex.Lock()
	defer c.mutex.Unlock()

	c.toggle()
}

func (c *Controller) Turn(clicks int) {
	c.mutex.Lock()
	defer c.mutex.Unlock()

	c.turn(clicks)
}

// toggle turns every bulb on at the dial's start when any bulb is off, and otherwise turns every bulb off. The caller
// holds the mutex
func (c *Controller) toggle() {
	anyOff := false
	for _, bulb := range c.bulbs {
		anyOff = anyOff || !bulb.state.on
	}

	if anyOff {
		c.level = c.dial.Start
		c.apply(on, 0)
		return
	}

	c.apply(off, 0)
}

// turn moves the dial by clicks of the wheel, in on mode only. The caller holds the mutex
func (c *Controller) turn(clicks int) {
	if c.mode != on {
		return
	}

	// The wheel reports about every half second, so each bulb fades for that long to move smoothly between reports
	c.level = min(max(c.level+clicks*c.dial.Step, c.dial.Min), 100)
	c.apply(on, 5)
}

func (c *Controller) Scene(name string) error {
	c.mutex.Lock()
	defer c.mutex.Unlock()

	switch name {
	case "on":
		c.level = c.dial.Start
		c.apply(on, 0)
	case "off":
		c.apply(off, 0)
	case "cinema":
		c.apply(cinema, 0)
	default:
		return ErrUnknownScene
	}

	return nil
}

// apply sends every bulb its brightness for the mode, fading over transition tenths of a second. The caller holds
// the mutex
func (c *Controller) apply(mode int, transition int) {
	c.mode = mode

	for _, bulb := range c.bulbs {
		percent := 0
		switch mode {
		case on:
			percent = c.level
		case cinema:
			percent = bulb.cinema
		}

		wanted := state{false, bulb.state.level, bulb.state.mireds}
		if percent > 0 {
			wanted = state{true, max(1, (percent*254+50)/100), c.mireds}
		}

		if wanted == bulb.state {
			continue
		}

		// A replaced command may have been the one to change the colour, so its replacement must do it instead
		colour := wanted.on && wanted.mireds != bulb.state.mireds
		select {
		case replaced := <-bulb.pending:
			colour = wanted.on && (colour || replaced.colour)
		default:
		}

		bulb.pending <- command{wanted, colour, transition}
		bulb.busy = true
		bulb.state = wanted
	}
}

func (c *Controller) send(node uint64, bulb *bulb) {
	for pending := range bulb.pending {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)

		// optionsMask and optionsOverride set ExecuteIfOff, so the bulb turns on at the new colour
		if pending.colour {
			_, err := c.client.Command(ctx, "device_command", map[string]any{
				"node_id":      node,
				"endpoint_id":  1,
				"cluster_id":   0x300,
				"command_name": "MoveToColorTemperature",
				"payload":      map[string]int{"colorTemperatureMireds": pending.state.mireds, "transitionTime": 0, "optionsMask": 1, "optionsOverride": 1},
			})

			if err != nil {
				log.Printf("bulb %d: %v", node, err)
			}
		}

		levelCommand := map[string]any{"node_id": node, "endpoint_id": 1, "cluster_id": 6, "command_name": "Off", "payload": struct{}{}}
		if pending.state.on {
			levelCommand = map[string]any{
				"node_id":      node,
				"endpoint_id":  1,
				"cluster_id":   8,
				"command_name": "MoveToLevelWithOnOff",
				"payload":      map[string]int{"level": pending.state.level, "transitionTime": pending.transition, "optionsMask": 0, "optionsOverride": 0},
			}
		}

		_, err := c.client.Command(ctx, "device_command", levelCommand)
		cancel()

		if err != nil {
			log.Printf("bulb %d: %v", node, err)
		}

		c.mutex.Lock()
		bulb.busy = len(bulb.pending) > 0
		c.mutex.Unlock()
	}
}
