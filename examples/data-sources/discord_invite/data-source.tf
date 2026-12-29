data "discord_invite" "main" {
  code          = "abcdef"
  with_metadata = true # Requires Manage Channels or Manage Guild.
}

output "invite_uses" {
  value = data.discord_invite.main.metadata_available ? data.discord_invite.main.uses : null
}

output "invite_role_ids" {
  value = data.discord_invite.main.role_ids
}

# Include the scheduled event in the invite lookup.
data "discord_invite" "event" {
  code                     = "abcdef"
  guild_scheduled_event_id = "567890123456789012"
}

output "event_name" {
  value = data.discord_invite.event.guild_scheduled_event_name
}
