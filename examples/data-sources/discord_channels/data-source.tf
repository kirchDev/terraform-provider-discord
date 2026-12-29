data "discord_channels" "all" {
  server_id = "123456789012345678"
}

output "channel_tag_defaults" {
  value = {
    for channel in data.discord_channels.all.channels :
    channel.id => channel.default_tag_setting
    if channel.default_tag_setting != null
  }
}
