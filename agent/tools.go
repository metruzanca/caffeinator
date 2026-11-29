package agent

import "encoding/json"

// ToolDefinition describes a function tool the model may call.
type ToolDefinition struct {
	Name        string
	Description string
	Parameters  json.RawMessage
}

// ToolCall is one function call returned by the model.
type ToolCall struct {
	ID        string
	Type      string
	Name      string
	Arguments string
}

// ToolCallFunction is the nested function object in the OpenRouter wire format.
type ToolCallFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

// MarshalJSON writes the OpenAI-compatible nested tool call shape.
func (t ToolCall) MarshalJSON() ([]byte, error) {
	callType := t.Type
	if callType == "" {
		callType = "function"
	}
	return json.Marshal(struct {
		ID       string           `json:"id"`
		Type     string           `json:"type"`
		Function ToolCallFunction `json:"function"`
	}{
		ID:   t.ID,
		Type: callType,
		Function: ToolCallFunction{
			Name:      t.Name,
			Arguments: t.Arguments,
		},
	})
}

// UnmarshalJSON reads the OpenAI-compatible nested tool call shape.
func (t *ToolCall) UnmarshalJSON(data []byte) error {
	var wire struct {
		ID       string           `json:"id"`
		Type     string           `json:"type"`
		Function ToolCallFunction `json:"function"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	t.ID = wire.ID
	t.Type = wire.Type
	t.Name = wire.Function.Name
	t.Arguments = wire.Function.Arguments
	return nil
}
