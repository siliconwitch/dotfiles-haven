// Package devices adds, removes and watches Matter devices.
package devices

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"lights/matter"
)

// Pair commissions a device over Bluetooth onto haven's Thread network and prints its node ID.
func Pair(ctx context.Context, client *matter.Client, code string, out io.Writer) error {
	request, err := http.NewRequestWithContext(ctx, "GET", "http://127.0.0.1:8081/node/dataset/active", nil)

	if err != nil {
		return err
	}

	request.Header.Set("Accept", "text/plain")
	response, err := http.DefaultClient.Do(request)

	if err != nil {
		return fmt.Errorf("Thread dataset: %w", err)
	}

	dataset, err := io.ReadAll(response.Body)
	response.Body.Close()

	if err != nil {
		return fmt.Errorf("Thread dataset: %w", err)
	}

	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("Thread dataset: %s", response.Status)
	}

	_, err = client.Command(ctx, "set_thread_dataset", map[string]string{"dataset": strings.TrimSpace(string(dataset))})

	if err != nil {
		return err
	}

	result, err := client.Command(ctx, "commission_with_code", map[string]string{"code": code})

	if err != nil {
		return err
	}

	var node matter.Node
	err = json.Unmarshal(result, &node)

	if err != nil {
		return fmt.Errorf("commission_with_code: %w", err)
	}

	var vendor, product string
	json.Unmarshal(node.Attributes["0/40/1"], &vendor)
	json.Unmarshal(node.Attributes["0/40/3"], &product)
	fmt.Fprintf(out, "node %d: %s %s\n", node.ID, vendor, product)

	// A sleepy remote that supports check-in wakes haven when it loses its subscription, instead of holding presses until haven resubscribes
	if node.Attributes["0/70/65532"] == nil {
		return nil
	}

	_, err = client.Command(ctx, "register_icd", map[string]any{"node_id": node.ID, "allow_multi_admin": true})

	if err != nil {
		fmt.Fprintf(out, "node %d: not registered for check-in: %v\n", node.ID, err)
	}

	return nil
}

func Remove(ctx context.Context, client *matter.Client, node uint64) error {
	_, err := client.Command(ctx, "remove_node", map[string]uint64{"node_id": node})

	return err
}

// Watch prints every event the devices send, such as each press and turn of a remote.
func Watch(ctx context.Context, client *matter.Client, out io.Writer) error {
	_, err := client.Listen(ctx)

	if err != nil {
		return err
	}

	for event := range client.Events {
		if event.Name != "node_event" {
			continue
		}

		var nodeEvent matter.NodeEvent
		err = json.Unmarshal(event.Data, &nodeEvent)

		if err != nil {
			return err
		}

		fmt.Fprintf(out, "node %d endpoint %d cluster 0x%x event %d %s\n", nodeEvent.Node, nodeEvent.Endpoint, nodeEvent.Cluster, nodeEvent.Event, nodeEvent.Data)
	}

	return fmt.Errorf("matterjs-server closed the connection")
}
