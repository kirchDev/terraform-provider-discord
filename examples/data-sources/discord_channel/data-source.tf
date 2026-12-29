data "discord_channel" "general" {
  channel_id = "456789012345678901"
}

output "general_name" {
  value = data.discord_channel.general.name
}

# A forum or media channel may report a default mode for matching post tags.
output "tag_matching_mode" {
  value = data.discord_channel.general.default_tag_setting
}

output "general_role_overwrites" {
  value = data.discord_channel.general.permissions.role_overwrites
}
