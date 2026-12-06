// lights controls haven's Matter bulbs from Matter remotes and scene requests, through matterjs-server.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strconv"

	"lights/control"
	"lights/devices"
	"lights/matter"
)

const usage = `usage:
  lights run <config.json>  control the bulbs from the remotes and serve POST /scene/<name>, /toggle and /dial/<up|down>
  lights pair <code>        add a device with its Matter pairing code
  lights remove <node>      remove a device
  lights watch              print the events devices send`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}

	ctx := context.Background()
	client, err := matter.Dial(ctx, "ws://127.0.0.1:5580/ws")

	if err != nil {
		log.Fatal(err)
	}

	switch {
	case os.Args[1] == "run" && len(os.Args) == 3:
		data, err := os.ReadFile(os.Args[2])

		if err != nil {
			log.Fatal(err)
		}

		var config control.Config
		err = json.Unmarshal(data, &config)

		if err != nil {
			log.Fatalf("%s: %v", os.Args[2], err)
		}

		controller, err := control.New(ctx, client, config)

		if err != nil {
			log.Fatal(err)
		}

		http.HandleFunc("POST /scene/{name}", func(w http.ResponseWriter, r *http.Request) {
			err := controller.Scene(r.PathValue("name"))

			if errors.Is(err, control.ErrUnknownScene) {
				http.NotFound(w, r)
				return
			}

			w.WriteHeader(http.StatusNoContent)
		})
		http.HandleFunc("POST /toggle", func(w http.ResponseWriter, r *http.Request) {
			controller.Toggle()
			w.WriteHeader(http.StatusNoContent)
		})
		http.HandleFunc("POST /dial/up", func(w http.ResponseWriter, r *http.Request) {
			controller.Turn(1)
			w.WriteHeader(http.StatusNoContent)
		})
		http.HandleFunc("POST /dial/down", func(w http.ResponseWriter, r *http.Request) {
			controller.Turn(-1)
			w.WriteHeader(http.StatusNoContent)
		})
		go func() {
			log.Fatal(http.ListenAndServe(config.Listen, nil))
		}()

		for event := range client.Events {
			controller.HandleEvent(event)
		}

		log.Fatal("matterjs-server closed the connection")

	case os.Args[1] == "pair" && len(os.Args) == 3:
		err = devices.Pair(ctx, client, os.Args[2], os.Stdout)

	case os.Args[1] == "remove" && len(os.Args) == 3:
		node, err := strconv.ParseUint(os.Args[2], 10, 64)

		if err != nil {
			log.Fatal(err)
		}

		err = devices.Remove(ctx, client, node)

		if err != nil {
			log.Fatal(err)
		}

	case os.Args[1] == "watch" && len(os.Args) == 2:
		err = devices.Watch(ctx, client, os.Stdout)

	default:
		fmt.Fprintln(os.Stderr, usage)
		os.Exit(2)
	}

	if err != nil {
		log.Fatal(err)
	}
}
