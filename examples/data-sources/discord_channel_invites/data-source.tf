data "discord_channel_invites" "welcome" {
  channel_id = "456789012345678901"
}

output "uses_by_code" {
  value = { for invite in data.discord_channel_invites.welcome.invites : invite.code => invite.uses }
}
