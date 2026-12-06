package control

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"lights/matter"
)

func TestHandleEvent(t *testing.T) {
	const (
		living  = 1
		jackets = 4
		hall    = 5
		remote  = 10
	)
	type press struct {
		endpoint, event, count int
		age                    int64 // milliseconds between the press and its arrival
	}
	clockwise, counterclockwise, click := 1, 2, 3
	pause := 0 // stands for 20 minutes without events
	dark := state{false, 254, 370}
	lit := state{true, 178, 370}

	tests := []struct {
		name       string
		mode       int
		dial       int
		before     map[uint64]state
		events     []press
		requests   []func(*Controller) // made after the events, as the HTTP handlers make them
		after      map[uint64]*state   // nil for no command
		transition int
		unknown    bool // the remote's clock is not yet known
	}{
		{
			name:   "single click with a bulb off turns everything on at the start brightness",
			mode:   cinema,
			dial:   40,
			before: map[uint64]state{living: dark, jackets: {true, 76, 370}, hall: dark},
			events: []press{{click, 1, 0, 0}, {click, 6, 1, 0}},
			after:  map[uint64]*state{living: &lit, jackets: &lit, hall: &lit},
		},
		{
			name:   "single click with every bulb on turns everything off",
			mode:   on,
			dial:   70,
			before: map[uint64]state{living: lit, jackets: lit, hall: lit},
			events: []press{{click, 1, 0, 0}, {click, 6, 1, 0}},
			after:  map[uint64]*state{living: {false, 178, 370}, jackets: {false, 178, 370}, hall: {false, 178, 370}},
		},
		{
			name:   "double click lights only the jackets bulb",
			mode:   on,
			dial:   70,
			before: map[uint64]state{living: lit, jackets: lit, hall: lit},
			events: []press{{click, 1, 0, 0}, {click, 5, 2, 0}, {click, 6, 2, 0}},
			after:  map[uint64]*state{living: {false, 178, 370}, jackets: {true, 76, 370}, hall: {false, 178, 370}},
		},
		{
			name:   "double click from off ends in cinema mode",
			mode:   off,
			dial:   70,
			before: map[uint64]state{living: dark, jackets: dark, hall: dark},
			events: []press{{click, 1, 0, 0}, {click, 5, 2, 0}},
			after:  map[uint64]*state{living: {false, 178, 370}, jackets: {true, 76, 370}, hall: {false, 178, 370}},
		},
		{
			name:   "double click reported only by MultiPressComplete still ends in cinema mode",
			mode:   on,
			dial:   70,
			before: map[uint64]state{living: lit, jackets: lit, hall: lit},
			events: []press{{click, 1, 0, 0}, {click, 6, 2, 0}},
			after:  map[uint64]*state{living: {false, 178, 370}, jackets: {true, 76, 370}, hall: {false, 178, 370}},
		},
		{
			name:   "a click after a lost MultiPressComplete is a single click",
			mode:   off,
			dial:   70,
			before: map[uint64]state{living: dark, jackets: dark, hall: dark},
			events: []press{{click, 1, 0, 0}, {pause, 0, 0, 0}, {click, 1, 0, 0}},
			after:  map[uint64]*state{living: {false, 178, 370}, jackets: {false, 178, 370}, hall: {false, 178, 370}},
		},
		{
			name:   "a repeated InitialPress within a click sequence is not a click",
			mode:   on,
			dial:   70,
			before: map[uint64]state{living: lit, jackets: lit, hall: lit},
			events: []press{{click, 1, 0, 0}, {click, 1, 0, 0}},
			after:  map[uint64]*state{living: {false, 178, 370}, jackets: {false, 178, 370}, hall: {false, 178, 370}},
		},
		{
			name:       "a fast turn moves by the count, not by the InitialPress events",
			mode:       on,
			dial:       30,
			before:     map[uint64]state{living: {true, 76, 370}, jackets: {true, 76, 370}, hall: {true, 76, 370}},
			events:     []press{{clockwise, 1, 0, 0}, {clockwise, 1, 0, 0}, {clockwise, 5, 6, 0}, {clockwise, 1, 0, 0}, {clockwise, 5, 13, 0}, {clockwise, 6, 13, 0}},
			after:      map[uint64]*state{living: {true, 241, 370}, jackets: {true, 241, 370}, hall: {true, 241, 370}},
			transition: 5,
		},
		{
			name:       "each click of the wheel brightens every bulb by one step",
			mode:       on,
			dial:       70,
			before:     map[uint64]state{living: lit, jackets: lit, hall: lit},
			events:     []press{{clockwise, 1, 0, 0}, {clockwise, 5, 2, 0}, {clockwise, 5, 3, 0}, {clockwise, 6, 3, 0}},
			after:      map[uint64]*state{living: {true, 216, 370}, jackets: {true, 216, 370}, hall: {true, 216, 370}},
			transition: 5,
		},
		{
			name:   "brightening stops at 100 percent",
			mode:   on,
			dial:   100,
			before: map[uint64]state{living: {true, 254, 370}, jackets: {true, 254, 370}, hall: {true, 254, 370}},
			events: []press{{clockwise, 1, 0, 0}, {clockwise, 6, 1, 0}},
			after:  map[uint64]*state{},
		},
		{
			name:   "dimming stops at 5 percent",
			mode:   on,
			dial:   5,
			before: map[uint64]state{living: {true, 13, 370}, jackets: {true, 13, 370}, hall: {true, 13, 370}},
			events: []press{{counterclockwise, 1, 0, 0}, {counterclockwise, 6, 1, 0}},
			after:  map[uint64]*state{},
		},
		{
			name:   "the wheel does nothing in cinema mode",
			mode:   cinema,
			dial:   70,
			before: map[uint64]state{living: dark, jackets: {true, 76, 370}, hall: dark},
			events: []press{{clockwise, 1, 0, 0}, {clockwise, 6, 1, 0}},
			after:  map[uint64]*state{},
		},
		{
			name:   "turning on from off also sets the colour temperature",
			mode:   off,
			dial:   70,
			before: map[uint64]state{living: {false, 254, 250}, jackets: dark, hall: dark},
			events: []press{{click, 1, 0, 0}, {click, 6, 1, 0}},
			after:  map[uint64]*state{living: &lit, jackets: &lit, hall: &lit},
		},
		{
			name:   "a click replayed minutes after it happened is ignored",
			mode:   off,
			dial:   70,
			before: map[uint64]state{living: dark, jackets: dark, hall: dark},
			events: []press{{click, 1, 0, 0}, {click, 6, 1, 0}, {pause, 0, 0, 0}, {click, 1, 0, 600000}, {click, 6, 1, 600000}},
			after:  map[uint64]*state{living: &lit, jackets: &lit, hall: &lit},
		},
		{
			name:   "a click a few seconds late is still a click",
			mode:   off,
			dial:   70,
			before: map[uint64]state{living: dark, jackets: dark, hall: dark},
			events: []press{{click, 1, 0, 0}, {click, 6, 1, 0}, {pause, 0, 0, 0}, {click, 1, 0, 2000}, {click, 6, 1, 2000}},
			after:  map[uint64]*state{living: {false, 178, 370}, jackets: {false, 178, 370}, hall: {false, 178, 370}},
		},
		{
			name:   "a click on a remote whose clock ran 1.5% slow for 20 minutes is still a click",
			mode:   off,
			dial:   70,
			before: map[uint64]state{living: dark, jackets: dark, hall: dark},
			events: []press{{click, 1, 0, 0}, {click, 6, 1, 0}, {pause, 0, 0, 0}, {click, 1, 0, 18000}, {click, 6, 1, 18000}},
			after:  map[uint64]*state{living: {false, 178, 370}, jackets: {false, 178, 370}, hall: {false, 178, 370}},
		},
		{
			name:    "a click before the remote's clock is known is ignored",
			mode:    off,
			dial:    70,
			before:  map[uint64]state{living: dark, jackets: dark, hall: dark},
			events:  []press{{click, 1, 0, 0}, {click, 6, 1, 0}},
			after:   map[uint64]*state{},
			unknown: true,
		},
		{
			name:     "a toggle request with a bulb off turns everything on at the start brightness",
			mode:     cinema,
			dial:     40,
			before:   map[uint64]state{living: dark, jackets: {true, 76, 370}, hall: dark},
			requests: []func(*Controller){(*Controller).Toggle},
			after:    map[uint64]*state{living: &lit, jackets: &lit, hall: &lit},
		},
		{
			name:     "a toggle request with every bulb on turns everything off",
			mode:     on,
			dial:     70,
			before:   map[uint64]state{living: lit, jackets: lit, hall: lit},
			requests: []func(*Controller){(*Controller).Toggle},
			after:    map[uint64]*state{living: {false, 178, 370}, jackets: {false, 178, 370}, hall: {false, 178, 370}},
		},
		{
			name:       "each dial request moves every bulb by one step",
			mode:       on,
			dial:       70,
			before:     map[uint64]state{living: lit, jackets: lit, hall: lit},
			requests:   []func(*Controller){func(c *Controller) { c.Turn(-1) }, func(c *Controller) { c.Turn(-1) }},
			after:      map[uint64]*state{living: {true, 152, 370}, jackets: {true, 152, 370}, hall: {true, 152, 370}},
			transition: 5,
		},
		{
			name:     "a dial request does nothing in cinema mode",
			mode:     cinema,
			dial:     70,
			before:   map[uint64]state{living: dark, jackets: {true, 76, 370}, hall: dark},
			requests: []func(*Controller){func(c *Controller) { c.Turn(1) }},
			after:    map[uint64]*state{},
		},
		{
			name:   "an event from an unknown endpoint does nothing",
			mode:   off,
			dial:   70,
			before: map[uint64]state{living: dark, jackets: dark, hall: dark},
			events: []press{{9, 1, 0, 0}, {9, 6, 1, 0}},
			after:  map[uint64]*state{},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			controller := &Controller{
				dial:    Dial{Start: 70, Min: 5, Step: 5},
				mireds:  370,
				mode:    test.mode,
				level:   test.dial,
				buttons: map[button]int{{remote, clockwise}: 1, {remote, counterclockwise}: -1, {remote, click}: 0},
				counted: map[button]int{},
				heard:   map[button]time.Time{},
				clocks:  map[uint64]clock{remote: {time.Now().UnixMilli() - 3600000, 0}},
				bulbs: map[uint64]*bulb{
					living:  {cinema: 0},
					jackets: {cinema: 30},
					hall:    {cinema: 0},
				},
			}
			if test.unknown {
				controller.clocks = map[uint64]clock{}
			}

			for node, bulb := range controller.bulbs {
				bulb.state = test.before[node]
				bulb.pending = make(chan command, 1)
			}

			for _, press := range test.events {
				if press.endpoint == pause {
					for pressed, heard := range controller.heard {
						controller.heard[pressed] = heard.Add(-2 * time.Second)
					}
					for node, last := range controller.clocks {
						controller.clocks[node] = clock{last.timestamp - 1200000, last.delay}
					}
					continue
				}

				data := fmt.Sprintf(`{"currentNumberOfPressesCounted":%d,"totalNumberOfPressesCounted":%d}`, press.count, press.count)
				timestamp := time.Now().UnixMilli() - press.age
				nodeEvent := fmt.Sprintf(`{"node_id":%d,"endpoint_id":%d,"cluster_id":59,"event_id":%d,"timestamp":%d,"data":%s}`, remote, press.endpoint, press.event, timestamp, data)
				controller.HandleEvent(matter.Event{Name: "node_event", Data: json.RawMessage(nodeEvent)})
			}

			for _, request := range test.requests {
				request(controller)
			}

			for node, bulb := range controller.bulbs {
				var sent *state
				select {
				case pending := <-bulb.pending:
					sent = &pending.state
					if pending.colour != (pending.state.on && test.before[node].mireds != pending.state.mireds) {
						t.Errorf("bulb %d: colour command %v", node, pending.colour)
					}

					if pending.transition != test.transition {
						t.Errorf("bulb %d: transition %d, want %d", node, pending.transition, test.transition)
					}
				default:
				}

				want := test.after[node]
				if (sent == nil) != (want == nil) || (sent != nil && *sent != *want) {
					t.Errorf("bulb %d: sent %+v, want %+v", node, sent, want)
				}
			}
		})
	}
}

func TestScene(t *testing.T) {
	controller := &Controller{bulbs: map[uint64]*bulb{}}
	err := controller.Scene("party")

	if err != ErrUnknownScene {
		t.Errorf("Scene(party) = %v, want ErrUnknownScene", err)
	}
}
