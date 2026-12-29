data "discord_lobby" "world" {
  lobby_id        = "123456789012345678"
  include_members = true

  # Opt in only when the state is private and you need this URL.
  include_override_event_webhooks_url = false
}

output "world_application_id" {
  value = data.discord_lobby.world.application_id
}

# To use a reported event URL, first enable the URL option above.
# output "world_event_url" {
#   value     = data.discord_lobby.world.override_event_webhooks_url
#   sensitive = true
# }
