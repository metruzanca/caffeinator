package server

import (
	"errors"
	"fmt"

	"github.com/bwmarrin/discordgo"
)

// managementSession is the Discord surface needed to inspect permissions and
// create channels and roles. *discordgo.Session implements it.
type managementSession interface {
	Guild(guildID string, options ...discordgo.RequestOption) (*discordgo.Guild, error)
	GuildMember(guildID, userID string, options ...discordgo.RequestOption) (*discordgo.Member, error)
	GuildChannelCreateComplex(guildID string, data discordgo.GuildChannelCreateData, options ...discordgo.RequestOption) (*discordgo.Channel, error)
	GuildRoleCreate(guildID string, data *discordgo.RoleParams, options ...discordgo.RequestOption) (*discordgo.Role, error)
}

// guildPermissions is the resolved permission snapshot for one request.
type guildPermissions struct {
	Guild             *discordgo.Guild
	UserID            string
	Administrator     bool
	ManageChannels    bool
	ManageRoles       bool
	BotManageChannels bool
	BotManageRoles    bool
}

func (p guildPermissions) canCreateChannels() bool {
	return p.ManageChannels && p.BotManageChannels
}

func (p guildPermissions) canCreateRoles() bool {
	return p.ManageRoles && p.BotManageRoles
}

// resolveGuildPermissions reads guild-level permissions. It prefers the state
// cache and falls back to REST. It fails closed when either member cannot be
// loaded.
func resolveGuildPermissions(state *discordgo.State, fallback managementSession, botID, guildID, userID string, member *discordgo.Member) (guildPermissions, error) {
	if guildID == "" || userID == "" || botID == "" {
		return guildPermissions{}, errors.New("missing guild, user, or bot ID")
	}

	guild, err := lookupGuild(state, fallback, guildID)
	if err != nil {
		return guildPermissions{}, fmt.Errorf("cannot load guild: %w", err)
	}
	if guild == nil {
		return guildPermissions{}, errors.New("guild is unavailable")
	}

	if member == nil {
		member, err = lookupMember(state, fallback, guildID, userID)
		if err != nil {
			return guildPermissions{}, fmt.Errorf("cannot load member: %w", err)
		}
	}
	botMember, err := lookupMember(state, fallback, guildID, botID)
	if err != nil {
		return guildPermissions{}, fmt.Errorf("cannot load bot member: %w", err)
	}
	if member == nil || botMember == nil {
		return guildPermissions{}, errors.New("member is unavailable")
	}

	userPerms := guildBasePermissions(guild, member, userID)
	botPerms := guildBasePermissions(guild, botMember, botID)

	return guildPermissions{
		Guild:             guild,
		UserID:            userID,
		Administrator:     userPerms&discordgo.PermissionAdministrator != 0,
		ManageChannels:    userPerms&discordgo.PermissionManageChannels != 0,
		ManageRoles:       userPerms&discordgo.PermissionManageRoles != 0,
		BotManageChannels: botPerms&discordgo.PermissionManageChannels != 0,
		BotManageRoles:    botPerms&discordgo.PermissionManageRoles != 0,
	}, nil
}

func lookupGuild(state *discordgo.State, fallback managementSession, guildID string) (*discordgo.Guild, error) {
	if state != nil {
		if guild, err := state.Guild(guildID); err == nil && guild != nil {
			return guild, nil
		}
	}
	if fallback == nil {
		return nil, errors.New("no Discord session")
	}
	return fallback.Guild(guildID)
}

func lookupMember(state *discordgo.State, fallback managementSession, guildID, userID string) (*discordgo.Member, error) {
	if state != nil {
		if member, err := state.Member(guildID, userID); err == nil && member != nil {
			return member, nil
		}
	}
	if fallback == nil {
		return nil, errors.New("no Discord session")
	}
	return fallback.GuildMember(guildID, userID)
}

// guildBasePermissions ORs the @everyone role and the member roles. The owner
// and administrators get every permission. Channel overwrites do not apply to
// guild-level actions like creating channels and roles.
func guildBasePermissions(guild *discordgo.Guild, member *discordgo.Member, userID string) int64 {
	if guild == nil || member == nil {
		return 0
	}
	if guild.OwnerID != "" && guild.OwnerID == userID {
		return discordgo.PermissionAll
	}

	roleSet := make(map[string]bool, len(member.Roles))
	for _, roleID := range member.Roles {
		roleSet[roleID] = true
	}

	var permissions int64
	for _, role := range guild.Roles {
		if role == nil {
			continue
		}
		if role.ID == guild.ID || roleSet[role.ID] {
			permissions |= role.Permissions
		}
	}
	if permissions&discordgo.PermissionAdministrator != 0 {
		permissions |= discordgo.PermissionAll
	}
	return permissions
}
