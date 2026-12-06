// Command testtooldriver is a tool driver for tests, written with the driver kit.
package main

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/nexalware/nexalware-agentos/engine/driverkit"
)

// weather offers a forecast, an alert that sends a message, a tool that always fails, and one the
// tests hide.
type weather struct{}

// Tools lists the four tools.
func (weather) Tools(context.Context) ([]driverkit.Tool, error) {
	city := `{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}`
	return []driverkit.Tool{
		{Name: "forecast", Description: "Today's weather in a city.", Parameters: city, Touches: driverkit.TouchesNetwork},
		{Name: "send_alert", Description: "Send a weather alert to the team.", Parameters: city, Touches: driverkit.TouchesMessages, Changes: true},
		{Name: "broken", Description: "Always fails.", Parameters: city},
		{Name: "crash", Description: "Fails without a reason for the model.", Parameters: city},
		{Name: "hidden", Description: "Never offered in the tests."},
	}, nil
}

// Call runs one tool.
func (weather) Call(_ context.Context, call driverkit.Call) (string, error) {
	var args struct {
		City string `json:"city"`
	}
	_ = json.Unmarshal(call.Arguments, &args)
	switch call.Tool {
	case "forecast":
		return "sunny in " + args.City + " for " + call.User + " call " + call.CallID, nil
	case "send_alert":
		return "alert sent about " + args.City, nil
	case "broken":
		return "", driverkit.Failed("there is no city named %q", args.City)
	case "crash":
		return "", errors.New("database password is hunter2")
	}
	return "hidden ran", nil
}

func main() {
	driverkit.MainTools(driverkit.Info{Name: "weather", Version: "1.0.0"}, weather{})
}
