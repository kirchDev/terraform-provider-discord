package provider

// Guild-specific attributes belong to the member. The nested user's profile
// can have a different avatar and banner. Roles exclude the implicit @everyone.
type memberAttributes struct {
	User                       userAttributes   `json:"user"`
	Nick                       *string          `json:"nick"`
	Avatar                     *string          `json:"avatar"`
	Banner                     *string          `json:"banner"`
	Roles                      []string         `json:"roles"`
	JoinedAt                   *string          `json:"joined_at"`
	PremiumSince               *string          `json:"premium_since"`
	Deaf                       bool             `json:"deaf"`
	Mute                       bool             `json:"mute"`
	Flags                      int64            `json:"flags"`
	Pending                    *bool            `json:"pending"`
	CommunicationDisabledUntil *string          `json:"communication_disabled_until"`
	Decoration                 avatarDecoration `json:"avatar_decoration_data"`
	Collectibles               userCollectibles `json:"collectibles"`
}

// memberPath is the read/update endpoint for a single guild member.
func memberPath(guildID, userID string) string {
	return "/guilds/" + guildID + "/members/" + userID
}
