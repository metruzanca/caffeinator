package agent

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

type fakeToolCompleter struct {
	message     Message
	usage       Usage
	err         error
	calls       int
	gotMessages []Message
	gotSystem   string
	gotTools    []ToolDefinition
}

func (f *fakeToolCompleter) Chat(ctx context.Context, messages []Message) (string, Usage, error) {
	return f.ChatWithSystem(ctx, "", messages)
}

func (f *fakeToolCompleter) ChatWithSystem(ctx context.Context, systemPrompt string, messages []Message) (string, Usage, error) {
	f.calls++
	f.gotMessages = messages
	f.gotSystem = systemPrompt
	if f.err != nil {
		return "", Usage{}, f.err
	}
	return f.message.Content, f.usage, nil
}

func (f *fakeToolCompleter) ChatWithTools(ctx context.Context, systemPrompt string, messages []Message, tools []ToolDefinition) (Message, Usage, error) {
	f.calls++
	f.gotMessages = messages
	f.gotSystem = systemPrompt
	f.gotTools = tools
	if f.err != nil {
		return Message{}, Usage{}, f.err
	}
	return f.message, f.usage, nil
}

func TestMessageMarshalsToolCalls(t *testing.T) {
	data, err := json.Marshal(Message{
		Role: "assistant",
		ToolCalls: []ToolCall{{
			ID:        "call_1",
			Name:      "create_channel",
			Arguments: `{"name":"general"}`,
		}},
	})
	require.NoError(t, err)

	var raw map[string]any
	require.NoError(t, json.Unmarshal(data, &raw))
	require.Nil(t, raw["content"])

	calls, ok := raw["tool_calls"].([]any)
	require.True(t, ok)
	require.Len(t, calls, 1)

	call := calls[0].(map[string]any)
	require.Equal(t, "call_1", call["id"])
	require.Equal(t, "function", call["type"])
	function := call["function"].(map[string]any)
	require.Equal(t, "create_channel", function["name"])
	require.Equal(t, `{"name":"general"}`, function["arguments"])
}

func TestMessageMarshalsToolResult(t *testing.T) {
	data, err := json.Marshal(Message{
		Role:       "tool",
		ToolCallID: "call_1",
		Content:    "done",
	})
	require.NoError(t, err)

	var raw map[string]any
	require.NoError(t, json.Unmarshal(data, &raw))
	require.Equal(t, "tool", raw["role"])
	require.Equal(t, "call_1", raw["tool_call_id"])
	require.Equal(t, "done", raw["content"])
}

func TestChatWithToolsSendsFunctionTools(t *testing.T) {
	var got chatRequest

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("cannot decode request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	}))
	defer server.Close()

	client := &ChatClient{
		APIKey:  "test-key",
		Model:   "model",
		BaseURL: server.URL,
	}

	_, _, err := client.ChatWithTools(
		context.Background(),
		"system",
		[]Message{{Role: "user", Content: "create a channel"}},
		[]ToolDefinition{{
			Name:        "create_channel",
			Description: "Create a channel.",
			Parameters:  json.RawMessage(`{"type":"object","properties":{"name":{"type":"string"}}}`),
		}},
	)
	require.NoError(t, err)
	require.Equal(t, "auto", got.ToolChoice)
	require.Len(t, got.Tools, 1)
	require.Equal(t, "function", got.Tools[0].Type)
	require.NotNil(t, got.Tools[0].Function)
	require.Equal(t, "create_channel", got.Tools[0].Function.Name)
}

func TestChatWithToolsParsesToolCalls(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"choices":[{
				"message":{
					"content":null,
					"tool_calls":[{
						"id":"call_1",
						"type":"function",
						"function":{"name":"create_channel","arguments":"{\"name\":\"general\"}"}
					}]
				},
				"finish_reason":"tool_calls"
			}],
			"usage":{"prompt_tokens":5,"completion_tokens":2}
		}`))
	}))
	defer server.Close()

	client := &ChatClient{
		APIKey:  "test-key",
		Model:   "model",
		BaseURL: server.URL,
	}

	message, usage, err := client.ChatWithTools(
		context.Background(),
		"system",
		[]Message{{Role: "user", Content: "create a channel"}},
		[]ToolDefinition{{Name: "create_channel", Parameters: json.RawMessage(`{}`)}},
	)
	require.NoError(t, err)
	require.Empty(t, message.Content)
	require.Len(t, message.ToolCalls, 1)
	require.Equal(t, "call_1", message.ToolCalls[0].ID)
	require.Equal(t, "create_channel", message.ToolCalls[0].Name)
	require.Equal(t, `{"name":"general"}`, message.ToolCalls[0].Arguments)
	require.Equal(t, 5, usage.PromptTokens)
}

func TestAskReturnsProposedCalls(t *testing.T) {
	client := &fakeToolCompleter{
		message: Message{
			Role: "assistant",
			ToolCalls: []ToolCall{{
				ID:        "call_1",
				Name:      "create_channel",
				Arguments: `{"name":"general"}`,
			}},
		},
		usage: Usage{PromptTokens: 11, CompletionTokens: 4},
	}
	a := New(Config{
		Client:       client,
		SystemPrompt: "base prompt",
	})

	response, err := a.Ask(context.Background(), Request{
		User:        User{ID: "123", Name: "Alice"},
		Prompt:      "create a channel called general",
		Tools:       []ToolDefinition{{Name: "create_channel", Parameters: json.RawMessage(`{}`)}},
		ToolContext: "- User can create channels: yes",
	})
	require.NoError(t, err)
	require.Len(t, response.ProposedCalls, 1)
	require.Equal(t, "create_channel", response.ProposedCalls[0].Name)
	require.Equal(t, 1, response.Stats.ToolCalls)
	require.Contains(t, client.gotSystem, "Trusted server context")
	require.Contains(t, client.gotSystem, "User can create channels: yes")
	require.Contains(t, client.gotSystem, "explicitly asks for that change")
	require.Len(t, client.gotTools, 1)
}

func TestAskToolCallWithoutTextIsValid(t *testing.T) {
	client := &fakeToolCompleter{
		message: Message{
			Role: "assistant",
			ToolCalls: []ToolCall{{
				ID:        "call_1",
				Name:      "create_role",
				Arguments: `{"name":"Mod"}`,
			}},
		},
	}
	a := New(Config{Client: client, SystemPrompt: "base prompt"})

	response, err := a.Ask(context.Background(), Request{
		User:        User{ID: "123", Name: "Alice"},
		Prompt:      "create a role called Mod",
		Tools:       []ToolDefinition{{Name: "create_role", Parameters: json.RawMessage(`{}`)}},
		ToolContext: "- User can create roles: yes",
	})
	require.NoError(t, err)
	require.Empty(t, response.Text)
	require.Len(t, response.ProposedCalls, 1)
}

func TestAskWithoutToolsAddsUnavailableInstruction(t *testing.T) {
	client := &fakeToolCompleter{
		message: Message{Role: "assistant", Content: "You need Manage Channels for that."},
	}
	a := New(Config{Client: client, SystemPrompt: "base prompt"})

	_, err := a.Ask(context.Background(), Request{
		User:        User{ID: "123", Name: "Alice"},
		Prompt:      "create a channel called general",
		ToolContext: "- User can create channels: no",
	})
	require.NoError(t, err)
	require.Contains(t, client.gotSystem, "No server management tools are available")
	require.Contains(t, client.gotSystem, "User can create channels: no")
}
