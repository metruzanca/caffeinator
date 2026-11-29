package server

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/bwmarrin/discordgo"
	"github.com/charmbracelet/log"
	"github.com/metruzanca/caffeinator/agent"
	"github.com/metruzanca/caffeinator/internal/server/commands"
)

const (
	proposalTTL        = 10 * time.Minute
	proposalMaxEntries = 200
	proposalPrefix     = "manage"
)

type pendingProposal struct {
	ID        string
	GuildID   string
	ChannelID string
	UserID    string
	UserName  string
	MessageID string
	Actions   []plannedAction
	Summary   string
	ExpiresAt time.Time
}

type proposalStore struct {
	mu      sync.Mutex
	entries map[string]*pendingProposal
	ttl     time.Duration
	max     int
	now     func() time.Time
}

func newProposalStore(ttl time.Duration, max int) *proposalStore {
	if ttl <= 0 {
		ttl = proposalTTL
	}
	if max < 1 {
		max = proposalMaxEntries
	}
	return &proposalStore{
		entries: make(map[string]*pendingProposal),
		ttl:     ttl,
		max:     max,
		now:     time.Now,
	}
}

func (s *proposalStore) add(p *pendingProposal) *pendingProposal {
	if s == nil || p == nil {
		return nil
	}
	p.ID = newProposalID()
	if p.ID == "" {
		return nil
	}
	p.ExpiresAt = s.now().Add(s.ttl)

	s.mu.Lock()
	defer s.mu.Unlock()
	s.cleanupLocked()
	s.entries[p.ID] = p
	s.trimLocked()
	return p
}

func (s *proposalStore) get(id string) (*pendingProposal, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cleanupLocked()
	p, ok := s.entries[id]
	if !ok {
		return nil, false
	}
	copied := *p
	return &copied, true
}

func (s *proposalStore) take(id string) (*pendingProposal, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cleanupLocked()
	p, ok := s.entries[id]
	if !ok {
		return nil, false
	}
	delete(s.entries, id)
	copied := *p
	return &copied, true
}

func (s *proposalStore) attachMessage(id, messageID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p, ok := s.entries[id]; ok {
		p.MessageID = messageID
	}
}

func (s *proposalStore) takeByUserChannel(guildID, channelID, userID string) (*pendingProposal, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cleanupLocked()
	for id, p := range s.entries {
		if p.GuildID != guildID || p.ChannelID != channelID || p.UserID != userID {
			continue
		}
		delete(s.entries, id)
		copied := *p
		return &copied, true
	}
	return nil, false
}

func (s *proposalStore) byMessage(messageID string) (*pendingProposal, bool) {
	if messageID == "" {
		return nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cleanupLocked()
	for _, p := range s.entries {
		if p.MessageID == messageID {
			copied := *p
			return &copied, true
		}
	}
	return nil, false
}

func (s *proposalStore) cleanupLocked() {
	now := s.now()
	for id, p := range s.entries {
		if !p.ExpiresAt.After(now) {
			delete(s.entries, id)
		}
	}
}

func (s *proposalStore) trimLocked() {
	for len(s.entries) > s.max {
		var oldestID string
		var oldest time.Time
		for id, p := range s.entries {
			if oldestID == "" || p.ExpiresAt.Before(oldest) {
				oldestID = id
				oldest = p.ExpiresAt
			}
		}
		if oldestID == "" {
			return
		}
		delete(s.entries, oldestID)
	}
}

func newProposalID() string {
	var buf [8]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return ""
	}
	return hex.EncodeToString(buf[:])
}

func proposalCustomID(action, id string) string {
	return proposalPrefix + ":" + action + ":" + id
}

func parseProposalCustomID(value string) (action, id string, ok bool) {
	parts := strings.Split(value, ":")
	if len(parts) != 3 || parts[0] != proposalPrefix {
		return "", "", false
	}
	if parts[1] != "proceed" && parts[1] != "cancel" {
		return "", "", false
	}
	if parts[2] == "" {
		return "", "", false
	}
	return parts[1], parts[2], true
}

func (c *Chat) createProposal(guildID, channelID, userID, userName string, management *managementRequest, intro string, calls []agent.ToolCall) (*commands.Proposal, error) {
	if management == nil {
		return nil, fmt.Errorf("management is disabled")
	}

	actions, err := parseProposal(calls, management.Permissions.Guild)
	if err != nil {
		return nil, err
	}
	for _, action := range actions {
		if !management.Permissions.allows(action) {
			return nil, fmt.Errorf("this action is not allowed")
		}
	}

	if previous, ok := c.proposals.takeByUserChannel(guildID, channelID, userID); ok {
		c.supersedeProposal(previous)
	}

	proposal := &pendingProposal{
		GuildID:   guildID,
		ChannelID: channelID,
		UserID:    userID,
		UserName:  userName,
		Actions:   actions,
		Summary:   proposalSummary(actions),
	}
	if c.proposals.add(proposal) == nil {
		return nil, fmt.Errorf("cannot store the proposal")
	}

	return &commands.Proposal{
		ID:         proposal.ID,
		Embed:      proposalEmbed(proposal, intro),
		Components: proposalComponents(proposal.ID),
	}, nil
}

func (c *Chat) sendProposal(m *discordgo.MessageCreate, management *managementRequest, user *discordgo.User, intro string, calls []agent.ToolCall) {
	name := "unknown"
	if user != nil {
		name = displayName(user)
	}

	proposal, err := c.createProposal(m.GuildID, m.ChannelID, m.Author.ID, name, management, intro, calls)
	if err != nil {
		log.Warn("cannot prepare management proposal", "err", err, "guild", m.GuildID, "user", m.Author.ID)
		c.send(m, "I couldn't prepare that change: "+err.Error(), nil)
		return
	}

	failIfNotExists := false
	data := &discordgo.MessageSend{
		Content:         "Review the proposed changes below.",
		Embeds:          []*discordgo.MessageEmbed{proposal.Embed},
		Components:      proposal.Components,
		AllowedMentions: &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}},
		Reference: &discordgo.MessageReference{
			MessageID:       m.ID,
			ChannelID:       m.ChannelID,
			GuildID:         m.GuildID,
			FailIfNotExists: &failIfNotExists,
		},
	}
	sent, err := c.session.ChannelMessageSendComplex(m.ChannelID, data)
	if err != nil {
		log.Error("cannot send management proposal", "err", err, "channel", m.ChannelID, "user", m.Author.ID)
		return
	}
	if sent != nil {
		c.AttachProposalMessage(proposal.ID, sent.ID)
	}
	log.Info("management proposal created",
		"guild", m.GuildID,
		"channel", m.ChannelID,
		"user", m.Author.ID,
		"actions", len(calls),
	)
}

func (c *Chat) supersedeProposal(proposal *pendingProposal) {
	if proposal == nil || proposal.MessageID == "" {
		return
	}
	content := "This plan was replaced by a newer plan."
	embeds := []*discordgo.MessageEmbed{}
	components := []discordgo.MessageComponent{}
	_, err := c.session.ChannelMessageEditComplex(&discordgo.MessageEdit{
		ID:              proposal.MessageID,
		Channel:         proposal.ChannelID,
		Content:         &content,
		Embeds:          &embeds,
		Components:      &components,
		AllowedMentions: &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}},
	})
	if err != nil {
		log.Warn("cannot supersede proposal message", "err", err, "channel", proposal.ChannelID)
	}
}

func proposalEmbed(proposal *pendingProposal, intro string) *discordgo.MessageEmbed {
	description := strings.TrimSpace(intro)
	if description != "" {
		description = truncateRunes(description, 1000) + "\n\n"
	}
	description += "Press **Proceed** to apply these changes, or **Cancel** to discard them. Only the person who asked can use these buttons. Reply to this message to change the plan.\n\n"
	description += proposal.Summary

	return &discordgo.MessageEmbed{
		Title:       "Proposed server changes",
		Description: truncateRunes(description, 4000),
		Color:       0xFEE75C,
		Footer: &discordgo.MessageEmbedFooter{
			Text: "Requested by " + proposal.UserName + ". Expires in 10 minutes.",
		},
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	}
}

func proposalComponents(id string) []discordgo.MessageComponent {
	return []discordgo.MessageComponent{
		discordgo.ActionsRow{
			Components: []discordgo.MessageComponent{
				discordgo.Button{
					Label:    "Proceed",
					Style:    discordgo.SuccessButton,
					CustomID: proposalCustomID("proceed", id),
				},
				discordgo.Button{
					Label:    "Cancel",
					Style:    discordgo.DangerButton,
					CustomID: proposalCustomID("cancel", id),
				},
			},
		},
	}
}

func resultEmbed(proposal *pendingProposal, results []actionResult) *discordgo.MessageEmbed {
	var builder strings.Builder
	allOK := true
	for _, result := range results {
		if result.OK {
			builder.WriteString("\u2705 " + result.Detail + "\n")
			continue
		}
		allOK = false
		builder.WriteString("\u274c " + result.Detail + "\n")
	}

	title := "Server changes applied"
	color := 0x57F287
	if !allOK {
		title = "Server changes finished with errors"
		color = 0xED4245
	}

	return &discordgo.MessageEmbed{
		Title:       title,
		Description: truncateRunes(strings.TrimSpace(builder.String()), 4000),
		Color:       color,
		Footer: &discordgo.MessageEmbedFooter{
			Text: "Requested by " + proposal.UserName,
		},
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	}
}

// HandleComponent handles the Proceed and Cancel buttons on a proposal.
func (c *Chat) HandleComponent(s *discordgo.Session, i *discordgo.InteractionCreate) {
	if c == nil || s == nil || i == nil || i.Interaction == nil {
		return
	}
	if i.Type != discordgo.InteractionMessageComponent {
		return
	}

	action, proposalID, ok := parseProposalCustomID(i.MessageComponentData().CustomID)
	if !ok {
		return
	}

	proposal, ok := c.proposals.get(proposalID)
	if !ok {
		denyComponent(s, i, "This plan is no longer active. Ask me again.")
		return
	}
	if message := proposalActorError(i, proposal); message != "" {
		denyComponent(s, i, message)
		return
	}

	switch action {
	case "proceed":
		c.proceedProposal(s, i, proposal)
	case "cancel":
		c.cancelProposal(s, i, proposal)
	}
}

func (c *Chat) cancelProposal(s *discordgo.Session, i *discordgo.InteractionCreate, proposal *pendingProposal) {
	if _, ok := c.proposals.take(proposal.ID); !ok {
		denyComponent(s, i, "This plan is no longer active.")
		return
	}
	deferComponentUpdate(s, i)
	editComponentMessage(s, i, &discordgo.MessageEmbed{
		Title:       "Plan cancelled",
		Description: "No changes were made.",
		Color:       0x95A5A6,
	})
	log.Info("management proposal cancelled",
		"guild", proposal.GuildID,
		"channel", proposal.ChannelID,
		"user", proposal.UserID,
	)
}

func (c *Chat) proceedProposal(s *discordgo.Session, i *discordgo.InteractionCreate, proposal *pendingProposal) {
	if _, ok := c.proposals.take(proposal.ID); !ok {
		denyComponent(s, i, "This plan is no longer active.")
		return
	}
	deferComponentUpdate(s, i)

	botID := ""
	if s.State != nil && s.State.User != nil {
		botID = s.State.User.ID
	}
	if botID == "" {
		editComponentMessage(s, i, errorEmbed("I couldn't verify permissions, so nothing was changed."))
		return
	}

	// Use REST here, not the state cache, so a role change that just happened
	// cannot slip through a stale cache.
	permissions, err := resolveGuildPermissions(nil, s, botID, proposal.GuildID, proposal.UserID, nil)
	if err != nil {
		log.Warn("cannot recheck permissions for proposal", "err", err, "guild", proposal.GuildID, "user", proposal.UserID)
		editComponentMessage(s, i, errorEmbed("I couldn't verify permissions, so nothing was changed."))
		return
	}
	for _, action := range proposal.Actions {
		if !permissions.allows(action) {
			editComponentMessage(s, i, errorEmbed("You no longer have permission to apply this plan, so nothing was changed."))
			return
		}
	}

	results := executeActions(s, proposal.GuildID, proposal.Actions)
	editComponentMessage(s, i, resultEmbed(proposal, results))

	applied := 0
	for _, result := range results {
		if result.OK {
			applied++
		}
	}
	log.Info("management proposal executed",
		"guild", proposal.GuildID,
		"channel", proposal.ChannelID,
		"user", proposal.UserID,
		"actions", len(results),
		"applied", applied,
	)
}

func (p guildPermissions) allows(action plannedAction) bool {
	switch action.Kind {
	case "create_channel":
		return p.canCreateChannels()
	case "create_role":
		return p.canCreateRoles()
	default:
		return false
	}
}

func proposalActorError(i *discordgo.InteractionCreate, proposal *pendingProposal) string {
	if proposal == nil {
		return "This plan is no longer active."
	}
	if userID := interactionUserID(i); userID == "" || userID != proposal.UserID {
		return "Only the person who requested this plan can use these buttons."
	}
	if i.GuildID != "" && i.GuildID != proposal.GuildID {
		return "This plan belongs to a different server."
	}
	if i.ChannelID != "" && i.ChannelID != proposal.ChannelID {
		return "This plan belongs to a different channel."
	}
	return ""
}

func interactionUserID(i *discordgo.InteractionCreate) string {
	if i == nil {
		return ""
	}
	if i.Member != nil && i.Member.User != nil {
		return i.Member.User.ID
	}
	if i.User != nil {
		return i.User.ID
	}
	return ""
}

func denyComponent(s *discordgo.Session, i *discordgo.InteractionCreate, message string) {
	if err := s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseChannelMessageWithSource,
		Data: &discordgo.InteractionResponseData{
			Content: message,
			Flags:   discordgo.MessageFlagsEphemeral,
		},
	}); err != nil {
		log.Warn("cannot deny component interaction", "err", err)
	}
}

func deferComponentUpdate(s *discordgo.Session, i *discordgo.InteractionCreate) {
	if err := s.InteractionRespond(i.Interaction, &discordgo.InteractionResponse{
		Type: discordgo.InteractionResponseDeferredMessageUpdate,
	}); err != nil {
		log.Warn("cannot defer component update", "err", err)
	}
}

func editComponentMessage(s *discordgo.Session, i *discordgo.InteractionCreate, embed *discordgo.MessageEmbed) {
	content := ""
	embeds := []*discordgo.MessageEmbed{}
	if embed != nil {
		embeds = append(embeds, embed)
	}
	components := []discordgo.MessageComponent{}
	if _, err := s.InteractionResponseEdit(i.Interaction, &discordgo.WebhookEdit{
		Content:         &content,
		Embeds:          &embeds,
		Components:      &components,
		AllowedMentions: &discordgo.MessageAllowedMentions{Parse: []discordgo.AllowedMentionType{}},
	}); err != nil {
		log.Error("cannot edit proposal message", "err", err)
	}
}

func errorEmbed(description string) *discordgo.MessageEmbed {
	return &discordgo.MessageEmbed{
		Title:       "Plan not applied",
		Description: description,
		Color:       0xED4245,
		Timestamp:   time.Now().UTC().Format(time.RFC3339),
	}
}
