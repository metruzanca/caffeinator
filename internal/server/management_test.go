package server

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/metruzanca/caffeinator/agent"
	"github.com/metruzanca/caffeinator/internal/server/commands"
	"github.com/stretchr/testify/require"
)

type fakeRouteCompleter struct {
	response string
	err      error
	calls    int
}

func (f *fakeRouteCompleter) Chat(ctx context.Context, messages []agent.Message) (string, agent.Usage, error) {
	return f.ChatWithSystem(ctx, "", messages)
}

func (f *fakeRouteCompleter) ChatWithSystem(ctx context.Context, systemPrompt string, messages []agent.Message) (string, agent.Usage, error) {
	f.calls++
	if f.err != nil {
		return "", agent.Usage{}, f.err
	}
	return f.response, agent.Usage{PromptTokens: 7, CompletionTokens: 2}, nil
}

func managementRouter() *agent.Router {
	return agent.NewRouter(&fakeRouteCompleter{response: `{"route":"management"}`}, time.Second, 4)
}

func chatRouter() *agent.Router {
	return agent.NewRouter(&fakeRouteCompleter{response: `{"route":"chat"}`}, time.Second, 4)
}

type fakeManagementSession struct {
	guild      *discordgo.Guild
	members    map[string]*discordgo.Member
	channels   []discordgo.GuildChannelCreateData
	roles      []*discordgo.RoleParams
	channelErr error
	roleErr    error
}

func (f *fakeManagementSession) Guild(guildID string, _ ...discordgo.RequestOption) (*discordgo.Guild, error) {
	if f.guild == nil {
		return nil, errors.New("guild not found")
	}
	return f.guild, nil
}

func (f *fakeManagementSession) GuildMember(guildID, userID string, _ ...discordgo.RequestOption) (*discordgo.Member, error) {
	member, ok := f.members[userID]
	if !ok {
		return nil, errors.New("member not found")
	}
	return member, nil
}

func (f *fakeManagementSession) GuildChannelCreateComplex(guildID string, data discordgo.GuildChannelCreateData, _ ...discordgo.RequestOption) (*discordgo.Channel, error) {
	f.channels = append(f.channels, data)
	if f.channelErr != nil {
		return nil, f.channelErr
	}
	return &discordgo.Channel{
		ID:   fmt.Sprintf("chan-%d", len(f.channels)),
		Name: data.Name,
		Type: data.Type,
	}, nil
}

func (f *fakeManagementSession) GuildRoleCreate(guildID string, data *discordgo.RoleParams, _ ...discordgo.RequestOption) (*discordgo.Role, error) {
	f.roles = append(f.roles, data)
	if f.roleErr != nil {
		return nil, f.roleErr
	}
	return &discordgo.Role{
		ID:   fmt.Sprintf("role-%d", len(f.roles)),
		Name: data.Name,
	}, nil
}

type fakeManagementChat struct {
	*fakeChatSession
	*fakeManagementSession
}

func testManagementGuild() *discordgo.Guild {
	return &discordgo.Guild{
		ID:      "guild",
		OwnerID: "owner",
		Roles: []*discordgo.Role{
			{ID: "guild"},
			{ID: "manager", Permissions: discordgo.PermissionManageChannels | discordgo.PermissionManageRoles},
			{ID: "channel-manager", Permissions: discordgo.PermissionManageChannels},
			{ID: "bot-role", Permissions: discordgo.PermissionManageChannels | discordgo.PermissionManageRoles},
			{ID: "admin-role", Permissions: discordgo.PermissionAdministrator},
		},
		Channels: []*discordgo.Channel{
			{ID: "cat-projects", Name: "Projects", Type: discordgo.ChannelTypeGuildCategory},
			{ID: "cat-general", Name: "General", Type: discordgo.ChannelTypeGuildCategory},
		},
	}
}

func testManagementSession() *fakeManagementSession {
	return &fakeManagementSession{
		guild: testManagementGuild(),
		members: map[string]*discordgo.Member{
			"alice":  {User: &discordgo.User{ID: "alice"}, Roles: []string{"manager"}},
			"bob":    {User: &discordgo.User{ID: "bob"}, Roles: []string{"channel-manager"}},
			"carol":  {User: &discordgo.User{ID: "carol"}},
			"owner":  {User: &discordgo.User{ID: "owner"}},
			"admin":  {User: &discordgo.User{ID: "admin"}, Roles: []string{"admin-role"}},
			"bot":    {User: &discordgo.User{ID: "bot"}, Roles: []string{"bot-role"}},
			"helper": {User: &discordgo.User{ID: "helper"}, Roles: []string{"manager"}},
		},
	}
}

func TestResolveGuildPermissions(t *testing.T) {
	session := testManagementSession()

	permissions, err := resolveGuildPermissions(nil, session, "bot", "guild", "alice", nil)
	require.NoError(t, err)
	require.True(t, permissions.ManageChannels)
	require.True(t, permissions.ManageRoles)
	require.True(t, permissions.BotManageChannels)
	require.True(t, permissions.BotManageRoles)
	require.False(t, permissions.Administrator)

	permissions, err = resolveGuildPermissions(nil, session, "bot", "guild", "bob", nil)
	require.NoError(t, err)
	require.True(t, permissions.ManageChannels)
	require.False(t, permissions.ManageRoles)

	permissions, err = resolveGuildPermissions(nil, session, "bot", "guild", "carol", nil)
	require.NoError(t, err)
	require.False(t, permissions.ManageChannels)
	require.False(t, permissions.ManageRoles)

	permissions, err = resolveGuildPermissions(nil, session, "bot", "guild", "owner", nil)
	require.NoError(t, err)
	require.True(t, permissions.ManageChannels)
	require.True(t, permissions.ManageRoles)

	permissions, err = resolveGuildPermissions(nil, session, "bot", "guild", "admin", nil)
	require.NoError(t, err)
	require.True(t, permissions.Administrator)
	require.True(t, permissions.ManageChannels)
	require.True(t, permissions.ManageRoles)
}

func TestResolveGuildPermissionsFailsClosed(t *testing.T) {
	session := testManagementSession()

	_, err := resolveGuildPermissions(nil, session, "bot", "guild", "missing", nil)
	require.Error(t, err)

	session.guild = nil
	_, err = resolveGuildPermissions(nil, session, "bot", "guild", "alice", nil)
	require.Error(t, err)
}

func TestManagementRequestGatesTools(t *testing.T) {
	session := &fakeManagementChat{
		fakeChatSession:       &fakeChatSession{},
		fakeManagementSession: testManagementSession(),
	}
	chat := newChat(session, &fakeAgent{}, ChatConfig{ManagementEnabled: true})

	request := chat.managementRequestFor("guild", "alice", "bot", nil)
	require.NotNil(t, request)
	require.Len(t, request.Tools, 2)
	require.Contains(t, request.ContextText, "User can create channels: yes")
	require.Contains(t, request.ContextText, "Projects")

	request = chat.managementRequestFor("guild", "bob", "bot", nil)
	require.NotNil(t, request)
	require.Len(t, request.Tools, 1)
	require.Equal(t, "create_channel", request.Tools[0].Name)

	request = chat.managementRequestFor("guild", "carol", "bot", nil)
	require.NotNil(t, request)
	require.Empty(t, request.Tools)
	require.Contains(t, request.ContextText, "User can create channels: no")

	request = chat.managementRequestFor("guild", "alice", "", nil)
	require.NotNil(t, request)
	require.Empty(t, request.Tools)
	require.Contains(t, request.ContextText, "unavailable")
}

func TestManagementRequestDisabled(t *testing.T) {
	session := &fakeManagementChat{
		fakeChatSession:       &fakeChatSession{},
		fakeManagementSession: testManagementSession(),
	}
	chat := newChat(session, &fakeAgent{}, ChatConfig{})

	require.Nil(t, chat.managementRequestFor("guild", "alice", "bot", nil))
}

func TestParseProposal(t *testing.T) {
	guild := testManagementGuild()
	calls := []agent.ToolCall{
		{ID: "1", Name: "create_channel", Arguments: `{"name":"general","type":"text","category":"Projects","topic":"Say hi"}`},
		{ID: "2", Name: "create_role", Arguments: `{"name":"Mod","color":"#5865F2","hoist":true,"mentionable":true}`},
	}

	actions, err := parseProposal(calls, guild)
	require.NoError(t, err)
	require.Len(t, actions, 2)

	require.Equal(t, "create_channel", actions[0].Kind)
	require.Equal(t, "general", actions[0].Name)
	require.Equal(t, "cat-projects", actions[0].CategoryID)
	require.Contains(t, actions[0].Summary, "Create text channel")
	require.Contains(t, actions[0].Summary, "Projects")

	require.Equal(t, "create_role", actions[1].Kind)
	require.Equal(t, 0x5865F2, actions[1].Color)
	require.True(t, actions[1].Hoist)
	require.True(t, actions[1].Mentionable)
	require.Contains(t, actions[1].Summary, "mentionable")
}

func TestParseProposalRejectsInvalidCalls(t *testing.T) {
	guild := testManagementGuild()

	_, err := parseProposal([]agent.ToolCall{{Name: "delete_channel"}}, guild)
	require.Error(t, err)

	_, err = parseProposal([]agent.ToolCall{{Name: "create_channel", Arguments: `{"name":""}`}}, guild)
	require.Error(t, err)

	_, err = parseProposal([]agent.ToolCall{{Name: "create_channel", Arguments: `{"name":"general","category":"missing"}`}}, guild)
	require.Error(t, err)

	_, err = parseProposal([]agent.ToolCall{{Name: "create_role", Arguments: `{"name":"Mod","color":"blue"}`}}, guild)
	require.Error(t, err)

	_, err = parseProposal([]agent.ToolCall{{Name: "create_role", Arguments: `{"name":"@everyone"}`}}, guild)
	require.Error(t, err)

	ambiguous := testManagementGuild()
	ambiguous.Channels = append(ambiguous.Channels, &discordgo.Channel{
		ID: "cat-projects-2", Name: "projects", Type: discordgo.ChannelTypeGuildCategory,
	})
	_, err = parseProposal([]agent.ToolCall{{Name: "create_channel", Arguments: `{"name":"general","category":"projects"}`}}, ambiguous)
	require.Error(t, err)

	tooMany := make([]agent.ToolCall, 0, maxProposalActions+1)
	for i := 0; i <= maxProposalActions; i++ {
		tooMany = append(tooMany, agent.ToolCall{Name: "create_role", Arguments: `{"name":"Mod"}`})
	}
	_, err = parseProposal(tooMany, guild)
	require.Error(t, err)
}

func TestCreateProposalRejectsDisallowedAction(t *testing.T) {
	chat := newChat(&fakeManagementChat{
		fakeChatSession:       &fakeChatSession{},
		fakeManagementSession: testManagementSession(),
	}, &fakeAgent{}, ChatConfig{ManagementEnabled: true})

	management := &managementRequest{
		Permissions: guildPermissions{Guild: testManagementGuild(), UserID: "carol"},
	}
	_, err := chat.createProposal("guild", "channel", "carol", "carol", management, "", []agent.ToolCall{
		{Name: "create_channel", Arguments: `{"name":"general"}`},
	})
	require.Error(t, err)
}

func TestExecuteActions(t *testing.T) {
	session := testManagementSession()
	actions := []plannedAction{
		{Kind: "create_channel", Name: "general", ChannelType: discordgo.ChannelTypeGuildText, Topic: "hi", CategoryID: "cat-projects"},
		{Kind: "create_role", Name: "Mod", Color: 0x5865F2, Hoist: true, Mentionable: true},
	}

	results := executeActions(session, "guild", actions)
	require.Len(t, results, 2)
	require.True(t, results[0].OK)
	require.Contains(t, results[0].Detail, "general")
	require.True(t, results[1].OK)
	require.Contains(t, results[1].Detail, "Mod")
	require.Len(t, session.channels, 1)
	require.Equal(t, "cat-projects", session.channels[0].ParentID)
	require.Equal(t, "hi", session.channels[0].Topic)
	require.Len(t, session.roles, 1)
	require.Equal(t, "Mod", session.roles[0].Name)
}

func TestExecuteActionsReportsErrors(t *testing.T) {
	session := testManagementSession()
	session.channelErr = errors.New("missing access")
	session.roleErr = errors.New("missing access")

	results := executeActions(session, "guild", []plannedAction{
		{Kind: "create_channel", Name: "general", ChannelType: discordgo.ChannelTypeGuildText},
		{Kind: "create_role", Name: "Mod"},
	})
	require.Len(t, results, 2)
	require.False(t, results[0].OK)
	require.Contains(t, results[0].Detail, "Failed")
	require.False(t, results[1].OK)
	require.Contains(t, results[1].Detail, "Failed")
}

func TestProposalStoreTakeOnceAndExpire(t *testing.T) {
	store := newProposalStore(time.Minute, 10)
	now := time.Now()
	store.now = func() time.Time { return now }

	proposal := store.add(&pendingProposal{GuildID: "guild", UserID: "alice", Actions: []plannedAction{{Kind: "create_role", Name: "Mod"}}})
	require.NotNil(t, proposal)
	require.NotEmpty(t, proposal.ID)

	store.attachMessage(proposal.ID, "message-1")
	found, ok := store.byMessage("message-1")
	require.True(t, ok)
	require.Equal(t, proposal.ID, found.ID)

	taken, ok := store.take(proposal.ID)
	require.True(t, ok)
	require.Equal(t, proposal.ID, taken.ID)

	_, ok = store.take(proposal.ID)
	require.False(t, ok)

	superseded := store.add(&pendingProposal{GuildID: "guild", ChannelID: "channel", UserID: "alice"})
	require.NotNil(t, superseded)
	previous, ok := store.takeByUserChannel("guild", "channel", "alice")
	require.True(t, ok)
	require.Equal(t, superseded.ID, previous.ID)

	expiring := store.add(&pendingProposal{GuildID: "guild", UserID: "alice"})
	require.NotNil(t, expiring)
	now = now.Add(2 * time.Minute)
	_, ok = store.get(expiring.ID)
	require.False(t, ok)
}

func TestParseProposalCustomID(t *testing.T) {
	action, id, ok := parseProposalCustomID("manage:proceed:abc123")
	require.True(t, ok)
	require.Equal(t, "proceed", action)
	require.Equal(t, "abc123", id)

	_, _, ok = parseProposalCustomID("manage:delete:abc123")
	require.False(t, ok)

	_, _, ok = parseProposalCustomID("other:proceed:abc123")
	require.False(t, ok)
}

func TestMentionSendsProposalForManager(t *testing.T) {
	session := &fakeManagementChat{
		fakeChatSession:       &fakeChatSession{sentCh: make(chan *discordgo.MessageSend, 1)},
		fakeManagementSession: testManagementSession(),
	}
	ai := &fakeAgent{
		response: "I can do that.",
		proposed: []agent.ToolCall{{
			ID:        "1",
			Name:      "create_channel",
			Arguments: `{"name":"general","category":"Projects"}`,
		}},
	}
	chat := newChat(session, ai, ChatConfig{ManagementEnabled: true, ContextMessages: 10, Router: managementRouter()})

	chat.handle(testMessage("1", "channel", "guild", "alice", "<@bot> create a channel called general under Projects"), "bot", false)

	select {
	case sent := <-session.fakeChatSession.sentCh:
		require.Len(t, sent.Embeds, 1)
		require.Contains(t, sent.Embeds[0].Description, "Create text channel")
		require.Contains(t, sent.Embeds[0].Description, "Projects")
		require.NotEmpty(t, sent.Components)
	case <-time.After(2 * time.Second):
		t.Fatal("proposal was not sent")
	}

	require.Len(t, ai.got, 1)
	require.Len(t, ai.got[0].Tools, 2)
	require.Contains(t, ai.got[0].ToolContext, "User can create channels: yes")
}

func TestMentionWithoutPermissionGetsNoTools(t *testing.T) {
	session := &fakeManagementChat{
		fakeChatSession:       &fakeChatSession{sentCh: make(chan *discordgo.MessageSend, 1)},
		fakeManagementSession: testManagementSession(),
	}
	ai := &fakeAgent{response: "You need Manage Channels for that."}
	chat := newChat(session, ai, ChatConfig{ManagementEnabled: true, ContextMessages: 10, Router: managementRouter()})

	chat.handle(testMessage("1", "channel", "guild", "carol", "<@bot> create a channel called general"), "bot", false)

	select {
	case sent := <-session.fakeChatSession.sentCh:
		require.Empty(t, sent.Embeds)
	case <-time.After(2 * time.Second):
		t.Fatal("response was not sent")
	}

	require.Len(t, ai.got, 1)
	require.Empty(t, ai.got[0].Tools)
	require.Contains(t, ai.got[0].ToolContext, "User can create channels: no")
}

func TestAskReturnsProposal(t *testing.T) {
	session := &fakeManagementChat{
		fakeChatSession:       &fakeChatSession{},
		fakeManagementSession: testManagementSession(),
	}
	ai := &fakeAgent{
		proposed: []agent.ToolCall{{
			ID:        "1",
			Name:      "create_role",
			Arguments: `{"name":"Moderator","color":"#5865F2"}`,
		}},
	}
	chat := newChat(session, ai, ChatConfig{ManagementEnabled: true, ContextMessages: 10, Router: managementRouter()})

	reply, err := chat.Ask(context.Background(), commands.ChatRequest{
		GuildID:     "guild",
		ChannelID:   "channel",
		UserID:      "alice",
		DisplayName: "alice",
		BotID:       "bot",
		Text:        "create a role called Moderator",
	})
	require.NoError(t, err)
	require.NotNil(t, reply.Proposal)
	require.Contains(t, reply.Proposal.Embed.Description, "Create role")
	require.NotEmpty(t, reply.Proposal.Components)

	attached, ok := chat.proposals.get(reply.Proposal.ID)
	require.True(t, ok)
	require.Equal(t, "alice", attached.UserID)

	second, err := chat.Ask(context.Background(), commands.ChatRequest{
		GuildID:     "guild",
		ChannelID:   "channel",
		UserID:      "alice",
		DisplayName: "alice",
		BotID:       "bot",
		Text:        "create a role called Helper",
	})
	require.NoError(t, err)
	require.NotNil(t, second.Proposal)

	_, ok = chat.proposals.get(reply.Proposal.ID)
	require.False(t, ok)
}

func TestProposalActorError(t *testing.T) {
	proposal := &pendingProposal{UserID: "alice", GuildID: "guild", ChannelID: "channel"}

	allowed := &discordgo.InteractionCreate{Interaction: &discordgo.Interaction{
		GuildID:   "guild",
		ChannelID: "channel",
		Member:    &discordgo.Member{User: &discordgo.User{ID: "alice"}},
	}}
	require.Empty(t, proposalActorError(allowed, proposal))

	other := &discordgo.InteractionCreate{Interaction: &discordgo.Interaction{
		GuildID:   "guild",
		ChannelID: "channel",
		Member:    &discordgo.Member{User: &discordgo.User{ID: "bob"}},
	}}
	require.Contains(t, proposalActorError(other, proposal), "Only the person")

	wrongChannel := &discordgo.InteractionCreate{Interaction: &discordgo.Interaction{
		GuildID:   "guild",
		ChannelID: "other",
		Member:    &discordgo.Member{User: &discordgo.User{ID: "alice"}},
	}}
	require.Contains(t, proposalActorError(wrongChannel, proposal), "different channel")
}

func TestChatRouteSkipsManagementContext(t *testing.T) {
	routerClient := &fakeRouteCompleter{response: `{"route":"chat"}`}
	session := &fakeManagementChat{
		fakeChatSession:       &fakeChatSession{sentCh: make(chan *discordgo.MessageSend, 1)},
		fakeManagementSession: testManagementSession(),
	}
	ai := &fakeAgent{response: "Just chatting."}
	chat := newChat(session, ai, ChatConfig{
		ManagementEnabled: true,
		ContextMessages:   10,
		Router:            agent.NewRouter(routerClient, time.Second, 4),
	})

	chat.handle(testMessage("1", "channel", "guild", "alice", "<@bot> create a channel called general"), "bot", false)

	select {
	case sent := <-session.fakeChatSession.sentCh:
		require.Empty(t, sent.Embeds)
	case <-time.After(2 * time.Second):
		t.Fatal("response was not sent")
	}

	require.Equal(t, 1, routerClient.calls)
	require.Len(t, ai.got, 1)
	require.Empty(t, ai.got[0].Tools)
	require.Empty(t, ai.got[0].ToolContext)
}

func TestRouterFailureUsesChatPath(t *testing.T) {
	routerClient := &fakeRouteCompleter{err: errors.New("provider down")}
	session := &fakeManagementChat{
		fakeChatSession:       &fakeChatSession{sentCh: make(chan *discordgo.MessageSend, 1)},
		fakeManagementSession: testManagementSession(),
	}
	ai := &fakeAgent{response: "Try again."}
	chat := newChat(session, ai, ChatConfig{
		ManagementEnabled: true,
		ContextMessages:   10,
		Router:            agent.NewRouter(routerClient, time.Second, 4),
	})

	chat.handle(testMessage("1", "channel", "guild", "alice", "<@bot> create a channel called general"), "bot", false)

	select {
	case <-session.fakeChatSession.sentCh:
	case <-time.After(2 * time.Second):
		t.Fatal("response was not sent")
	}

	require.Len(t, ai.got, 1)
	require.Empty(t, ai.got[0].Tools)
	require.Empty(t, ai.got[0].ToolContext)
}

func TestManagementDisabledSkipsRouter(t *testing.T) {
	routerClient := &fakeRouteCompleter{response: `{"route":"management"}`}
	session := &fakeManagementChat{
		fakeChatSession:       &fakeChatSession{sentCh: make(chan *discordgo.MessageSend, 1)},
		fakeManagementSession: testManagementSession(),
	}
	ai := &fakeAgent{response: "ok"}
	chat := newChat(session, ai, ChatConfig{
		ContextMessages: 10,
		Router:          agent.NewRouter(routerClient, time.Second, 4),
	})

	chat.handle(testMessage("1", "channel", "guild", "alice", "<@bot> create a channel called general"), "bot", false)

	select {
	case <-session.fakeChatSession.sentCh:
	case <-time.After(2 * time.Second):
		t.Fatal("response was not sent")
	}

	require.Equal(t, 0, routerClient.calls)
	require.Len(t, ai.got, 1)
	require.Empty(t, ai.got[0].Tools)
}

func TestPlanReplyBypassesRouter(t *testing.T) {
	routerClient := &fakeRouteCompleter{response: `{"route":"chat"}`}
	session := &fakeManagementChat{
		fakeChatSession:       &fakeChatSession{sentCh: make(chan *discordgo.MessageSend, 1)},
		fakeManagementSession: testManagementSession(),
	}
	ai := &fakeAgent{
		proposed: []agent.ToolCall{{
			ID:        "1",
			Name:      "create_role",
			Arguments: `{"name":"AIC","color":"#0000FF"}`,
		}},
	}
	chat := newChat(session, ai, ChatConfig{
		ManagementEnabled: true,
		ContextMessages:   10,
		Router:            agent.NewRouter(routerClient, time.Second, 4),
	})

	proposal := chat.proposals.add(&pendingProposal{
		GuildID:   "guild",
		ChannelID: "channel",
		UserID:    "alice",
		UserName:  "alice",
		MessageID: "plan-1",
		Actions:   []plannedAction{{Kind: "create_role", Name: "AIC", Summary: "Create role `AIC`"}},
		Summary:   "Create role `AIC`",
	})
	require.NotNil(t, proposal)

	reply := &discordgo.MessageCreate{Message: &discordgo.Message{
		ID:        "2",
		ChannelID: "channel",
		GuildID:   "guild",
		Author:    &discordgo.User{ID: "alice"},
		Content:   "make it blue",
		ReferencedMessage: &discordgo.Message{
			ID:     "plan-1",
			Author: &discordgo.User{ID: "bot"},
		},
	}}
	chat.handle(reply, "bot", false)

	select {
	case sent := <-session.fakeChatSession.sentCh:
		require.Len(t, sent.Embeds, 1)
	case <-time.After(2 * time.Second):
		t.Fatal("revised proposal was not sent")
	}

	require.Equal(t, 0, routerClient.calls)
	require.Len(t, ai.got, 1)
	require.Contains(t, ai.got[0].ToolContext, "previous pending plan")
}
