package server

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/bwmarrin/discordgo"
	"github.com/metruzanca/caffeinator/agent"
)

const (
	maxProposalActions = 5
	maxNameRunes       = 100
	maxTopicRunes      = 1024
)

var (
	createChannelTool = agent.ToolDefinition{
		Name:        "create_channel",
		Description: "Create a text, voice, or category channel in this Discord server. Only call when the current user explicitly asks to create a channel.",
		Parameters: mustToolSchema(`{
			"type": "object",
			"properties": {
				"name": {"type": "string", "description": "Channel name, 1 to 100 characters."},
				"type": {"type": "string", "enum": ["text", "voice", "category"], "description": "Channel type. Defaults to text."},
				"category": {"type": "string", "description": "Optional category ID or exact category name for a text or voice channel."},
				"topic": {"type": "string", "description": "Optional topic for a text channel. Ignored for other types."}
			},
			"required": ["name"],
			"additionalProperties": false
		}`),
	}
	createRoleTool = agent.ToolDefinition{
		Name:        "create_role",
		Description: "Create a Discord role in this server. Only call when the current user explicitly asks to create a role.",
		Parameters: mustToolSchema(`{
			"type": "object",
			"properties": {
				"name": {"type": "string", "description": "Role name, 1 to 100 characters."},
				"color": {"type": "string", "description": "Optional hex color like #5865F2."},
				"hoist": {"type": "boolean", "description": "Show role members separately in the member list."},
				"mentionable": {"type": "boolean", "description": "Allow members to mention this role."}
			},
			"required": ["name"],
			"additionalProperties": false
		}`),
	}
)

func mustToolSchema(raw string) json.RawMessage {
	if !json.Valid([]byte(raw)) {
		panic("invalid tool schema")
	}
	return json.RawMessage(raw)
}

// managementRequest is the per-request management surface. Tools is empty
// when the user, the bot, or the feature cannot perform a change.
type managementRequest struct {
	Tools       []agent.ToolDefinition
	ContextText string
	Permissions guildPermissions
}

func (c *Chat) managementRequestFor(guildID, userID, botID string, member *discordgo.Member) *managementRequest {
	if c == nil || !c.cfg.ManagementEnabled || c.manage == nil {
		return nil
	}
	if botID == "" {
		return &managementRequest{
			ContextText: "- Server management is unavailable right now. Do not promise any server change.\n",
		}
	}

	var state *discordgo.State
	if c.botSession != nil {
		state = c.botSession.State
	}

	permissions, err := resolveGuildPermissions(state, c.manage, botID, guildID, userID, member)
	if err != nil {
		return &managementRequest{
			ContextText: "- Server management permissions could not be checked. Do not promise any server change.\n",
		}
	}

	canChannels := permissions.canCreateChannels()
	canRoles := permissions.canCreateRoles()

	var tools []agent.ToolDefinition
	if canChannels {
		tools = append(tools, createChannelTool)
	}
	if canRoles {
		tools = append(tools, createRoleTool)
	}

	return &managementRequest{
		Tools:       tools,
		ContextText: permissions.contextText(canChannels, canRoles),
		Permissions: permissions,
	}
}

func (p guildPermissions) contextText(canChannels, canRoles bool) string {
	var builder strings.Builder
	builder.WriteString("- Requesting user ID: " + p.UserID + "\n")
	builder.WriteString("- User can create channels: " + yesNo(p.ManageChannels) + "\n")
	builder.WriteString("- User can create roles: " + yesNo(p.ManageRoles) + "\n")
	builder.WriteString("- Bot can create channels: " + yesNo(p.BotManageChannels) + "\n")
	builder.WriteString("- Bot can create roles: " + yesNo(p.BotManageRoles) + "\n")
	if p.Administrator {
		builder.WriteString("- User is an administrator or the guild owner.\n")
	}
	if canChannels && p.Guild != nil {
		if categories := categoryList(p.Guild, 20); categories != "" {
			builder.WriteString("- Existing categories: " + categories + "\n")
		}
	}
	return strings.TrimSpace(builder.String())
}

func yesNo(value bool) string {
	if value {
		return "yes"
	}
	return "no"
}

func categoryList(guild *discordgo.Guild, limit int) string {
	var categories []string
	for _, channel := range guild.Channels {
		if channel == nil || channel.Type != discordgo.ChannelTypeGuildCategory {
			continue
		}
		categories = append(categories, inlineCode(channel.Name)+" ("+channel.ID+")")
	}
	if len(categories) == 0 {
		return ""
	}
	if limit > 0 && len(categories) > limit {
		extra := len(categories) - limit
		return strings.Join(categories[:limit], ", ") + fmt.Sprintf(", and %d more", extra)
	}
	return strings.Join(categories, ", ")
}

func inlineCode(value string) string {
	value = strings.TrimSpace(value)
	value = strings.ReplaceAll(value, "`", "'")
	value = strings.ReplaceAll(value, "\n", " ")
	if value == "" {
		return "``"
	}
	return "`" + value + "`"
}

// plannedAction is a validated, normalized change. The model's raw arguments
// are discarded after validation so execution uses only server-owned data.
type plannedAction struct {
	Kind         string
	Name         string
	ChannelType  discordgo.ChannelType
	CategoryID   string
	CategoryName string
	Topic        string
	Color        int
	Hoist        bool
	Mentionable  bool
	Summary      string
}

func parseProposal(calls []agent.ToolCall, guild *discordgo.Guild) ([]plannedAction, error) {
	if len(calls) == 0 {
		return nil, fmt.Errorf("no changes proposed")
	}
	if len(calls) > maxProposalActions {
		return nil, fmt.Errorf("too many changes in one plan, at most %d are allowed", maxProposalActions)
	}

	actions := make([]plannedAction, 0, len(calls))
	for _, call := range calls {
		var (
			action plannedAction
			err    error
		)
		switch call.Name {
		case "create_channel":
			action, err = parseCreateChannel(call, guild)
		case "create_role":
			action, err = parseCreateRole(call)
		default:
			err = fmt.Errorf("unknown tool %q", call.Name)
		}
		if err != nil {
			return nil, err
		}
		actions = append(actions, action)
	}
	return actions, nil
}

func parseCreateChannel(call agent.ToolCall, guild *discordgo.Guild) (plannedAction, error) {
	var args struct {
		Name     string `json:"name"`
		Type     string `json:"type"`
		Category string `json:"category"`
		Topic    string `json:"topic"`
	}
	if err := json.Unmarshal([]byte(call.Arguments), &args); err != nil {
		return plannedAction{}, fmt.Errorf("create_channel received invalid arguments")
	}

	name := strings.TrimSpace(args.Name)
	if name == "" {
		return plannedAction{}, fmt.Errorf("create_channel needs a name")
	}
	if utf8.RuneCountInString(name) > maxNameRunes {
		return plannedAction{}, fmt.Errorf("channel name is longer than %d characters", maxNameRunes)
	}

	channelType := discordgo.ChannelTypeGuildText
	switch strings.ToLower(strings.TrimSpace(args.Type)) {
	case "", "text":
		channelType = discordgo.ChannelTypeGuildText
	case "voice":
		channelType = discordgo.ChannelTypeGuildVoice
	case "category":
		channelType = discordgo.ChannelTypeGuildCategory
	default:
		return plannedAction{}, fmt.Errorf("create_channel type must be text, voice, or category")
	}

	topic := strings.TrimSpace(args.Topic)
	if utf8.RuneCountInString(topic) > maxTopicRunes {
		return plannedAction{}, fmt.Errorf("channel topic is longer than %d characters", maxTopicRunes)
	}

	action := plannedAction{
		Kind:        "create_channel",
		Name:        name,
		ChannelType: channelType,
		Topic:       topic,
	}

	if channelType == discordgo.ChannelTypeGuildCategory {
		if strings.TrimSpace(args.Category) != "" {
			return plannedAction{}, fmt.Errorf("a category cannot be placed inside another category")
		}
		action.Topic = ""
	} else {
		if guild == nil && strings.TrimSpace(args.Category) != "" {
			return plannedAction{}, fmt.Errorf("category information is unavailable")
		}
		category, err := resolveCategory(guild, args.Category)
		if err != nil {
			return plannedAction{}, err
		}
		if category != nil {
			action.CategoryID = category.ID
			action.CategoryName = category.Name
		}
	}
	if channelType == discordgo.ChannelTypeGuildVoice {
		action.Topic = ""
	}

	action.Summary = channelSummary(action)
	return action, nil
}

func parseCreateRole(call agent.ToolCall) (plannedAction, error) {
	var args struct {
		Name        string `json:"name"`
		Color       string `json:"color"`
		Hoist       bool   `json:"hoist"`
		Mentionable bool   `json:"mentionable"`
	}
	if err := json.Unmarshal([]byte(call.Arguments), &args); err != nil {
		return plannedAction{}, fmt.Errorf("create_role received invalid arguments")
	}

	name := strings.TrimSpace(args.Name)
	if name == "" {
		return plannedAction{}, fmt.Errorf("create_role needs a name")
	}
	if utf8.RuneCountInString(name) > maxNameRunes {
		return plannedAction{}, fmt.Errorf("role name is longer than %d characters", maxNameRunes)
	}
	if strings.EqualFold(name, "@everyone") || strings.EqualFold(name, "@here") {
		return plannedAction{}, fmt.Errorf("role name cannot be a mention keyword")
	}

	color, err := parseColor(args.Color)
	if err != nil {
		return plannedAction{}, err
	}

	action := plannedAction{
		Kind:        "create_role",
		Name:        name,
		Color:       color,
		Hoist:       args.Hoist,
		Mentionable: args.Mentionable,
	}
	action.Summary = roleSummary(action)
	return action, nil
}

func parseColor(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, nil
	}
	raw = strings.TrimPrefix(raw, "#")
	if len(raw) != 6 {
		return 0, fmt.Errorf("color must be a hex value like #5865F2")
	}
	value, err := strconv.ParseInt(raw, 16, 32)
	if err != nil {
		return 0, fmt.Errorf("color must be a hex value like #5865F2")
	}
	return int(value), nil
}

func resolveCategory(guild *discordgo.Guild, value string) (*discordgo.Channel, error) {
	value = strings.TrimSpace(value)
	if value == "" || guild == nil {
		return nil, nil
	}

	for _, channel := range guild.Channels {
		if channel == nil || channel.Type != discordgo.ChannelTypeGuildCategory {
			continue
		}
		if channel.ID == value {
			return channel, nil
		}
	}

	var matches []*discordgo.Channel
	for _, channel := range guild.Channels {
		if channel == nil || channel.Type != discordgo.ChannelTypeGuildCategory {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(channel.Name), value) {
			matches = append(matches, channel)
		}
	}
	switch len(matches) {
	case 0:
		return nil, fmt.Errorf("category %q was not found", value)
	case 1:
		return matches[0], nil
	default:
		return nil, fmt.Errorf("category %q is ambiguous, use its ID", value)
	}
}

func channelSummary(action plannedAction) string {
	label := "text channel"
	switch action.ChannelType {
	case discordgo.ChannelTypeGuildVoice:
		label = "voice channel"
	case discordgo.ChannelTypeGuildCategory:
		label = "category"
	}

	summary := "Create " + label + " " + inlineCode(action.Name)
	if action.CategoryName != "" {
		summary += " under " + inlineCode(action.CategoryName)
	}
	if action.Topic != "" {
		summary += " with topic " + inlineCode(truncateRunes(action.Topic, 80))
	}
	return summary
}

func roleSummary(action plannedAction) string {
	summary := "Create role " + inlineCode(action.Name)
	var details []string
	if action.Color != 0 {
		details = append(details, fmt.Sprintf("color #%06X", action.Color))
	}
	if action.Hoist {
		details = append(details, "shown separately")
	}
	if action.Mentionable {
		details = append(details, "mentionable")
	}
	if len(details) > 0 {
		summary += " (" + strings.Join(details, ", ") + ")"
	}
	return summary
}

func proposalSummary(actions []plannedAction) string {
	var builder strings.Builder
	for _, action := range actions {
		builder.WriteString("- " + action.Summary + "\n")
	}
	return strings.TrimSpace(builder.String())
}

// actionResult is the outcome of one planned change.
type actionResult struct {
	Action plannedAction
	OK     bool
	Detail string
}

func executeActions(session managementSession, guildID string, actions []plannedAction) []actionResult {
	results := make([]actionResult, 0, len(actions))
	for _, action := range actions {
		results = append(results, executeAction(session, guildID, action))
	}
	return results
}

func executeAction(session managementSession, guildID string, action plannedAction) actionResult {
	result := actionResult{Action: action}
	if session == nil {
		result.Detail = "No Discord session."
		return result
	}

	switch action.Kind {
	case "create_channel":
		data := discordgo.GuildChannelCreateData{
			Name:     action.Name,
			Type:     action.ChannelType,
			Topic:    action.Topic,
			ParentID: action.CategoryID,
		}
		channel, err := session.GuildChannelCreateComplex(guildID, data)
		if err != nil {
			result.Detail = discordError("create channel", action.Name, err)
			return result
		}
		result.OK = true
		result.Detail = "Created " + channelLabel(action.ChannelType) + " " + inlineCode(channel.Name) + " (ID " + channel.ID + ")"
	case "create_role":
		name := action.Name
		color := action.Color
		hoist := action.Hoist
		mentionable := action.Mentionable
		role, err := session.GuildRoleCreate(guildID, &discordgo.RoleParams{
			Name:        name,
			Color:       &color,
			Hoist:       &hoist,
			Mentionable: &mentionable,
		})
		if err != nil {
			result.Detail = discordError("create role", action.Name, err)
			return result
		}
		result.OK = true
		result.Detail = "Created role " + inlineCode(role.Name) + " (ID " + role.ID + ")"
	default:
		result.Detail = "Unknown change."
	}
	return result
}

func channelLabel(channelType discordgo.ChannelType) string {
	switch channelType {
	case discordgo.ChannelTypeGuildVoice:
		return "voice channel"
	case discordgo.ChannelTypeGuildCategory:
		return "category"
	default:
		return "text channel"
	}
}

func discordError(action, name string, err error) string {
	return "Failed to " + action + " " + inlineCode(name) + ": " + inlineCode(truncateRunes(err.Error(), 200))
}
