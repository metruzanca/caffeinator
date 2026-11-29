package agent

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type fakeRouteClient struct {
	response    string
	err         error
	delay       time.Duration
	calls       int
	gotSystem   string
	gotMessages []Message
}

func (f *fakeRouteClient) Chat(ctx context.Context, messages []Message) (string, Usage, error) {
	return f.ChatWithSystem(ctx, "", messages)
}

func (f *fakeRouteClient) ChatWithSystem(ctx context.Context, systemPrompt string, messages []Message) (string, Usage, error) {
	f.calls++
	f.gotSystem = systemPrompt
	f.gotMessages = messages

	if f.delay > 0 {
		select {
		case <-time.After(f.delay):
		case <-ctx.Done():
			return "", Usage{}, ctx.Err()
		}
	}
	if f.err != nil {
		return "", Usage{}, f.err
	}
	return f.response, Usage{PromptTokens: 7, CompletionTokens: 2}, nil
}

func TestRouterRoutesManagement(t *testing.T) {
	client := &fakeRouteClient{response: `{"route":"management"}`}
	router := NewRouter(client, time.Second, 2)

	route, usage, err := router.Route(context.Background(), "create a channel called standup")
	require.NoError(t, err)
	require.Equal(t, RouteManagement, route)
	require.Equal(t, 7, usage.PromptTokens)
	require.Equal(t, 1, client.calls)
	require.Contains(t, client.gotSystem, "JSON only")
	require.Len(t, client.gotMessages, 1)
	require.Equal(t, "create a channel called standup", client.gotMessages[0].Content)
}

func TestRouterRoutesChat(t *testing.T) {
	client := &fakeRouteClient{response: `{"route":"chat"}`}
	router := NewRouter(client, time.Second, 2)

	route, _, err := router.Route(context.Background(), "what is a channel?")
	require.NoError(t, err)
	require.Equal(t, RouteChat, route)
}

func TestRouterInvalidJSONFallsBackToChat(t *testing.T) {
	client := &fakeRouteClient{response: "management please"}
	router := NewRouter(client, time.Second, 2)

	route, _, err := router.Route(context.Background(), "create a channel")
	require.Error(t, err)
	require.Equal(t, RouteChat, route)
}

func TestRouterUnknownRouteFallsBackToChat(t *testing.T) {
	client := &fakeRouteClient{response: `{"route":"lookup"}`}
	router := NewRouter(client, time.Second, 2)

	route, _, err := router.Route(context.Background(), "what channels are there?")
	require.Error(t, err)
	require.Equal(t, RouteChat, route)
}

func TestRouterSkipsEmptyMessage(t *testing.T) {
	client := &fakeRouteClient{response: `{"route":"management"}`}
	router := NewRouter(client, time.Second, 2)

	route, _, err := router.Route(context.Background(), "   ")
	require.NoError(t, err)
	require.Equal(t, RouteChat, route)
	require.Equal(t, 0, client.calls)
}

func TestRouterFailureFallsBackToChat(t *testing.T) {
	client := &fakeRouteClient{err: errors.New("provider down")}
	router := NewRouter(client, time.Second, 2)

	route, _, err := router.Route(context.Background(), "create a role called AIC")
	require.Error(t, err)
	require.Equal(t, RouteChat, route)
}

func TestRouterTimeoutFallsBackToChat(t *testing.T) {
	client := &fakeRouteClient{response: `{"route":"management"}`, delay: 50 * time.Millisecond}
	router := NewRouter(client, 5*time.Millisecond, 2)

	route, _, err := router.Route(context.Background(), "create a channel")
	require.Error(t, err)
	require.Equal(t, RouteChat, route)
}

func TestNilRouterFallsBackToChat(t *testing.T) {
	var router *Router

	route, _, err := router.Route(context.Background(), "create a channel")
	require.Error(t, err)
	require.Equal(t, RouteChat, route)
}
