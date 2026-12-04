package control

import (
	"encoding/json"
	"fmt"
	"testing"

	"lights/matter"
)

func TestHandleEvent(t *testing.T) {
	const (
		living  = 1
		jackets = 4
		hall    = 5
		remote  = 10
	)
	type press struct{ endpoint, event, count int }
	clockwise, counterclockwise, click := 1, 2, 3
	dark := state{false, 254, 370}

	tests := []struct {
		name   string
		mode   int
		dial   int
		before map[uint64]state
		events []press
		after  map[uint64]*state // nil for no command
	}{
		{
			name:   "single click with a bulb off turns everything on",
			mode:   cinema,
			dial:   70,
			before: map[uint64]state{living: dark, jackets: {true, 76, 370}, hall: dark},
			events: []press{{click, 1, 0}, {click, 6, 1}},
			after:  map[uint64]*state{living: {true, 102, 370}, jackets: {true, 152, 370}, hall: {true, 152, 370}},
		},
		{
			name:   "single click with every bulb on turns everything off",
			mode:   on,
			dial:   40,
			before: map[uint64]state{living: {true, 102, 370}, jackets: {true, 152, 370}, hall: {true, 152, 370}},
			events: []press{{click, 1, 0}, {click, 6, 1}},
			after:  map[uint64]*state{living: {false, 102, 370}, jackets: {false, 152, 370}, hall: {false, 152, 370}},
		},
		{
			name:   "double click lights only the jackets bulb",
			mode:   on,
			dial:   40,
			before: map[uint64]state{living: {true, 102, 370}, jackets: {true, 152, 370}, hall: {true, 152, 370}},
			events: []press{{click, 1, 0}, {click, 5, 2}, {click, 6, 2}},
			after:  map[uint64]*state{living: {false, 102, 370}, jackets: {true, 76, 370}, hall: {false, 152, 370}},
		},
		{
			name:   "double click from off ends in cinema mode",
			mode:   off,
			dial:   40,
			before: map[uint64]state{living: dark, jackets: dark, hall: dark},
			events: []press{{click, 1, 0}, {click, 5, 2}},
			after:  map[uint64]*state{living: {false, 102, 370}, jackets: {true, 76, 370}, hall: {false, 152, 370}},
		},
		{
			name:   "double click reported only by MultiPressComplete still ends in cinema mode",
			mode:   on,
			dial:   40,
			before: map[uint64]state{living: {true, 102, 370}, jackets: {true, 152, 370}, hall: {true, 152, 370}},
			events: []press{{click, 1, 0}, {click, 6, 2}},
			after:  map[uint64]*state{living: {false, 102, 370}, jackets: {true, 76, 370}, hall: {false, 152, 370}},
		},
		{
			name:   "a click after a lost MultiPressComplete is a single click",
			mode:   off,
			dial:   40,
			before: map[uint64]state{living: dark, jackets: dark, hall: dark},
			events: []press{{click, 1, 0}, {click, 1, 0}},
			after:  map[uint64]*state{living: {false, 102, 370}, jackets: {false, 152, 370}, hall: {false, 152, 370}},
		},
		{
			name:   "each click of the wheel brightens by one step",
			mode:   on,
			dial:   40,
			before: map[uint64]state{living: {true, 102, 370}, jackets: {true, 152, 370}, hall: {true, 152, 370}},
			events: []press{{clockwise, 1, 0}, {clockwise, 5, 2}, {clockwise, 5, 3}, {clockwise, 6, 3}},
			after:  map[uint64]*state{living: {true, 140, 370}, jackets: {true, 191, 370}, hall: {true, 191, 370}},
		},
		{
			name:   "hall lights stop at 100 percent while the living room keeps brightening",
			mode:   on,
			dial:   80,
			before: map[uint64]state{living: {true, 203, 370}, jackets: {true, 254, 370}, hall: {true, 254, 370}},
			events: []press{{clockwise, 1, 0}, {clockwise, 6, 1}},
			after:  map[uint64]*state{living: {true, 216, 370}},
		},
		{
			name:   "dimming from full reduces the living room first",
			mode:   on,
			dial:   100,
			before: map[uint64]state{living: {true, 254, 370}, jackets: {true, 254, 370}, hall: {true, 254, 370}},
			events: []press{{counterclockwise, 1, 0}, {counterclockwise, 6, 1}},
			after:  map[uint64]*state{living: {true, 241, 370}},
		},
		{
			name:   "dimming stops when the living room reaches 5 percent",
			mode:   on,
			dial:   5,
			before: map[uint64]state{living: {true, 13, 370}, jackets: {true, 64, 370}, hall: {true, 64, 370}},
			events: []press{{counterclockwise, 1, 0}, {counterclockwise, 6, 1}},
			after:  map[uint64]*state{},
		},
		{
			name:   "the wheel does nothing in cinema mode",
			mode:   cinema,
			dial:   40,
			before: map[uint64]state{living: dark, jackets: {true, 76, 370}, hall: dark},
			events: []press{{clockwise, 1, 0}, {clockwise, 6, 1}},
			after:  map[uint64]*state{},
		},
		{
			name:   "turning on from off also sets the colour temperature",
			mode:   off,
			dial:   40,
			before: map[uint64]state{living: {false, 254, 250}, jackets: dark, hall: dark},
			events: []press{{click, 1, 0}, {click, 6, 1}},
			after:  map[uint64]*state{living: {true, 102, 370}, jackets: {true, 152, 370}, hall: {true, 152, 370}},
		},
		{
			name:   "an event from an unknown endpoint does nothing",
			mode:   off,
			dial:   40,
			before: map[uint64]state{living: dark, jackets: dark, hall: dark},
			events: []press{{9, 1, 0}, {9, 6, 1}},
			after:  map[uint64]*state{},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			controller := &Controller{
				dial:    Dial{Start: 40, Min: 5, Step: 5},
				mireds:  370,
				mode:    test.mode,
				level:   test.dial,
				buttons: map[button]int{{remote, clockwise}: 1, {remote, counterclockwise}: -1, {remote, click}: 0},
				counted: map[button]int{},
				bulbs: map[uint64]*bulb{
					living:  {offset: 0, cinema: 0},
					jackets: {offset: 20, cinema: 30},
					hall:    {offset: 20, cinema: 0},
				},
			}
			for node, bulb := range controller.bulbs {
				bulb.state = test.before[node]
				bulb.pending = make(chan command, 1)
			}

			for _, press := range test.events {
				data := fmt.Sprintf(`{"currentNumberOfPressesCounted":%d,"totalNumberOfPressesCounted":%d}`, press.count, press.count)
				nodeEvent := fmt.Sprintf(`{"node_id":%d,"endpoint_id":%d,"cluster_id":59,"event_id":%d,"data":%s}`, remote, press.endpoint, press.event, data)
				controller.HandleEvent(matter.Event{Name: "node_event", Data: json.RawMessage(nodeEvent)})
			}

			for node, bulb := range controller.bulbs {
				var sent *state
				select {
				case pending := <-bulb.pending:
					sent = &pending.state
					if pending.colour != (pending.state.on && test.before[node].mireds != pending.state.mireds) {
						t.Errorf("bulb %d: colour command %v", node, pending.colour)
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
