data "discord_guild_invites" "community" {
  server_id = "123456789012345678"
}

output "invite_channels" {
  value = { for invite in data.discord_guild_invites.community.invites : invite.code => invite.channel_id }
}

output "reported_target_channels" {
  value = {
    for invite in data.discord_guild_invites.community.invites :
    invite.code => invite.target_channel_id
    if invite.target_channel_id != null
  }
}
