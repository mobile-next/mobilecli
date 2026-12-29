package server

import (
	"context"
	"encoding/json"

	"github.com/mobile-next/mobilecli/internal/commands"
)

const networkPollMethod = "device.network.poll"

func handleNetworkEnable(params json.RawMessage) (any, error) {
	req, err := unmarshal[commands.NetworkEnableRequest](params)
	if err != nil {
		return nil, err
	}
	return resultOf(commands.NetworkEnableCommand(req))
}

func handleNetworkPoll(params json.RawMessage) (any, error) {
	return pollNetwork(context.Background(), params)
}

func pollNetwork(ctx context.Context, params json.RawMessage) (any, error) {
	req, err := unmarshal[commands.NetworkPollRequest](params)
	if err != nil {
		return nil, err
	}
	return resultOf(commands.NetworkPollCommand(ctx, req))
}

func handleNetworkFulfill(params json.RawMessage) (any, error) {
	req, err := unmarshal[commands.NetworkSessionFulfillRequest](params)
	if err != nil {
		return nil, err
	}
	return voidOf(commands.NetworkSessionFulfillCommand(req))
}

func handleNetworkContinue(params json.RawMessage) (any, error) {
	req, err := unmarshal[commands.NetworkSessionContinueRequest](params)
	if err != nil {
		return nil, err
	}
	return voidOf(commands.NetworkSessionContinueCommand(req))
}

func handleNetworkAbort(params json.RawMessage) (any, error) {
	req, err := unmarshal[commands.NetworkSessionAbortRequest](params)
	if err != nil {
		return nil, err
	}
	return voidOf(commands.NetworkSessionAbortCommand(req))
}

func handleNetworkFetch(params json.RawMessage) (any, error) {
	req, err := unmarshal[commands.NetworkSessionFetchRequest](params)
	if err != nil {
		return nil, err
	}
	return voidOf(commands.NetworkSessionFetchCommand(req))
}

func handleNetworkDisable(params json.RawMessage) (any, error) {
	req, err := unmarshal[commands.NetworkDisableRequest](params)
	if err != nil {
		return nil, err
	}
	return voidOf(commands.NetworkDisableCommand(req))
}
